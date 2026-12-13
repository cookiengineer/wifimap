package wigle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wifimap/assets"
	"wifimap/fixture"
	"wifimap/geo"
	"wifimap/positioning"
)

const (
	// KMLAreaSchema is the schema written to one per-area fixture.
	KMLAreaSchema = "wifimap/wigle-kml/v1"
	// KMLIndexSchema is the schema written to the area index.
	KMLIndexSchema = "wifimap/wigle-kml-index/v1"
	// KMLSource is the positioning source used for KML-derived records.
	KMLSource = "wigle-kml"
)

// KMLAreaSpec is an explicit area assignment in an area map.
type KMLAreaSpec struct {
	Cities   []string `json:"cities,omitempty"`
	District string   `json:"district,omitempty"`
	Files    []string `json:"files"`
}

// KMLAreaMap maps area slugs to file glob patterns. Explicit assignments take
// precedence over automatic nearest-city classification.
type KMLAreaMap struct {
	Areas map[string]KMLAreaSpec `json:"areas"`
}

// KMLImportOptions controls KML conversion.
type KMLImportOptions struct {
	InputDir        string
	AreaMap         *KMLAreaMap
	Sanitize        bool
	IncludeOutliers bool
	MinFiles        int
	MinObservations int
	MinMatchAPs     int
}

// KMLAreaSource records one input KML file.
type KMLAreaSource struct {
	File         string `json:"file"`
	Observations int    `json:"observations"`
	PrimaryCity  string `json:"primary_city,omitempty"`
	District     string `json:"district,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

// KMLArea is one normalized area fixture.
type KMLArea struct {
	Schema       string                          `json:"schema"`
	Area         string                          `json:"area"`
	Cities       []string                        `json:"cities,omitempty"`
	District     string                          `json:"district,omitempty"`
	BBox         geo.Bounds                      `json:"bbox"`
	TimeRange    []string                        `json:"time_range,omitempty"`
	Sanitized    bool                            `json:"sanitized"`
	SourceFiles  []KMLAreaSource                 `json:"source_files"`
	Networks     []positioning.NetworkRecord     `json:"networks"`
	Observations []positioning.ObservationRecord `json:"observations"`
	Fingerprints []positioning.Fingerprint       `json:"fingerprints"`
}

// KMLIndexEntry summarises one area fixture.
type KMLIndexEntry struct {
	Area         string   `json:"area"`
	Cities       []string `json:"cities,omitempty"`
	District     string   `json:"district,omitempty"`
	Files        int      `json:"files"`
	Observations int      `json:"observations"`
	Networks     int      `json:"networks"`
	Fingerprints int      `json:"fingerprints"`
	Path         string   `json:"path"`
}

// KMLSkippedArea records an area that was not written.
type KMLSkippedArea struct {
	Area         string `json:"area"`
	Files        int    `json:"files"`
	Observations int    `json:"observations"`
	Reason       string `json:"reason"`
}

// KMLIndex is the machine-readable list of generated area fixtures.
type KMLIndex struct {
	Schema  string           `json:"schema"`
	Areas   []KMLIndexEntry  `json:"areas"`
	Skipped []KMLSkippedArea `json:"skipped,omitempty"`
}

// KMLResult is the complete outcome of a KML import.
type KMLResult struct {
	Areas   []KMLArea
	Skipped []KMLSkippedArea
	Index   KMLIndex
}

type kmlAreaFileStat struct {
	path         string
	relative     string
	sha256       string
	observations int
	latSum       float64
	lonSum       float64
}

type kmlAreaAccumulator struct {
	name         string
	spec         *KMLAreaSpec
	observations []KMLObservation
	files        map[string]*kmlAreaFileStat
}

// LoadKMLAreaMap reads an explicit area map.
func LoadKMLAreaMap(path string) (*KMLAreaMap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var areaMap KMLAreaMap
	if err := json.Unmarshal(data, &areaMap); err != nil {
		return nil, fmt.Errorf("KML area map: %w", err)
	}
	return &areaMap, nil
}

// ImportKML reads all KML files below opts.InputDir, classifies them into
// areas, and converts them into network, observation, and fingerprint records.
func ImportKML(opts KMLImportOptions) (*KMLResult, error) {
	if opts.InputDir == "" {
		return nil, fmt.Errorf("KML input directory is required")
	}
	if opts.MinFiles <= 0 {
		opts.MinFiles = 2
	}
	if opts.MinObservations <= 0 {
		opts.MinObservations = 50
	}
	if opts.MinMatchAPs <= 0 {
		opts.MinMatchAPs = 3
	}
	paths, err := kmlFiles(opts.InputDir)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no KML files found in %s", opts.InputDir)
	}

	accumulators := map[string]*kmlAreaAccumulator{}
	centers := opts.AreaMap.centers()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		observations, err := ReadKML(bytes.NewReader(data), path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		filtered := observations[:0]
		for _, observation := range observations {
			if validKMLObservation(observation) {
				filtered = append(filtered, observation)
			}
		}
		if len(filtered) == 0 {
			continue
		}
		relative, relErr := filepath.Rel(opts.InputDir, path)
		if relErr != nil || relative == "." {
			relative = filepath.Base(path)
		}
		sum := sha256.Sum256(data)

		areaName := ""
		var spec *KMLAreaSpec
		if opts.AreaMap != nil {
			areaName, spec = opts.AreaMap.match(filepath.Base(path))
		}
		if areaName == "" {
			centroid := kmlCentroid(filtered)
			classification := classifyKMLPoint(centroid.Lat, centroid.Lon)
			areaName = areaSlug(classification.Primary.Name)
		}
		if areaName == "" {
			areaName = "unknown"
		}

		for _, observation := range filtered {
			targetName, targetSpec := areaName, spec
			// A single upload can contain observations from several areas (for
			// example a trip from Berlin to Hockenheim). When an explicit area
			// map is present, assign each observation to the nearest mapped area
			// so mixed uploads are split instead of leaking into one fixture.
			if spec != nil && len(centers) > 0 {
				if nearest, ok := nearestKMLArea(observation.Latitude, observation.Longitude, centers); ok {
					targetName = nearest.name
					targetSpec = nearest.spec
				}
			}
			accumulator := accumulators[targetName]
			if accumulator == nil {
				accumulator = &kmlAreaAccumulator{
					name:  targetName,
					spec:  targetSpec,
					files: map[string]*kmlAreaFileStat{},
				}
				accumulators[targetName] = accumulator
			}
			if accumulator.spec == nil && targetSpec != nil {
				accumulator.spec = targetSpec
			}
			accumulator.observations = append(accumulator.observations, observation)
			stat := accumulator.files[path]
			if stat == nil {
				stat = &kmlAreaFileStat{
					path:     path,
					relative: relative,
					sha256:   hex.EncodeToString(sum[:]),
				}
				accumulator.files[path] = stat
			}
			stat.observations++
			stat.latSum += observation.Latitude
			stat.lonSum += observation.Longitude
		}
	}

	names := make([]string, 0, len(accumulators))
	for name := range accumulators {
		names = append(names, name)
	}
	sort.Strings(names)

	result := &KMLResult{}
	for _, name := range names {
		accumulator := accumulators[name]
		if accumulator.spec == nil && !opts.IncludeOutliers {
			if len(accumulator.files) < opts.MinFiles {
				result.Skipped = append(result.Skipped, KMLSkippedArea{
					Area:         name,
					Files:        len(accumulator.files),
					Observations: len(accumulator.observations),
					Reason:       "fewer source files than --min-files",
				})
				continue
			}
			if len(accumulator.observations) < opts.MinObservations {
				result.Skipped = append(result.Skipped, KMLSkippedArea{
					Area:         name,
					Files:        len(accumulator.files),
					Observations: len(accumulator.observations),
					Reason:       "fewer observations than --min-observations",
				})
				continue
			}
		}
		area, err := buildKMLArea(accumulator, opts)
		if err != nil {
			return nil, err
		}
		result.Areas = append(result.Areas, *area)
	}

	if len(result.Skipped) == 0 {
		result.Skipped = nil
	}
	for _, area := range result.Areas {
		result.Index.Areas = append(result.Index.Areas, KMLIndexEntry{
			Area:         area.Area,
			Cities:       area.Cities,
			District:     area.District,
			Files:        len(area.SourceFiles),
			Observations: len(area.Observations),
			Networks:     len(area.Networks),
			Fingerprints: len(area.Fingerprints),
			Path:         area.Area + ".json",
		})
	}
	result.Index.Schema = KMLIndexSchema
	return result, nil
}

func buildKMLArea(accumulator *kmlAreaAccumulator, opts KMLImportOptions) (*KMLArea, error) {
	observations := dedupeKMLObservations(accumulator.observations)
	if len(observations) == 0 {
		return nil, fmt.Errorf("area %s has no observations", accumulator.name)
	}

	records := make([]positioning.ObservationRecord, 0, len(observations))
	type apAggregate struct {
		network      positioning.NetworkRecord
		bestSignal   float64
		haveSignal   bool
		latSum       float64
		lonSum       float64
		lastSeen     time.Time
		observations int
	}
	aps := map[string]*apAggregate{}
	type fingerprintGroup struct {
		lat, lon float64
		accuracy float64
		time     string
		seen     map[string]KMLObservation
	}
	groups := map[string]*fingerprintGroup{}

	var minTime, maxTime time.Time
	bounds := geo.Bounds{}
	haveBounds := false

	for _, observation := range observations {
		lat := roundKML(observation.Latitude, 6)
		lon := roundKML(observation.Longitude, 6)
		timestamp := observation.Time.UTC().Format(time.RFC3339Nano)
		channel := channelFromFrequency(observation.Frequency)
		records = append(records, positioning.ObservationRecord{
			BSSID:     observation.BSSID,
			SSID:      observation.SSID,
			Lat:       lat,
			Lon:       lon,
			AccuracyM: observation.AccuracyM,
			SignalDBM: observation.SignalDBM,
			Time:      timestamp,
			Channel:   channel,
			Frequency: observation.Frequency,
			Source:    KMLSource,
		})

		key := observation.BSSID
		entry := aps[key]
		if entry == nil {
			entry = &apAggregate{network: positioning.NetworkRecord{
				BSSID:   observation.BSSID,
				SSID:    observation.SSID,
				Source:  KMLSource,
				Channel: channel,
			}}
			aps[key] = entry
		}
		if entry.network.SSID == "" && observation.SSID != "" {
			entry.network.SSID = observation.SSID
		}
		if entry.network.Channel == 0 && channel != 0 {
			entry.network.Channel = channel
		}
		entry.latSum += lat
		entry.lonSum += lon
		entry.observations++
		if observation.SignalDBM < 0 && (!entry.haveSignal || observation.SignalDBM > entry.bestSignal) {
			entry.haveSignal = true
			entry.bestSignal = observation.SignalDBM
			entry.network.Lat = lat
			entry.network.Lon = lon
			entry.network.AccuracyM = observation.AccuracyM
		}
		if entry.lastSeen.IsZero() || observation.Time.After(entry.lastSeen) {
			entry.lastSeen = observation.Time
		}

		if minTime.IsZero() || observation.Time.Before(minTime) {
			minTime = observation.Time
		}
		if maxTime.IsZero() || observation.Time.After(maxTime) {
			maxTime = observation.Time
		}
		point := geo.Point{Lat: lat, Lon: lon}
		if !haveBounds {
			bounds = geo.Bounds{Min: point, Max: point}
			haveBounds = true
		} else {
			bounds = bounds.Union(geo.Bounds{Min: point, Max: point})
		}

		groupKey := fmt.Sprintf("%s|%.5f|%.5f", timestamp, lat, lon)
		group := groups[groupKey]
		if group == nil {
			group = &fingerprintGroup{lat: lat, lon: lon, time: timestamp, seen: map[string]KMLObservation{}}
			groups[groupKey] = group
		}
		if observation.AccuracyM > group.accuracy {
			group.accuracy = observation.AccuracyM
		}
		previous, ok := group.seen[observation.BSSID]
		if !ok || observation.SignalDBM > previous.SignalDBM {
			group.seen[observation.BSSID] = observation
		}
	}

	networks := make([]positioning.NetworkRecord, 0, len(aps))
	for _, entry := range aps {
		if !entry.haveSignal && entry.observations > 0 {
			entry.network.Lat = entry.latSum / float64(entry.observations)
			entry.network.Lon = entry.lonSum / float64(entry.observations)
		}
		entry.network.QoS = entry.observations
		if !entry.lastSeen.IsZero() {
			entry.network.LastSeen = entry.lastSeen.UTC().Format(time.RFC3339Nano)
			entry.network.LastUpdate = entry.network.LastSeen
		}
		networks = append(networks, entry.network)
	}
	sort.Slice(networks, func(i, j int) bool { return networks[i].BSSID < networks[j].BSSID })

	fingerprints := make([]positioning.Fingerprint, 0, len(groups))
	for _, group := range groups {
		if len(group.seen) < opts.MinMatchAPs {
			continue
		}
		fingerprint := positioning.Fingerprint{
			Lat:       group.lat,
			Lon:       group.lon,
			AccuracyM: group.accuracy,
			Time:      group.time,
			Source:    KMLSource,
		}
		for _, observation := range group.seen {
			fingerprint.Observations = append(fingerprint.Observations, positioning.Observation{
				BSSID:   observation.BSSID,
				RSSIDBM: observation.SignalDBM,
				Channel: channelFromFrequency(observation.Frequency),
			})
		}
		sort.Slice(fingerprint.Observations, func(i, j int) bool {
			return fingerprint.Observations[i].BSSID < fingerprint.Observations[j].BSSID
		})
		fingerprints = append(fingerprints, fingerprint)
	}
	sort.Slice(fingerprints, func(i, j int) bool {
		if fingerprints[i].Time != fingerprints[j].Time {
			return fingerprints[i].Time < fingerprints[j].Time
		}
		if fingerprints[i].Lat != fingerprints[j].Lat {
			return fingerprints[i].Lat < fingerprints[j].Lat
		}
		return fingerprints[i].Lon < fingerprints[j].Lon
	})
	sort.Slice(records, func(i, j int) bool {
		if records[i].Time != records[j].Time {
			return records[i].Time < records[j].Time
		}
		return records[i].BSSID < records[j].BSSID
	})

	cities, district := areaMetadata(accumulator)
	sources := make([]KMLAreaSource, 0, len(accumulator.files))
	for _, file := range accumulator.files {
		classification := file.classification()
		sources = append(sources, KMLAreaSource{
			File:         file.relative,
			Observations: file.observations,
			PrimaryCity:  classification.Primary.Name,
			District:     classification.Subarea.Name,
			SHA256:       file.sha256,
		})
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].File < sources[j].File })

	area := &KMLArea{
		Schema:       KMLAreaSchema,
		Area:         accumulator.name,
		Cities:       cities,
		District:     district,
		BBox:         bounds,
		Sanitized:    opts.Sanitize,
		SourceFiles:  sources,
		Networks:     networks,
		Observations: records,
		Fingerprints: fingerprints,
	}
	if !minTime.IsZero() {
		area.TimeRange = []string{minTime.UTC().Format(time.RFC3339Nano), maxTime.UTC().Format(time.RFC3339Nano)}
	}
	if opts.Sanitize {
		sanitizeKMLArea(area)
	}
	return area, nil
}

func sanitizeKMLArea(area *KMLArea) {
	bssids := map[string]string{}
	ssids := map[string]string{}
	for _, network := range area.Networks {
		bssids[network.BSSID] = fixture.BSSID(network.BSSID)
		ssids[network.SSID] = fixture.SSID(network.SSID)
	}
	remap := func(bssid, ssid string) (string, string) {
		newBSSID, ok := bssids[bssid]
		if !ok {
			newBSSID = fixture.BSSID(bssid)
			bssids[bssid] = newBSSID
		}
		newSSID, ok := ssids[ssid]
		if !ok {
			newSSID = fixture.SSID(ssid)
			ssids[ssid] = newSSID
		}
		return newBSSID, newSSID
	}
	for index := range area.Networks {
		area.Networks[index].BSSID, area.Networks[index].SSID = remap(area.Networks[index].BSSID, area.Networks[index].SSID)
	}
	for index := range area.Observations {
		area.Observations[index].BSSID, area.Observations[index].SSID = remap(area.Observations[index].BSSID, area.Observations[index].SSID)
	}
	for index := range area.Fingerprints {
		for observationIndex := range area.Fingerprints[index].Observations {
			observation := &area.Fingerprints[index].Observations[observationIndex]
			observation.BSSID, _ = remap(observation.BSSID, "")
		}
	}
	sort.Slice(area.Networks, func(i, j int) bool { return area.Networks[i].BSSID < area.Networks[j].BSSID })
	sort.Slice(area.Observations, func(i, j int) bool {
		if area.Observations[i].Time != area.Observations[j].Time {
			return area.Observations[i].Time < area.Observations[j].Time
		}
		return area.Observations[i].BSSID < area.Observations[j].BSSID
	})
	for index := range area.Fingerprints {
		sort.Slice(area.Fingerprints[index].Observations, func(i, j int) bool {
			return area.Fingerprints[index].Observations[i].BSSID < area.Fingerprints[index].Observations[j].BSSID
		})
	}
}

type kmlAreaCenter struct {
	name  string
	spec  *KMLAreaSpec
	point geo.Point
}

func (m *KMLAreaMap) centers() []kmlAreaCenter {
	if m == nil {
		return nil
	}
	names := make([]string, 0, len(m.Areas))
	for name := range m.Areas {
		names = append(names, name)
	}
	sort.Strings(names)
	var centers []kmlAreaCenter
	for _, name := range names {
		spec := m.Areas[name]
		var best assets.City
		found := false
		for _, cityName := range spec.Cities {
			city, ok := assets.FindCity(cityName)
			if !ok {
				continue
			}
			best = city
			found = true
			break
		}
		if !found {
			continue
		}
		copy := spec
		centers = append(centers, kmlAreaCenter{
			name:  name,
			spec:  &copy,
			point: geo.Point{Lat: best.Latitude, Lon: best.Longitude},
		})
	}
	return centers
}

func nearestKMLArea(lat, lon float64, centers []kmlAreaCenter) (kmlAreaCenter, bool) {
	var best kmlAreaCenter
	bestDistance := -1.0
	for _, center := range centers {
		distance := geo.DistanceMeters(geo.Point{Lat: lat, Lon: lon}, center.point)
		if bestDistance < 0 || distance < bestDistance {
			best = center
			bestDistance = distance
		}
	}
	return best, bestDistance >= 0
}

func (file *kmlAreaFileStat) classification() kmlClassification {
	if file.observations == 0 {
		return kmlClassification{}
	}
	return classifyKMLPoint(file.latSum/float64(file.observations), file.lonSum/float64(file.observations))
}

func areaMetadata(accumulator *kmlAreaAccumulator) ([]string, string) {
	if accumulator.spec != nil {
		cities := append([]string(nil), accumulator.spec.Cities...)
		return cities, accumulator.spec.District
	}
	primaryCounts := map[string]int{}
	subareaCounts := map[string]int{}
	for _, file := range accumulator.files {
		classification := file.classification()
		if classification.Primary.Name != "" {
			primaryCounts[classification.Primary.Name]++
		}
		if classification.Subarea.Name != "" {
			subareaCounts[classification.Subarea.Name]++
		}
	}
	cities := make([]string, 0, len(primaryCounts))
	for name := range primaryCounts {
		cities = append(cities, name)
	}
	sort.Slice(cities, func(i, j int) bool {
		if primaryCounts[cities[i]] != primaryCounts[cities[j]] {
			return primaryCounts[cities[i]] > primaryCounts[cities[j]]
		}
		return cities[i] < cities[j]
	})
	district := ""
	best := 0
	for name, count := range subareaCounts {
		if count > best || (count == best && (district == "" || name < district)) {
			district = name
			best = count
		}
	}
	return cities, district
}

func dedupeKMLObservations(observations []KMLObservation) []KMLObservation {
	seen := make(map[string]bool, len(observations))
	result := make([]KMLObservation, 0, len(observations))
	for _, observation := range observations {
		key := fmt.Sprintf("%s|%.6f|%.6f|%.0f|%s", observation.BSSID, observation.Latitude, observation.Longitude, observation.SignalDBM, observation.TimeRaw)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, observation)
	}
	return result
}

type kmlClassification struct {
	Primary         assets.City
	Subarea         assets.City
	PrimaryDistance float64
	SubareaDistance float64
}

func classifyKMLPoint(lat, lon float64) kmlClassification {
	within5 := assets.CitiesWithin(lat, lon, 5000)
	if len(within5) > 0 {
		nearest := within5[0]
		return kmlClassification{
			Primary:         nearest.City,
			Subarea:         nearest.City,
			PrimaryDistance: nearest.DistanceM,
			SubareaDistance: nearest.DistanceM,
		}
	}
	within15 := assets.CitiesWithin(lat, lon, 15000)
	if len(within15) > 0 {
		nearest := within15[0]
		return kmlClassification{
			Primary:         nearest.City,
			Subarea:         nearest.City,
			PrimaryDistance: nearest.DistanceM,
			SubareaDistance: nearest.DistanceM,
		}
	}
	city, distance, ok := assets.NearestCity(lat, lon)
	if !ok {
		return kmlClassification{}
	}
	return kmlClassification{Primary: city, Subarea: city, PrimaryDistance: distance, SubareaDistance: distance}
}

func kmlCentroid(observations []KMLObservation) geo.Point {
	var sumLat, sumLon float64
	for _, observation := range observations {
		sumLat += observation.Latitude
		sumLon += observation.Longitude
	}
	return geo.Point{Lat: sumLat / float64(len(observations)), Lon: sumLon / float64(len(observations))}
}

func validKMLObservation(observation KMLObservation) bool {
	if !strings.EqualFold(strings.TrimSpace(observation.Type), "WIFI") {
		return false
	}
	if _, ok := normalizeMAC(observation.BSSID); !ok {
		return false
	}
	if observation.Time.IsZero() {
		return false
	}
	if observation.Latitude < -90 || observation.Latitude > 90 || observation.Longitude < -180 || observation.Longitude > 180 {
		return false
	}
	return observation.Latitude != 0 || observation.Longitude != 0
}

func kmlFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".kml") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func (m *KMLAreaMap) match(base string) (string, *KMLAreaSpec) {
	if m == nil {
		return "", nil
	}
	names := make([]string, 0, len(m.Areas))
	for name := range m.Areas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		spec := m.Areas[name]
		for _, pattern := range spec.Files {
			matched, err := filepath.Match(pattern, base)
			if err == nil && matched {
				copy := spec
				return name, &copy
			}
		}
	}
	return "", nil
}

func areaSlug(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var builder strings.Builder
	dash := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			builder.WriteRune(r)
			dash = false
		default:
			if !dash && builder.Len() > 0 {
				builder.WriteByte('-')
				dash = true
			}
		}
	}
	return strings.Trim(builder.String(), "-")
}

func roundKML(value float64, digits int) float64 {
	power := 1.0
	for i := 0; i < digits; i++ {
		power *= 10
	}
	return float64(int64(value*power+0.5*sign(value))) / power
}

func sign(value float64) float64 {
	if value < 0 {
		return -1
	}
	return 1
}

// WriteKMLAreas writes one JSON file per area plus index.json.
func WriteKMLAreas(dir string, result *KMLResult) (*KMLIndex, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	index := KMLIndex{Schema: KMLIndexSchema}
	for _, area := range result.Areas {
		path := filepath.Join(dir, area.Area+".json")
		data, err := json.MarshalIndent(area, "", "\t")
		if err != nil {
			return nil, err
		}
		data = append(data, '\n')
		if err := writeFileAtomic(path, data, 0o644); err != nil {
			return nil, err
		}
		index.Areas = append(index.Areas, KMLIndexEntry{
			Area:         area.Area,
			Cities:       area.Cities,
			District:     area.District,
			Files:        len(area.SourceFiles),
			Observations: len(area.Observations),
			Networks:     len(area.Networks),
			Fingerprints: len(area.Fingerprints),
			Path:         area.Area + ".json",
		})
	}
	index.Skipped = result.Skipped
	data, err := json.MarshalIndent(index, "", "\t")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if err := writeFileAtomic(filepath.Join(dir, "index.json"), data, 0o644); err != nil {
		return nil, err
	}
	result.Index = index
	return &index, nil
}

// LoadKMLArea reads one area fixture.
func LoadKMLArea(path string) (*KMLArea, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var area KMLArea
	if err := json.Unmarshal(data, &area); err != nil {
		return nil, err
	}
	return &area, nil
}

// LoadKMLIndex reads an area index.
func LoadKMLIndex(path string) (*KMLIndex, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var index KMLIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, err
	}
	return &index, nil
}

// PositioningDB converts one area fixture into local positioning records.
func (area *KMLArea) PositioningDB() *positioning.DB {
	db := positioning.NewDB()
	db.AddNetworks(area.Networks)
	for _, fingerprint := range area.Fingerprints {
		db.AddFingerprint(fingerprint)
	}
	return db
}

// SeedKMLAreas merges imported areas into a wifimap data directory.
func SeedKMLAreas(root string, areas []KMLArea) (*positioning.DB, positioning.MergeSummary, error) {
	incoming := positioning.NewDB()
	for _, area := range areas {
		incoming.AddNetworks(area.Networks)
		for _, fingerprint := range area.Fingerprints {
			incoming.AddFingerprint(fingerprint)
		}
	}
	return positioning.MergeDataDir(root, incoming)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
