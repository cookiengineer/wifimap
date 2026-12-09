package cache

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wifimap/aggregate"
	"wifimap/atlas"
	"wifimap/geo"
	"wifimap/positioning"
)

// Point is one Wi-Fi access point exported for map rendering.
type Point struct {
	BSSID          string  `json:"bssid"`
	SSID           string  `json:"ssid,omitempty"`
	Lat            float64 `json:"lat"`
	Lon            float64 `json:"lon"`
	AccuracyM      float64 `json:"accuracy_m,omitempty"`
	RangeM         float64 `json:"range_m,omitempty"`
	SignalDBM      float64 `json:"signal_dbm,omitempty"`
	Source         string  `json:"source,omitempty"`
	LastSeen       string  `json:"last_seen,omitempty"`
	Observations   int     `json:"observations,omitempty"`
	QoS            int     `json:"qos,omitempty"`
	Kind           string  `json:"kind,omitempty"`
	CellType       string  `json:"cell_type,omitempty"`
	PositionMethod string  `json:"position_method,omitempty"`
	SiteKey        string  `json:"site_key,omitempty"`
	NetworkName    string  `json:"network_name,omitempty"`
	MCC            string  `json:"mcc,omitempty"`
	MNC            string  `json:"mnc,omitempty"`
	LAC            int64   `json:"lac,omitempty"`
	CID            int64   `json:"cid,omitempty"`
	TAC            int64   `json:"tac,omitempty"`
	PCI            int     `json:"pci,omitempty"`
	ARFCN          int     `json:"arfcn,omitempty"`
	Registered     bool    `json:"registered,omitempty"`
	Serving        bool    `json:"serving,omitempty"`
}

// Document is a single-file JSON points export.
type Document struct {
	Schema      string     `json:"schema"`
	Area        string     `json:"area,omitempty"`
	Atlas       string     `json:"atlas,omitempty"`
	BBox        geo.Bounds `json:"bbox"`
	GeneratedAt string     `json:"generated_at"`
	SourceStamp string     `json:"source_stamp,omitempty"`
	Generation  int        `json:"generation,omitempty"`
	Count       int        `json:"count"`
	Points      []Point    `json:"points"`
}

// Meta is the sidecar metadata written next to a JSONL points file.
type Meta struct {
	Schema      string         `json:"schema"`
	Area        string         `json:"area,omitempty"`
	Atlas       string         `json:"atlas,omitempty"`
	BBox        geo.Bounds     `json:"bbox"`
	GeneratedAt string         `json:"generated_at"`
	SourceStamp string         `json:"source_stamp,omitempty"`
	Generation  int            `json:"generation,omitempty"`
	Count       int            `json:"count"`
	Sources     map[string]int `json:"sources,omitempty"`
}

// BuildPoints collects all located access points for bounds and merges them
// by BSSID. Fingerprint observations are grouped per session/time; the
// strongest observation from each group becomes a candidate position, and the
// final position is a signal- and accuracy-weighted centroid with outlier
// trimming. AP database and session aggregate records are used as fallbacks
// when no fingerprint observations exist for a BSSID.
func BuildPoints(dataRoot string, bounds geo.Bounds) ([]Point, error) {
	db, err := positioning.LoadDataDir(dataRoot)
	if err != nil {
		return nil, err
	}
	groups := map[string][]pointCandidate{}
	covered := map[string]bool{}

	for _, fingerprint := range db.Fingerprints {
		if !validPoint(fingerprint.Lat, fingerprint.Lon) ||
			!bounds.Contains(geo.Point{Lat: fingerprint.Lat, Lon: fingerprint.Lon}) {
			continue
		}
		strongest := map[string]positioning.Observation{}
		for _, observation := range fingerprint.Observations {
			if observation.BSSID == "" || observation.RSSIDBM >= 0 {
				continue
			}
			previous, ok := strongest[observation.BSSID]
			if !ok || observation.RSSIDBM > previous.RSSIDBM {
				strongest[observation.BSSID] = observation
			}
		}
		for bssid, observation := range strongest {
			ssid := ""
			if record, ok := db.APs[bssid]; ok {
				ssid = record.SSID
			}
			groups[bssid] = append(groups[bssid], pointCandidate{
				SSID:         ssid,
				Lat:          fingerprint.Lat,
				Lon:          fingerprint.Lon,
				AccuracyM:    fingerprint.AccuracyM,
				SignalDBM:    observation.RSSIDBM,
				Source:       normalizeSource(fingerprint.Source),
				LastSeen:     fingerprint.Time,
				Observations: 1,
			})
			covered[bssid] = true
		}
	}

	signals := strongestSignals(db)
	for _, ap := range db.APs {
		bssid := strings.ToLower(ap.BSSID)
		if covered[bssid] {
			continue
		}
		if !validPoint(ap.Lat, ap.Lon) || !bounds.Contains(geo.Point{Lat: ap.Lat, Lon: ap.Lon}) {
			continue
		}
		groups[bssid] = append(groups[bssid], pointCandidate{
			SSID:         ap.SSID,
			Lat:          ap.Lat,
			Lon:          ap.Lon,
			AccuracyM:    ap.AccuracyM,
			SignalDBM:    signals[bssid],
			Source:       normalizeSource(ap.Source),
			LastSeen:     ap.LastSeen,
			Observations: 1,
			QoS:          ap.QoS,
		})
		covered[bssid] = true
	}

	sessionFiles, _ := filepath.Glob(filepath.Join(dataRoot, "sessions", "*", "wifi.json"))
	for _, path := range sessionFiles {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var result aggregate.Result
		if err := json.Unmarshal(data, &result); err != nil {
			continue
		}
		for _, ap := range result.APs {
			bssid := strings.ToLower(ap.BSSID)
			if covered[bssid] {
				continue
			}
			lat, lon, accuracy := 0.0, 0.0, 0.0
			if ap.Estimate != nil {
				lat, lon, accuracy = ap.Estimate.Lat, ap.Estimate.Lon, ap.Estimate.RadiusM
			} else if ap.Best != nil {
				lat, lon, accuracy = ap.Best.Lat, ap.Best.Lon, 30
			} else {
				continue
			}
			if !validPoint(lat, lon) || !bounds.Contains(geo.Point{Lat: lat, Lon: lon}) {
				continue
			}
			signal := 0.0
			if ap.Best != nil {
				signal = float64(ap.Best.RSSIDBM)
			}
			groups[bssid] = append(groups[bssid], pointCandidate{
				SSID:         ap.SSID,
				Lat:          lat,
				Lon:          lon,
				AccuracyM:    accuracy,
				SignalDBM:    signal,
				Source:       "own",
				LastSeen:     ap.LastSeen,
				Observations: int(ap.Observations),
				Kind:         "wifi",
			})
			covered[bssid] = true
		}
		for _, cell := range result.Cells {
			if cell.CellKey == "" {
				continue
			}
			key := "cell:" + strings.ToLower(cell.CellKey)
			if covered[key] {
				continue
			}
			lat, lon, accuracy := 0.0, 0.0, 0.0
			positionMethod := ""
			rangeM := 0.0
			if cell.Estimate != nil {
				lat, lon, accuracy = cell.Estimate.Lat, cell.Estimate.Lon, cell.Estimate.RadiusM
				positionMethod = cell.Estimate.Method
				if positionMethod == "osm-tower" || positionMethod == "osm-tower-cluster" {
					rangeM = cell.Estimate.RadiusM
				}
			} else if cell.Best != nil {
				lat, lon, accuracy = cell.Best.Lat, cell.Best.Lon, 30
			} else {
				continue
			}
			if !validPoint(lat, lon) || !bounds.Contains(geo.Point{Lat: lat, Lon: lon}) {
				continue
			}
			signal := 0.0
			if cell.Best != nil {
				signal = float64(cell.Best.RSSIDBM)
			}
			groups[key] = append(groups[key], pointCandidate{
				SSID:           firstNonEmpty(cell.NetworkName, cell.Type),
				Lat:            lat,
				Lon:            lon,
				AccuracyM:      accuracy,
				RangeM:         rangeM,
				SignalDBM:      signal,
				Source:         "own",
				LastSeen:       cell.LastSeen,
				Observations:   int(cell.Observations),
				Kind:           "cell",
				CellType:       cell.Type,
				PositionMethod: positionMethod,
				SiteKey:        cell.SiteKey,
				NetworkName:    cell.NetworkName,
				MCC:            cell.MCC,
				MNC:            cell.MNC,
				LAC:            cell.LAC,
				CID:            cell.CID,
				TAC:            cell.TAC,
				PCI:            cell.PCI,
				ARFCN:          cell.ARFCN,
			})
		}
	}

	result := make([]Point, 0, len(groups))
	for bssid, candidates := range groups {
		if point, ok := mergeCandidates(bssid, candidates); ok {
			result = append(result, point)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].BSSID < result[j].BSSID })
	return result, nil
}

type pointCandidate struct {
	SSID           string
	Lat            float64
	Lon            float64
	AccuracyM      float64
	RangeM         float64
	SignalDBM      float64
	Source         string
	LastSeen       string
	Observations   int
	QoS            int
	Kind           string
	CellType       string
	PositionMethod string
	SiteKey        string
	NetworkName    string
	MCC            string
	MNC            string
	LAC            int64
	CID            int64
	TAC            int64
	PCI            int
	ARFCN          int
	Registered     bool
	Serving        bool
}

func mergeCandidates(bssid string, candidates []pointCandidate) (Point, bool) {
	candidates = dedupeCandidates(candidates)
	if len(candidates) == 0 {
		return Point{}, false
	}
	centerLat, centerLon := weightedCentroid(candidates)
	distances := make([]float64, 0, len(candidates))
	for _, candidate := range candidates {
		distances = append(distances, geo.DistanceMeters(
			geo.Point{Lat: centerLat, Lon: centerLon},
			geo.Point{Lat: candidate.Lat, Lon: candidate.Lon},
		))
	}
	threshold := math.Max(250, medianFloat(distances)*3)
	kept := make([]pointCandidate, 0, len(candidates))
	for index, candidate := range candidates {
		if distances[index] <= threshold {
			kept = append(kept, candidate)
		}
	}
	if len(kept) == 0 {
		kept = candidates
	}
	lat, lon := weightedCentroid(kept)
	tower, hasTower := towerCandidate(kept)
	if hasTower {
		// A cached OSM tower match is authoritative. Do not average it with a
		// weighted-centroid fallback from a session aggregated before tower
		// data was available.
		lat, lon = tower.Lat, tower.Lon
	}

	strongest := 0.0
	accuracySum := 0.0
	weightSum := 0.0
	lastSeen := ""
	ssid := ""
	source := "local"
	observations := 0
	rangeM := 0.0
	positionMethod := ""
	siteKey := ""
	for _, candidate := range kept {
		if ssid == "" && candidate.SSID != "" {
			ssid = candidate.SSID
		}
		if candidate.SignalDBM < 0 && (strongest >= 0 || candidate.SignalDBM > strongest) {
			strongest = candidate.SignalDBM
		}
		weight := candidateWeight(candidate)
		accuracy := candidate.AccuracyM
		if accuracy <= 0 {
			accuracy = 30
		}
		accuracySum += accuracy * weight
		weightSum += weight
		if candidate.LastSeen > lastSeen {
			lastSeen = candidate.LastSeen
		}
		if sourceRank(candidate.Source) > sourceRank(source) {
			source = normalizeSource(candidate.Source)
		}
		if candidate.RangeM > rangeM {
			rangeM = candidate.RangeM
		}
		if positionMethod == "" && candidate.PositionMethod != "" {
			positionMethod = candidate.PositionMethod
		}
		if siteKey == "" && candidate.SiteKey != "" {
			siteKey = candidate.SiteKey
		}
		observations += candidate.Observations
	}
	accuracy := 30.0
	if hasTower {
		accuracy = tower.AccuracyM
		if accuracy <= 0 {
			accuracy = 30
		}
		positionMethod = tower.PositionMethod
		if tower.SiteKey != "" {
			siteKey = tower.SiteKey
		}
	} else {
		if weightSum > 0 {
			accuracy = accuracySum / weightSum
		}
		spread := 0.0
		for _, candidate := range kept {
			distance := geo.DistanceMeters(geo.Point{Lat: lat, Lon: lon}, geo.Point{Lat: candidate.Lat, Lon: candidate.Lon})
			if distance > spread {
				spread = distance
			}
		}
		accuracy = math.Max(10, math.Max(accuracy, spread))
	}
	if observations <= 0 {
		observations = len(kept)
	}
	point := Point{
		BSSID:          bssid,
		SSID:           ssid,
		Lat:            lat,
		Lon:            lon,
		AccuracyM:      accuracy,
		RangeM:         rangeM,
		SignalDBM:      strongest,
		Source:         source,
		LastSeen:       lastSeen,
		Observations:   observations,
		QoS:            len(kept),
		Kind:           "wifi",
		PositionMethod: positionMethod,
		SiteKey:        siteKey,
	}
	for _, candidate := range kept {
		if candidate.Kind != "" {
			point.Kind = candidate.Kind
		}
		if candidate.CellType != "" {
			point.CellType = candidate.CellType
		}
		if candidate.NetworkName != "" {
			point.NetworkName = candidate.NetworkName
		}
		if candidate.MCC != "" {
			point.MCC = candidate.MCC
		}
		if candidate.MNC != "" {
			point.MNC = candidate.MNC
		}
		if candidate.LAC != 0 {
			point.LAC = candidate.LAC
		}
		if candidate.CID != 0 {
			point.CID = candidate.CID
		}
		if candidate.TAC != 0 {
			point.TAC = candidate.TAC
		}
		if candidate.PCI != 0 {
			point.PCI = candidate.PCI
		}
		if candidate.ARFCN != 0 {
			point.ARFCN = candidate.ARFCN
		}
		if candidate.Registered {
			point.Registered = true
		}
		if candidate.Serving {
			point.Serving = true
		}
	}
	if point.Kind == "cell" {
		point.BSSID = strings.TrimPrefix(bssid, "cell:")
	}
	return point, true
}

func towerCandidate(candidates []pointCandidate) (pointCandidate, bool) {
	for _, candidate := range candidates {
		switch candidate.PositionMethod {
		case "osm-tower", "osm-tower-cluster":
			return candidate, true
		}
	}
	return pointCandidate{}, false
}

func dedupeCandidates(candidates []pointCandidate) []pointCandidate {
	seen := map[string]int{}
	result := make([]pointCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		key := fmt.Sprintf("%.5f|%.5f|%s", candidate.Lat, candidate.Lon, candidate.LastSeen)
		if index, ok := seen[key]; ok {
			existing := result[index]
			if candidate.SignalDBM < existing.SignalDBM ||
				(candidate.SignalDBM == existing.SignalDBM && candidate.AccuracyM < existing.AccuracyM) {
				result[index] = candidate
			}
			continue
		}
		seen[key] = len(result)
		result = append(result, candidate)
	}
	return result
}

func weightedCentroid(candidates []pointCandidate) (float64, float64) {
	var weightSum, latSum, lonSum float64
	for _, candidate := range candidates {
		weight := candidateWeight(candidate)
		if weight <= 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
			continue
		}
		weightSum += weight
		latSum += weight * candidate.Lat
		lonSum += weight * candidate.Lon
	}
	if weightSum <= 0 {
		if len(candidates) == 0 {
			return 0, 0
		}
		return candidates[0].Lat, candidates[0].Lon
	}
	return latSum / weightSum, lonSum / weightSum
}

func candidateWeight(candidate pointCandidate) float64 {
	accuracy := candidate.AccuracyM
	if accuracy <= 0 {
		accuracy = 30
	}
	signalWeight := math.Pow(10, -80.0/10)
	if candidate.SignalDBM < 0 {
		signalWeight = math.Pow(10, candidate.SignalDBM/10)
	}
	return signalWeight / (accuracy*accuracy + 25)
}

func medianFloat(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 0 {
		return (sorted[middle-1] + sorted[middle]) / 2
	}
	return sorted[middle]
}

// MergeSessionPoints overlays current session AP estimates onto cached points
// while keeping one record per BSSID.
func MergeSessionPoints(points []Point, aps []aggregate.APSummary) []Point {
	merged := make(map[string]Point, len(points)+len(aps))
	for _, point := range points {
		merged[strings.ToLower(point.BSSID)] = point
	}
	for _, ap := range aps {
		bssid := strings.ToLower(ap.BSSID)
		if bssid == "" {
			continue
		}
		lat, lon, accuracy := 0.0, 0.0, 0.0
		if ap.Estimate != nil {
			lat, lon, accuracy = ap.Estimate.Lat, ap.Estimate.Lon, ap.Estimate.RadiusM
		} else if ap.Best != nil {
			lat, lon, accuracy = ap.Best.Lat, ap.Best.Lon, 30
		} else {
			continue
		}
		if !validPoint(lat, lon) {
			continue
		}
		signal := 0.0
		if ap.Best != nil {
			signal = float64(ap.Best.RSSIDBM)
		}
		existing, ok := merged[bssid]
		if !ok {
			existing = Point{BSSID: bssid}
		}
		existing.SSID = firstNonEmpty(ap.SSID, existing.SSID)
		existing.Lat = lat
		existing.Lon = lon
		existing.AccuracyM = accuracy
		if signal < 0 {
			existing.SignalDBM = signal
		}
		existing.Source = "own"
		existing.Kind = "wifi"
		existing.LastSeen = firstNonEmpty(ap.LastSeen, existing.LastSeen)
		merged[bssid] = existing
	}
	result := make([]Point, 0, len(merged))
	for _, point := range merged {
		result = append(result, point)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].BSSID < result[j].BSSID })
	return result
}

// FilterByDistance returns points within radiusM of origin, sorted by distance
// and then by signal strength. A positive limit returns only the closest
// matches.
func FilterByDistance(points []Point, origin geo.Point, radiusM float64, limit int) []Point {
	type ranked struct {
		point    Point
		distance float64
	}
	matches := make([]ranked, 0, len(points))
	for _, point := range points {
		if !validPoint(point.Lat, point.Lon) {
			continue
		}
		distance := geo.DistanceMeters(origin, geo.Point{Lat: point.Lat, Lon: point.Lon})
		if radiusM > 0 && distance > radiusM {
			continue
		}
		matches = append(matches, ranked{point: point, distance: distance})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if math.Abs(matches[i].distance-matches[j].distance) > 0.5 {
			return matches[i].distance < matches[j].distance
		}
		if matches[i].point.SignalDBM != matches[j].point.SignalDBM {
			return matches[i].point.SignalDBM > matches[j].point.SignalDBM
		}
		return matches[i].point.BSSID < matches[j].point.BSSID
	})
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	result := make([]Point, 0, len(matches))
	for _, match := range matches {
		result = append(result, match.point)
	}
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Filter returns points inside bounds. If limit is positive, own and more
// accurate points are kept first.
func Filter(points []Point, bounds geo.Bounds, limit int) []Point {
	result := make([]Point, 0, len(points))
	for _, point := range points {
		if !validPoint(point.Lat, point.Lon) || !bounds.Contains(geo.Point{Lat: point.Lat, Lon: point.Lon}) {
			continue
		}
		result = append(result, point)
	}
	if limit > 0 && len(result) > limit {
		sort.SliceStable(result, func(i, j int) bool {
			left, right := sourceRank(result[i].Source), sourceRank(result[j].Source)
			if left != right {
				return left > right
			}
			if result[i].AccuracyM != result[j].AccuracyM {
				return result[i].AccuracyM < result[j].AccuracyM
			}
			return result[i].BSSID < result[j].BSSID
		})
		result = result[:limit]
	}
	return result
}

// WriteAreaPoints builds and writes points for one atlas area. When force is
// false an existing points file is reused.
func (c *Cache) EnsureAreaPoints(dataRoot, atlasPath, area, pointsPath string, force bool) (*Document, error) {
	if area == "" && atlasPath != "" {
		area = AreaName(atlasPath)
	}
	if pointsPath == "" {
		pointsPath = c.PointsPathForArea(area)
	}
	if !force {
		if document, err := LoadPointsFile(pointsPath); err == nil &&
			document.Generation == PointsGeneration &&
			document.SourceStamp == sourceStamp(dataRoot, atlasPath) {
			Debugf("loaded %s: %d points", pointsPath, document.Count)
			return document, nil
		}
	}
	return c.WriteAreaPoints(dataRoot, atlasPath, area, pointsPath)
}

// WriteAreaPoints regenerates a points file from the local database and
// session aggregates.
func (c *Cache) WriteAreaPoints(dataRoot, atlasPath, area, pointsPath string) (*Document, error) {
	if area == "" && atlasPath != "" {
		area = AreaName(atlasPath)
	}
	if pointsPath == "" {
		pointsPath = c.PointsPathForArea(area)
	}
	bounds := geo.Bounds{Min: geo.Point{Lat: -90, Lon: -180}, Max: geo.Point{Lat: 90, Lon: 180}}
	atlasName := ""
	if atlasPath != "" {
		loaded, err := atlas.Load(atlasPath)
		if err != nil {
			return nil, err
		}
		bounds = loaded.BBox
		atlasName = filepath.Base(atlasPath)
	}
	points, err := BuildPoints(dataRoot, bounds)
	if err != nil {
		return nil, err
	}
	document := &Document{
		Schema:      PointsSchema,
		Area:        area,
		Atlas:       atlasName,
		BBox:        bounds,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
		SourceStamp: sourceStamp(dataRoot, atlasPath),
		Generation:  PointsGeneration,
		Count:       len(points),
		Points:      points,
	}
	Debugf("writing %s: %d points, atlas=%s", pointsPath, len(points), atlasName)
	if err := WritePointsFile(pointsPath, document); err != nil {
		return nil, err
	}
	return document, nil
}

// LoadPointsFile reads either a .json document or a .jsonl point stream.
func LoadPointsFile(path string) (*Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	document := &Document{Schema: PointsSchema}
	if strings.EqualFold(filepath.Ext(path), ".json") {
		if err := json.Unmarshal(data, document); err != nil {
			return nil, err
		}
	} else {
		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var point Point
			if err := json.Unmarshal([]byte(line), &point); err != nil {
				return nil, err
			}
			document.Points = append(document.Points, point)
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
	}
	if document.Schema == "" {
		document.Schema = PointsSchema
	}
	if metaPath := MetaPath(path); metaPath != "" {
		if metaData, err := os.ReadFile(metaPath); err == nil {
			var meta Meta
			if json.Unmarshal(metaData, &meta) == nil {
				if document.Area == "" {
					document.Area = meta.Area
				}
				if document.Atlas == "" {
					document.Atlas = meta.Atlas
				}
				if document.GeneratedAt == "" {
					document.GeneratedAt = meta.GeneratedAt
				}
				if document.SourceStamp == "" {
					document.SourceStamp = meta.SourceStamp
				}
				if document.Generation == 0 {
					document.Generation = meta.Generation
				}
				if document.BBox == (geo.Bounds{}) {
					document.BBox = meta.BBox
				}
			}
		}
	}
	document.Count = len(document.Points)
	if document.BBox == (geo.Bounds{}) && len(document.Points) > 0 {
		document.BBox = BBoxOfPoints(document.Points)
	}
	return document, nil
}

// WritePointsFile writes a points document atomically. A .json path writes one
// JSON document; any other extension writes JSONL plus a .meta.json sidecar.
func WritePointsFile(path string, document *Document) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if strings.EqualFold(filepath.Ext(path), ".json") {
		data, err := json.MarshalIndent(document, "", "\t")
		if err != nil {
			return err
		}
		data = append(data, '\n')
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}

	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	writer := bufio.NewWriter(file)
	for _, point := range document.Points {
		data, err := json.Marshal(point)
		if err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return err
		}
		if _, err := writer.Write(append(data, '\n')); err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := writer.Flush(); err != nil {
		_ = file.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if metaPath := MetaPath(path); metaPath != "" {
		meta := Meta{
			Schema:      PointsSchema,
			Area:        document.Area,
			Atlas:       document.Atlas,
			BBox:        document.BBox,
			GeneratedAt: document.GeneratedAt,
			SourceStamp: document.SourceStamp,
			Generation:  document.Generation,
			Count:       document.Count,
			Sources:     sourceCounts(document.Points),
		}
		data, err := json.MarshalIndent(meta, "", "\t")
		if err != nil {
			return err
		}
		data = append(data, '\n')
		if err := os.WriteFile(metaPath, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// BBoxOfPoints returns the bounding box of points.
func BBoxOfPoints(points []Point) geo.Bounds {
	var bounds geo.Bounds
	have := false
	for _, point := range points {
		if !validPoint(point.Lat, point.Lon) {
			continue
		}
		value := geo.Point{Lat: point.Lat, Lon: point.Lon}
		if !have {
			bounds = geo.Bounds{Min: value, Max: value}
			have = true
			continue
		}
		bounds = bounds.Union(geo.Bounds{Min: value, Max: value})
	}
	return bounds
}

func strongestSignals(db *positioning.DB) map[string]float64 {
	signals := map[string]float64{}
	if db == nil {
		return signals
	}
	for _, fingerprint := range db.Fingerprints {
		for _, observation := range fingerprint.Observations {
			if observation.RSSIDBM >= 0 {
				continue
			}
			previous, ok := signals[observation.BSSID]
			if !ok || observation.RSSIDBM > previous {
				signals[observation.BSSID] = observation.RSSIDBM
			}
		}
	}
	return signals
}

// SignalRadiusMeters approximates a Wi-Fi coverage radius from the strongest
// observed RSSI. Stronger signals produce larger circles.
func SignalRadiusMeters(signalDBM float64) float64 {
	if signalDBM >= 0 {
		return 0
	}
	radius := 5 * math.Pow(10, (signalDBM+90)/40)
	if radius < 5 {
		return 5
	}
	if radius > 120 {
		return 120
	}
	return radius
}

func normalizeSource(source string) string {
	source = strings.ToLower(strings.TrimSpace(source))
	switch source {
	case "", "local":
		return "local"
	case "wigle-csv":
		return "wigle"
	default:
		return source
	}
}

func sourceRank(source string) int {
	switch normalizeSource(source) {
	case "own":
		return 4
	case "wigle-kml":
		return 3
	case "wigle":
		return 2
	default:
		return 1
	}
}

func sourceCounts(points []Point) map[string]int {
	counts := map[string]int{}
	for _, point := range points {
		counts[normalizeSource(point.Source)]++
	}
	return counts
}

func sourceStamp(dataRoot, atlasPath string) string {
	files, _ := filepath.Glob(filepath.Join(dataRoot, "apdb", "*.jsonl"))
	sessionFiles, _ := filepath.Glob(filepath.Join(dataRoot, "sessions", "*", "scans.jsonl"))
	files = append(files, sessionFiles...)
	if atlasPath != "" {
		files = append(files, atlasPath)
	}
	sort.Strings(files)
	hash := sha256.New()
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		fmt.Fprintf(hash, "%s|%d|%d\n", path, info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func validPoint(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && !(lat == 0 && lon == 0)
}

func (d *Document) Summary() string {
	return fmt.Sprintf("%s: %d points", d.Area, len(d.Points))
}
