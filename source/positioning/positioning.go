// Package positioning provides the local, offline-first Wi-Fi positioning
// database and lookup algorithms.
package positioning

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"wifimap/geo"
	"wifimap/model"
)

// NetworkRecord is one known access point position.
type NetworkRecord struct {
	BSSID      string  `json:"bssid"`
	SSID       string  `json:"ssid,omitempty"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	AccuracyM  float64 `json:"accuracy_m,omitempty"`
	QoS        int     `json:"qos,omitempty"`
	Channel    int     `json:"channel,omitempty"`
	LastSeen   string  `json:"last_seen,omitempty"`
	LastUpdate string  `json:"last_update,omitempty"`
	Source     string  `json:"source,omitempty"`
}

// ObservationRecord is one historical Wi-Fi sighting, usually from WiGLE.
type ObservationRecord struct {
	BSSID      string  `json:"bssid"`
	SSID       string  `json:"ssid,omitempty"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	AccuracyM  float64 `json:"accuracy_m,omitempty"`
	SignalDBM  float64 `json:"signal_dbm,omitempty"`
	NoiseDBM   float64 `json:"noise_dbm,omitempty"`
	SNRDB      float64 `json:"snr_db,omitempty"`
	Time       string  `json:"time,omitempty"`
	LastUpdate string  `json:"last_update,omitempty"`
	Channel    int     `json:"channel,omitempty"`
	Frequency  int     `json:"frequency,omitempty"`
	Source     string  `json:"source,omitempty"`
}

// Fingerprint is a historical scan with a known receiver position.
type Fingerprint struct {
	Lat          float64       `json:"lat"`
	Lon          float64       `json:"lon"`
	AccuracyM    float64       `json:"accuracy_m,omitempty"`
	Time         string        `json:"time,omitempty"`
	Source       string        `json:"source,omitempty"`
	Observations []Observation `json:"observations"`
}

// Observation is the BSSID/RSSI subset used for matching.
type Observation struct {
	BSSID   string  `json:"bssid"`
	RSSIDBM float64 `json:"rssi_dbm"`
	Channel int     `json:"channel,omitempty"`
}

// DB is the local AP/fingerprint database.
type DB struct {
	APs          map[string]NetworkRecord
	Fingerprints []Fingerprint
	index        map[string][]int
}

// NewDB returns an empty positioning database.
func NewDB() *DB {
	return &DB{
		APs:   map[string]NetworkRecord{},
		index: map[string][]int{},
	}
}

// WriteDataDir writes apdb/wigle.jsonl and fingerprints/wigle.jsonl.
func WriteDataDir(root string, db *DB) error {
	if err := os.MkdirAll(filepath.Join(root, "apdb"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, "fingerprints"), 0o755); err != nil {
		return err
	}
	if err := writeJSONL(filepath.Join(root, "apdb", "wigle.jsonl"), db.APs); err != nil {
		return err
	}
	var own, wigle []Fingerprint
	for _, fingerprint := range db.Fingerprints {
		if fingerprint.Source == "own" {
			own = append(own, fingerprint)
		} else {
			wigle = append(wigle, fingerprint)
		}
	}
	if err := writeJSONL(filepath.Join(root, "fingerprints", "own.jsonl"), own); err != nil {
		return err
	}
	return writeJSONL(filepath.Join(root, "fingerprints", "wigle.jsonl"), wigle)
}

// SessionFingerprints extracts GPS-tagged scan batches from a wifimap session.
func SessionFingerprints(sessionDir string) ([]Fingerprint, error) {
	var fingerprints []Fingerprint
	err := readJSONL(filepath.Join(sessionDir, "scans.jsonl"), func(line []byte) error {
		var batch model.ScanBatch
		if err := json.Unmarshal(line, &batch); err != nil {
			return err
		}
		if batch.Fix == nil || len(batch.APs) < 3 {
			return nil
		}
		switch batch.Fix.Source {
		case "gpsd", "geoclue", "mock", "android-gps":
		default:
			// Do not feed inferred positions back into the fingerprint DB.
			return nil
		}
		fingerprint := Fingerprint{
			Lat:    batch.Fix.Lat,
			Lon:    batch.Fix.Lon,
			Time:   batch.TS,
			Source: "own",
		}
		if batch.Fix.EPHM != nil {
			fingerprint.AccuracyM = *batch.Fix.EPHM
		}
		for _, ap := range batch.APs {
			if ap.RSSIDBM == nil {
				continue
			}
			fingerprint.Observations = append(fingerprint.Observations, Observation{
				BSSID:   ap.BSSID,
				RSSIDBM: float64(*ap.RSSIDBM),
				Channel: ap.Channel,
			})
		}
		if len(fingerprint.Observations) >= 3 && validPoint(fingerprint.Lat, fingerprint.Lon) {
			fingerprints = append(fingerprints, fingerprint)
		}
		return nil
	})
	return fingerprints, err
}

// AddSessionFingerprints appends a session's GPS-tagged scans to the local
// own-fingerprint database. It returns the number of fingerprints written.
func AddSessionFingerprints(root, sessionDir string) (int, error) {
	fingerprints, err := SessionFingerprints(sessionDir)
	if err != nil {
		return 0, err
	}
	if len(fingerprints) == 0 {
		return 0, nil
	}
	dir := filepath.Join(root, "fingerprints")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	path := filepath.Join(dir, "own.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	defer writer.Flush()
	for _, fingerprint := range fingerprints {
		data, err := json.Marshal(fingerprint)
		if err != nil {
			return 0, err
		}
		if _, err := writer.Write(append(data, '\n')); err != nil {
			return 0, err
		}
	}
	return len(fingerprints), nil
}

// LoadFixtureDir loads sanitized networks.jsonl and observations.jsonl.
func LoadFixtureDir(dir string) (*DB, error) {
	db := NewDB()
	networks, err := LoadNetworks(filepath.Join(dir, "networks.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	db.AddNetworks(networks)
	observations, err := LoadObservations(filepath.Join(dir, "observations.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	db.AddObservationRecords(observations)
	return db, nil
}

// LoadDataDir loads apdb/*.jsonl and fingerprints/*.jsonl below root.
func LoadDataDir(root string) (*DB, error) {
	db := NewDB()
	networkFiles, _ := filepath.Glob(filepath.Join(root, "apdb", "*.jsonl"))
	for _, path := range networkFiles {
		records, err := LoadNetworks(path)
		if err != nil {
			return nil, err
		}
		db.AddNetworks(records)
	}
	fingerprintFiles, _ := filepath.Glob(filepath.Join(root, "fingerprints", "*.jsonl"))
	for _, path := range fingerprintFiles {
		var fingerprints []Fingerprint
		err := readJSONL(path, func(line []byte) error {
			var fingerprint Fingerprint
			if err := json.Unmarshal(line, &fingerprint); err != nil {
				return err
			}
			fingerprints = append(fingerprints, fingerprint)
			return nil
		})
		if err != nil {
			return nil, err
		}
		for _, fingerprint := range fingerprints {
			db.AddFingerprint(fingerprint)
		}
	}
	return db, nil
}

// MergeSummary reports what MergeDataDir added to a data directory.
type MergeSummary struct {
	AccessPoints int `json:"access_points"`
	Fingerprints int `json:"fingerprints"`
}

// MergeDataDir merges incoming records into the data directory below root and
// rewrites the normalized JSONL files. Fingerprints are deduplicated by source,
// time, position and observation count so repeated imports are idempotent.
func MergeDataDir(root string, incoming *DB) (*DB, MergeSummary, error) {
	db, err := LoadDataDir(root)
	if err != nil {
		db = NewDB()
	}
	before := len(db.APs)
	for _, record := range incoming.APs {
		db.AddNetworks([]NetworkRecord{record})
	}
	seen := make(map[string]bool, len(db.Fingerprints)+len(incoming.Fingerprints))
	for _, fingerprint := range db.Fingerprints {
		seen[fingerprintKey(fingerprint)] = true
	}
	added := 0
	for _, fingerprint := range incoming.Fingerprints {
		key := fingerprintKey(fingerprint)
		if seen[key] {
			continue
		}
		seen[key] = true
		db.AddFingerprint(fingerprint)
		added++
	}
	if err := WriteDataDir(root, db); err != nil {
		return db, MergeSummary{}, err
	}
	return db, MergeSummary{AccessPoints: len(db.APs) - before, Fingerprints: added}, nil
}

func fingerprintKey(fingerprint Fingerprint) string {
	return fmt.Sprintf("%s|%s|%.6f|%.6f|%d", fingerprint.Source, fingerprint.Time, fingerprint.Lat, fingerprint.Lon, len(fingerprint.Observations))
}

// LoadNetworks reads network JSONL records.
func LoadNetworks(path string) ([]NetworkRecord, error) {
	var records []NetworkRecord
	err := readJSONL(path, func(line []byte) error {
		var record NetworkRecord
		if err := json.Unmarshal(line, &record); err != nil {
			return err
		}
		records = append(records, record)
		return nil
	})
	return records, err
}

// LoadObservations reads observation JSONL records.
func LoadObservations(path string) ([]ObservationRecord, error) {
	var records []ObservationRecord
	err := readJSONL(path, func(line []byte) error {
		var record ObservationRecord
		if err := json.Unmarshal(line, &record); err != nil {
			return err
		}
		records = append(records, record)
		return nil
	})
	return records, err
}

// AddNetworks merges AP positions into the database.
func (db *DB) AddNetworks(records []NetworkRecord) {
	if db.APs == nil {
		db.APs = map[string]NetworkRecord{}
	}
	for _, record := range records {
		if record.BSSID == "" || !validPoint(record.Lat, record.Lon) {
			continue
		}
		if record.Source == "" {
			record.Source = "local"
		}
		existing, ok := db.APs[record.BSSID]
		if !ok {
			db.APs[record.BSSID] = record
			continue
		}
		existingRank := sourceRank(existing.Source)
		recordRank := sourceRank(record.Source)
		if recordRank < existingRank {
			continue
		}
		if recordRank > existingRank || record.QoS > existing.QoS {
			db.APs[record.BSSID] = record
		}
	}
}

func sourceRank(source string) int {
	switch source {
	case "own":
		return 3
	case "wigle-kml":
		return 2
	case "wigle", "local", "":
		return 1
	default:
		return 1
	}
}

// AddObservationRecords converts historical observations into coarse
// fingerprints by grouping observations with the same time and position.
func (db *DB) AddObservationRecords(records []ObservationRecord) {
	type group struct {
		lat, lon float64
		accuracy float64
		time     string
		seen     map[string]ObservationRecord
	}
	groups := map[string]*group{}
	for _, record := range records {
		if record.BSSID == "" || !validPoint(record.Lat, record.Lon) || record.SignalDBM == 0 {
			continue
		}
		key := fmt.Sprintf("%s|%.5f|%.5f", record.Time, record.Lat, record.Lon)
		entry := groups[key]
		if entry == nil {
			entry = &group{lat: record.Lat, lon: record.Lon, accuracy: record.AccuracyM, time: record.Time, seen: map[string]ObservationRecord{}}
			groups[key] = entry
		}
		if record.AccuracyM > entry.accuracy {
			entry.accuracy = record.AccuracyM
		}
		previous, ok := entry.seen[record.BSSID]
		if !ok || record.SignalDBM > previous.SignalDBM {
			entry.seen[record.BSSID] = record
		}
	}
	for _, entry := range groups {
		if len(entry.seen) < 3 {
			continue
		}
		fingerprint := Fingerprint{
			Lat:       entry.lat,
			Lon:       entry.lon,
			AccuracyM: entry.accuracy,
			Time:      entry.time,
			Source:    "wigle",
		}
		for _, record := range entry.seen {
			fingerprint.Observations = append(fingerprint.Observations, Observation{
				BSSID:   record.BSSID,
				RSSIDBM: record.SignalDBM,
				Channel: record.Channel,
			})
		}
		db.AddFingerprint(fingerprint)
	}
}

// AddFingerprint adds one fingerprint and updates the BSSID index.
func (db *DB) AddFingerprint(fingerprint Fingerprint) {
	if !validPoint(fingerprint.Lat, fingerprint.Lon) || len(fingerprint.Observations) < 3 {
		return
	}
	if fingerprint.Source == "" {
		fingerprint.Source = "local"
	}
	index := len(db.Fingerprints)
	db.Fingerprints = append(db.Fingerprints, fingerprint)
	for _, observation := range fingerprint.Observations {
		db.index[observation.BSSID] = append(db.index[observation.BSSID], index)
	}
}

// ErrNoMatch means no local fingerprint or AP position matched the scan.
var ErrNoMatch = errors.New("no local position match")

// Options controls local positioning.
type Options struct {
	MinShared     int
	MaxCandidates int
	MinAPs        int
}

// Result is the estimated receiver position.
type Result struct {
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	AccuracyM float64 `json:"accuracy_m"`
	Method    string  `json:"method"`
	Shared    int     `json:"shared"`
	Source    string  `json:"source"`
}

// Locate estimates the receiver position using local fingerprints first,
// followed by a weighted AP position centroid.
func (db *DB) Locate(scan []model.Observation, opts Options) (*Result, error) {
	if opts.MinShared <= 0 {
		opts.MinShared = 3
	}
	if opts.MaxCandidates <= 0 {
		opts.MaxCandidates = 5
	}
	if opts.MinAPs <= 0 {
		opts.MinAPs = 3
	}
	measurements := map[string]float64{}
	for _, observation := range scan {
		if observation.RSSIDBM == nil || *observation.RSSIDBM == 0 {
			continue
		}
		value := float64(*observation.RSSIDBM)
		if previous, ok := measurements[observation.BSSID]; !ok || value > previous {
			measurements[observation.BSSID] = value
		}
	}
	if len(measurements) == 0 {
		return nil, ErrNoMatch
	}

	type candidate struct {
		index  int
		score  float64
		diff   float64
		shared int
	}
	candidates := map[int]*candidate{}
	for bssid, rssi := range measurements {
		for _, index := range db.index[bssid] {
			fingerprint := db.Fingerprints[index]
			entry := candidates[index]
			if entry == nil {
				entry = &candidate{index: index}
				candidates[index] = entry
			}
			entry.score += 100
			entry.shared++
			for _, observation := range fingerprint.Observations {
				if observation.BSSID == bssid {
					diff := math.Abs(observation.RSSIDBM - rssi)
					entry.diff += diff
					entry.score -= diff / 10
					break
				}
			}
			if fingerprint.Source == "own" {
				entry.score += 20
			}
		}
	}
	var ranked []*candidate
	for _, entry := range candidates {
		if entry.shared < opts.MinShared {
			continue
		}
		ranked = append(ranked, entry)
	}
	sort.Slice(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	if len(ranked) > opts.MaxCandidates {
		ranked = ranked[:opts.MaxCandidates]
	}
	if len(ranked) > 0 {
		var sumWeight, sumLat, sumLon float64
		var maxAccuracy, minLat, maxLat, minLon, maxLon float64
		maxAccuracy = 0
		for index, entry := range ranked {
			fingerprint := db.Fingerprints[entry.index]
			weight := 1 / (entry.diff/math.Max(1, float64(entry.shared)) + 5)
			sumWeight += weight
			sumLat += weight * fingerprint.Lat
			sumLon += weight * fingerprint.Lon
			if fingerprint.AccuracyM > maxAccuracy {
				maxAccuracy = fingerprint.AccuracyM
			}
			if index == 0 {
				minLat, maxLat, minLon, maxLon = fingerprint.Lat, fingerprint.Lat, fingerprint.Lon, fingerprint.Lon
			}
			minLat = math.Min(minLat, fingerprint.Lat)
			maxLat = math.Max(maxLat, fingerprint.Lat)
			minLon = math.Min(minLon, fingerprint.Lon)
			maxLon = math.Max(maxLon, fingerprint.Lon)
		}
		lat := sumLat / sumWeight
		lon := sumLon / sumWeight
		spread := geo.DistanceMeters(geo.Point{Lat: minLat, Lon: minLon}, geo.Point{Lat: maxLat, Lon: maxLon})
		accuracy := math.Max(15, math.Max(maxAccuracy, spread/2))
		return &Result{
			Lat:       lat,
			Lon:       lon,
			AccuracyM: accuracy,
			Method:    "fingerprint-knn",
			Shared:    ranked[0].shared,
			Source:    db.Fingerprints[ranked[0].index].Source,
		}, nil
	}

	var sumWeight, sumLat, sumLon, sumAccuracy float64
	count := 0
	for bssid, rssi := range measurements {
		ap, ok := db.APs[bssid]
		if !ok || !validPoint(ap.Lat, ap.Lon) {
			continue
		}
		accuracy := ap.AccuracyM
		if accuracy <= 0 {
			accuracy = 30
		}
		weight := math.Pow(10, rssi/10) / (accuracy*accuracy + 25)
		sumWeight += weight
		sumLat += weight * ap.Lat
		sumLon += weight * ap.Lon
		sumAccuracy += accuracy
		count++
	}
	if count >= opts.MinAPs && sumWeight > 0 {
		lat := sumLat / sumWeight
		lon := sumLon / sumWeight
		accuracy := math.Max(30, sumAccuracy/float64(count)+20)
		return &Result{
			Lat:       lat,
			Lon:       lon,
			AccuracyM: accuracy,
			Method:    "ap-centroid",
			Shared:    count,
			Source:    "local",
		}, nil
	}
	return nil, ErrNoMatch
}

// LocateScan implements the sampler scan locator interface.
func (db *DB) LocateScan(_ context.Context, scan []model.Observation) (*Result, error) {
	return db.Locate(scan, Options{})
}

// Fix converts a result into a model.GPSFix.
func (r *Result) Fix(now string) model.GPSFix {
	accuracy := r.AccuracyM
	source := r.Source
	switch source {
	case "", "local", "own":
		source = "local-wps"
	}
	return model.GPSFix{
		V:         model.Version,
		TS:        now,
		Lat:       r.Lat,
		Lon:       r.Lon,
		EPHM:      &accuracy,
		Mode:      2,
		Source:    source,
		ValidTime: true,
	}
}

func writeJSONL(path string, value any) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	writer := bufio.NewWriter(file)
	defer writer.Flush()
	encode := func(item any) error {
		data, err := json.Marshal(item)
		if err != nil {
			return err
		}
		if _, err := writer.Write(data); err != nil {
			return err
		}
		return writer.WriteByte('\n')
	}
	switch typed := value.(type) {
	case map[string]NetworkRecord:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if err := encode(typed[key]); err != nil {
				return err
			}
		}
	case []Fingerprint:
		for _, item := range typed {
			if err := encode(item); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported JSONL type %T", value)
	}
	return nil
}

func readJSONL(path string, callback func([]byte) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if err := callback([]byte(line)); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func validPoint(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && !(lat == 0 && lon == 0)
}
