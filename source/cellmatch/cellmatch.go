// Package cellmatch groups recorded cell observations into physical sites and
// matches them against candidate communication towers.
package cellmatch

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"wifimap/geo"
	"wifimap/osmtowers"
)

// Observation is one recorded cell sighting with its attached GPS fix.
type Observation struct {
	CellKey   string
	Type      string
	MCC       string
	MNC       string
	LAC       int64
	TAC       int64
	CID       int64
	PCI       int
	ARFCN     int
	SignalDBM int
	Lat       float64
	Lon       float64
	EPHM      float64
	TS        string
}

// Candidate is one tower considered for a site.
type Candidate struct {
	Tower                   osmtowers.Tower `json:"tower"`
	DistanceM               float64         `json:"distance_m,omitempty"`
	MaxObservationDistanceM float64         `json:"max_observation_distance_m,omitempty"`
	ScoreDB                 float64         `json:"score_db"`
	SlopeDBPerDecade        float64         `json:"slope_db_per_decade,omitempty"`
	InterceptDB             float64         `json:"intercept_db,omitempty"`
	Observations            int             `json:"observations"`
	InCluster               bool            `json:"in_cluster,omitempty"`
}

// Site is one physical cell site and its best tower candidates.
type Site struct {
	SiteKey        string      `json:"site_key"`
	Radio          string      `json:"radio,omitempty"`
	MCC            string      `json:"mcc,omitempty"`
	MNC            string      `json:"mnc,omitempty"`
	TAC            int64       `json:"tac,omitempty"`
	ENB            int64       `json:"enb,omitempty"`
	Lat            float64     `json:"lat,omitempty"`
	Lon            float64     `json:"lon,omitempty"`
	RadiusM        float64     `json:"radius_m,omitempty"`
	ObservedRangeM float64     `json:"observed_range_m,omitempty"`
	Method         string      `json:"method,omitempty"`
	Confidence     string      `json:"confidence,omitempty"`
	MastConfidence string      `json:"mast_confidence,omitempty"`
	Ambiguous      bool        `json:"ambiguous,omitempty"`
	Observations   int         `json:"observations,omitempty"`
	CellKeys       []string    `json:"cell_keys,omitempty"`
	Sectors        []int       `json:"sectors,omitempty"`
	Candidates     []Candidate `json:"candidates,omitempty"`
}

// Link is one recorded scan position linked to the tower it was connected to.
type Link struct {
	SiteKey   string  `json:"site_key"`
	CellKey   string  `json:"cell_key,omitempty"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	TowerLat  float64 `json:"tower_lat"`
	TowerLon  float64 `json:"tower_lon"`
	SignalDBM int     `json:"signal_dbm,omitempty"`
	TS        string  `json:"ts,omitempty"`
}

// Options controls site matching.
type Options struct {
	MaxRangeM      float64
	SearchRadiusM  float64
	ClusterRadiusM float64
	NearbyRadiusM  float64
	MaxScoreDB     float64
	MaxCandidates  int
}

// NormalizeRadio maps Android radio names onto a small canonical set.
func NormalizeRadio(value string) string {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "4G", "LTE", "LTECATM", "NBIOT":
		return "LTE"
	case "5G", "NR":
		return "NR"
	case "3G", "UMTS", "WCDMA", "HSPA", "HSPA+", "HSDPA", "HSUPA", "TDSCDMA":
		return "UMTS"
	case "2G", "GSM", "EDGE", "GPRS":
		return "GSM"
	case "CDMA", "1XRTT", "EVDO", "EVDO_0", "EVDO_A", "EVDO_B", "EHRPD", "IS95A", "IS95B":
		return "CDMA"
	default:
		return strings.ToUpper(strings.TrimSpace(value))
	}
}

// SiteKeyFromParts returns the canonical site identity for one cell.
func SiteKeyFromParts(radio, mcc, mnc string, lac, tac, cid int64) string {
	radio = NormalizeRadio(radio)
	if radio == "" {
		return ""
	}
	mcc = strings.TrimSpace(mcc)
	mnc = strings.TrimSpace(mnc)
	area := lac
	if radio == "LTE" || radio == "NR" {
		if tac != 0 {
			area = tac
		}
	}
	if radio == "CDMA" {
		return ""
	}
	if area == 0 || cid == 0 {
		return ""
	}
	if radio == "LTE" {
		enb := cid >> 8
		return fmt.Sprintf("lte|%s|%s|%d|%d", mcc, mnc, area, enb)
	}
	// NR gNB identity depends on the operator's gNB ID length. Keep NR cells
	// separate until that information is available. GSM/UMTS are kept separate
	// for the same reason: CID runs alone are not reliable enough for now.
	return fmt.Sprintf("%s|%s|%s|%d|%d", strings.ToLower(radio), mcc, mnc, area, cid)
}

// SiteKey returns the canonical site identity for an observation.
func SiteKey(obs Observation) string {
	return SiteKeyFromParts(obs.Type, obs.MCC, obs.MNC, obs.LAC, obs.TAC, obs.CID)
}

// Sector returns the sector suffix when one can be derived.
func Sector(obs Observation) int {
	if NormalizeRadio(obs.Type) == "LTE" {
		return int(obs.CID & 0xff)
	}
	return 0
}

// Match groups observations by site and scores the supplied towers.
func Match(observations []Observation, towers []osmtowers.Tower, opts Options) []Site {
	opts = withDefaults(opts)
	groups := map[string][]Observation{}
	for _, obs := range observations {
		key := SiteKey(obs)
		if key == "" {
			continue
		}
		groups[key] = append(groups[key], obs)
	}
	sites := make([]Site, 0, len(groups))
	for key, group := range groups {
		sites = append(sites, matchSite(key, group, towers, opts))
	}
	sort.Slice(sites, func(i, j int) bool { return sites[i].SiteKey < sites[j].SiteKey })
	return sites
}

func matchSite(key string, observations []Observation, towers []osmtowers.Tower, opts Options) Site {
	first := observations[0]
	radio := NormalizeRadio(first.Type)
	area := first.LAC
	if radio == "LTE" || radio == "NR" {
		if first.TAC != 0 {
			area = first.TAC
		}
	}
	site := Site{
		SiteKey:      key,
		Radio:        radio,
		MCC:          strings.TrimSpace(first.MCC),
		MNC:          strings.TrimSpace(first.MNC),
		TAC:          area,
		Observations: len(observations),
	}
	if radio == "LTE" && first.CID != 0 {
		site.ENB = first.CID >> 8
	}
	site.CellKeys = uniqueStrings(observations, func(obs Observation) string { return obs.CellKey })
	site.Sectors = uniqueInts(observations, Sector)

	positioned := make([]Observation, 0, len(observations))
	cells := make([]geo.Point, 0, len(observations))
	for _, obs := range observations {
		if obs.SignalDBM >= 0 || !(geo.Point{Lat: obs.Lat, Lon: obs.Lon}).Valid() {
			continue
		}
		if obs.Lat == 0 && obs.Lon == 0 {
			continue
		}
		positioned = append(positioned, obs)
		cells = append(cells, geo.Point{Lat: obs.Lat, Lon: obs.Lon})
	}
	if len(positioned) == 0 {
		site.Method = "no-position"
		site.Confidence = "none"
		site.MastConfidence = "none"
		return site
	}
	site.Observations = len(positioned)
	if len(towers) == 0 {
		site.Method = "no-tower-candidate"
		site.Confidence = "none"
		site.MastConfidence = "none"
		return site
	}

	candidates := make([]Candidate, 0, len(towers))
	for _, tower := range towers {
		if !(geo.Point{Lat: tower.Lat, Lon: tower.Lon}).Valid() {
			continue
		}
		candidate, ok := scoreTower(tower, positioned, opts)
		if ok {
			candidates = append(candidates, candidate)
		}
	}
	if len(candidates) == 0 {
		site.Method = "no-tower-candidate"
		site.Confidence = "none"
		site.MastConfidence = "none"
		return site
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if math.Abs(candidates[i].ScoreDB-candidates[j].ScoreDB) > 0.05 {
			return candidates[i].ScoreDB < candidates[j].ScoreDB
		}
		return candidates[i].DistanceM < candidates[j].DistanceM
	})

	best := candidates[0]
	core := make([]Candidate, 0, len(candidates))
	for index := range candidates {
		if geo.DistanceMeters(
			geo.Point{Lat: best.Tower.Lat, Lon: best.Tower.Lon},
			geo.Point{Lat: candidates[index].Tower.Lat, Lon: candidates[index].Tower.Lon},
		) <= opts.ClusterRadiusM {
			candidates[index].InCluster = true
			core = append(core, candidates[index])
		}
	}
	if len(core) == 0 {
		core = append(core, best)
	}
	var latSum, lonSum float64
	for _, candidate := range core {
		latSum += candidate.Tower.Lat
		lonSum += candidate.Tower.Lon
	}
	anchorLat := latSum / float64(len(core))
	anchorLon := lonSum / float64(len(core))
	radius := 15.0
	for _, candidate := range core {
		distance := geo.DistanceMeters(
			geo.Point{Lat: anchorLat, Lon: anchorLon},
			geo.Point{Lat: candidate.Tower.Lat, Lon: candidate.Tower.Lon},
		)
		if distance+10 > radius {
			radius = distance + 10
		}
	}
	site.Lat = anchorLat
	site.Lon = anchorLon
	site.RadiusM = radius
	for _, candidate := range core {
		if candidate.MaxObservationDistanceM > site.ObservedRangeM {
			site.ObservedRangeM = candidate.MaxObservationDistanceM
		}
	}
	site.Method = "osm-tower"
	if len(core) > 1 {
		site.Method = "osm-tower-cluster"
	}

	ambiguous := false
	if len(candidates) > 1 {
		second := candidates[1]
		if second.ScoreDB-best.ScoreDB < 3.0 &&
			geo.DistanceMeters(
				geo.Point{Lat: best.Tower.Lat, Lon: best.Tower.Lon},
				geo.Point{Lat: second.Tower.Lat, Lon: second.Tower.Lon},
			) <= opts.NearbyRadiusM {
			ambiguous = true
		}
	}
	site.Ambiguous = ambiguous
	switch {
	case best.ScoreDB <= 10 && len(positioned) >= 2:
		site.Confidence = "high"
	case best.ScoreDB <= opts.MaxScoreDB:
		site.Confidence = "medium"
	default:
		site.Confidence = "low"
	}
	if ambiguous {
		site.MastConfidence = "low"
	} else if best.ScoreDB <= 10 {
		site.MastConfidence = "high"
	} else {
		site.MastConfidence = "medium"
	}

	if len(candidates) > opts.MaxCandidates {
		candidates = candidates[:opts.MaxCandidates]
	}
	site.Candidates = candidates
	return site
}

func scoreTower(tower osmtowers.Tower, observations []Observation, opts Options) (Candidate, bool) {
	candidate := Candidate{Tower: tower, Observations: len(observations)}
	towerPoint := geo.Point{Lat: tower.Lat, Lon: tower.Lon}
	var strongestDistance float64
	strongestSignal := 1
	for _, obs := range observations {
		distance := geo.DistanceMeters(towerPoint, geo.Point{Lat: obs.Lat, Lon: obs.Lon})
		if distance > opts.SearchRadiusM {
			return Candidate{}, false
		}
		if distance > candidate.MaxObservationDistanceM {
			candidate.MaxObservationDistanceM = distance
		}
		if obs.SignalDBM < strongestSignal {
			strongestSignal = obs.SignalDBM
			strongestDistance = distance
		}
	}
	if candidate.MaxObservationDistanceM > opts.MaxRangeM {
		return Candidate{}, false
	}
	candidate.DistanceM = strongestDistance

	if len(observations) >= 2 {
		xs := make([]float64, 0, len(observations))
		ys := make([]float64, 0, len(observations))
		for _, obs := range observations {
			distance := geo.DistanceMeters(towerPoint, geo.Point{Lat: obs.Lat, Lon: obs.Lon})
			if distance < 5 {
				distance = 5
			}
			xs = append(xs, math.Log10(distance))
			ys = append(ys, float64(obs.SignalDBM))
		}
		slope, intercept, ok := linearFit(xs, ys)
		if !ok {
			return Candidate{}, false
		}
		candidate.SlopeDBPerDecade = slope
		candidate.InterceptDB = intercept
		residual := 0.0
		for index := range xs {
			predicted := intercept + slope*xs[index]
			delta := ys[index] - predicted
			residual += delta * delta
		}
		candidate.ScoreDB = math.Sqrt(residual / float64(len(xs)))
		// A slope outside this range is not a plausible urban path-loss curve.
		if slope > -10 || slope < -70 {
			candidate.ScoreDB += 20
		}
		return candidate, true
	}

	// A single observation cannot fit a path-loss curve. Use a fixed prior so
	// nearby towers are preferred, and mark the site confidence as low later.
	slope := -35.0
	intercept := -32.0
	distance := geo.DistanceMeters(towerPoint, geo.Point{Lat: observations[0].Lat, Lon: observations[0].Lon})
	if distance < 5 {
		distance = 5
	}
	predicted := intercept + slope*math.Log10(distance)
	candidate.SlopeDBPerDecade = slope
	candidate.InterceptDB = intercept
	candidate.ScoreDB = math.Abs(float64(observations[0].SignalDBM) - predicted)
	return candidate, true
}

func linearFit(xs, ys []float64) (slope, intercept float64, ok bool) {
	if len(xs) != len(ys) || len(xs) < 2 {
		return 0, 0, false
	}
	var xMean, yMean float64
	for index := range xs {
		xMean += xs[index]
		yMean += ys[index]
	}
	xMean /= float64(len(xs))
	yMean /= float64(len(ys))
	var numerator, denominator float64
	for index := range xs {
		dx := xs[index] - xMean
		numerator += dx * (ys[index] - yMean)
		denominator += dx * dx
	}
	if denominator == 0 {
		return 0, 0, false
	}
	slope = numerator / denominator
	intercept = yMean - slope*xMean
	return slope, intercept, true
}

func withDefaults(opts Options) Options {
	if opts.MaxRangeM <= 0 {
		opts.MaxRangeM = 8000
	}
	if opts.SearchRadiusM <= 0 {
		opts.SearchRadiusM = 8000
	}
	if opts.ClusterRadiusM <= 0 {
		opts.ClusterRadiusM = 25
	}
	if opts.NearbyRadiusM <= 0 {
		opts.NearbyRadiusM = 100
	}
	if opts.MaxScoreDB <= 0 {
		opts.MaxScoreDB = 18
	}
	if opts.MaxCandidates <= 0 {
		opts.MaxCandidates = 10
	}
	return opts
}

func uniqueStrings(observations []Observation, value func(Observation) string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(observations))
	for _, obs := range observations {
		text := strings.TrimSpace(value(obs))
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		result = append(result, text)
	}
	sort.Strings(result)
	return result
}

func uniqueInts(observations []Observation, value func(Observation) int) []int {
	seen := map[int]bool{}
	result := make([]int, 0, len(observations))
	for _, obs := range observations {
		number := value(obs)
		if seen[number] {
			continue
		}
		seen[number] = true
		result = append(result, number)
	}
	sort.Ints(result)
	return result
}

// Links returns one connection line per recorded scan position and matched
// site. Multiple cells of the same site at the same scan are collapsed into a
// single line.
func Links(observations []Observation, sites []Site) []Link {
	byKey := make(map[string]Site, len(sites))
	for _, site := range sites {
		byKey[site.SiteKey] = site
	}
	links := make([]Link, 0, len(observations))
	seen := map[string]bool{}
	for _, obs := range observations {
		siteKey := SiteKey(obs)
		site, ok := byKey[siteKey]
		if !ok {
			continue
		}
		towerLat, towerLon, ok := siteTowerPoint(site)
		if !ok {
			continue
		}
		if !(geo.Point{Lat: obs.Lat, Lon: obs.Lon}).Valid() || (obs.Lat == 0 && obs.Lon == 0) {
			continue
		}
		key := fmt.Sprintf("%s|%.7f|%.7f|%s", siteKey, obs.Lat, obs.Lon, obs.TS)
		if seen[key] {
			continue
		}
		seen[key] = true
		links = append(links, Link{
			SiteKey:   siteKey,
			CellKey:   obs.CellKey,
			Lat:       obs.Lat,
			Lon:       obs.Lon,
			TowerLat:  towerLat,
			TowerLon:  towerLon,
			SignalDBM: obs.SignalDBM,
			TS:        obs.TS,
		})
	}
	sort.SliceStable(links, func(i, j int) bool {
		if links[i].TS != links[j].TS {
			return links[i].TS < links[j].TS
		}
		if links[i].SiteKey != links[j].SiteKey {
			return links[i].SiteKey < links[j].SiteKey
		}
		return links[i].CellKey < links[j].CellKey
	})
	return links
}

func siteTowerPoint(site Site) (float64, float64, bool) {
	if len(site.Candidates) > 0 {
		tower := site.Candidates[0].Tower
		if (geo.Point{Lat: tower.Lat, Lon: tower.Lon}).Valid() {
			return tower.Lat, tower.Lon, true
		}
	}
	if (geo.Point{Lat: site.Lat, Lon: site.Lon}).Valid() && (site.Lat != 0 || site.Lon != 0) {
		return site.Lat, site.Lon, true
	}
	return 0, 0, false
}

// ParseCellKey is a small helper for tests and callers that only have the
// Android "mccmnc_tac_cid" key.
func ParseCellKey(value string) (mcc, mnc string, tac, cid int64, ok bool) {
	parts := strings.Split(strings.TrimSpace(value), "_")
	if len(parts) != 3 {
		return "", "", 0, 0, false
	}
	prefix := parts[0]
	if len(prefix) < 5 {
		return "", "", 0, 0, false
	}
	mcc = prefix[:3]
	mnc = prefix[3:]
	tac, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", "", 0, 0, false
	}
	cid, err = strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return "", "", 0, 0, false
	}
	return mcc, mnc, tac, cid, true
}
