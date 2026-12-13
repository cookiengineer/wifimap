package positioning

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wifimap/geo"
	"wifimap/model"
)

func scan(rssi map[string]int) []model.Observation {
	var result []model.Observation
	for bssid, value := range rssi {
		v := value
		result = append(result, model.Observation{BSSID: bssid, RSSIDBM: &v})
	}
	return result
}

func TestFingerprintLocate(t *testing.T) {
	db := NewDB()
	db.AddFingerprint(Fingerprint{
		Lat: 52.5200, Lon: 13.4050, AccuracyM: 10, Source: "own",
		Observations: []Observation{
			{BSSID: "aa:00:00:00:00:01", RSSIDBM: -50},
			{BSSID: "aa:00:00:00:00:02", RSSIDBM: -60},
			{BSSID: "aa:00:00:00:00:03", RSSIDBM: -70},
		},
	})
	db.AddFingerprint(Fingerprint{
		Lat: 52.5300, Lon: 13.4150, AccuracyM: 20, Source: "wigle",
		Observations: []Observation{
			{BSSID: "aa:00:00:00:00:01", RSSIDBM: -75},
			{BSSID: "aa:00:00:00:00:02", RSSIDBM: -78},
			{BSSID: "aa:00:00:00:00:03", RSSIDBM: -80},
		},
	})
	result, err := db.Locate(scan(map[string]int{
		"aa:00:00:00:00:01": -51,
		"aa:00:00:00:00:02": -61,
		"aa:00:00:00:00:03": -69,
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Method != "fingerprint-knn" || result.Shared != 3 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.Lat < 52.51 || result.Lat > 52.54 {
		t.Fatalf("unexpected latitude: %+v", result)
	}
	if result.Source != "own" {
		t.Fatalf("expected own fingerprint, got %+v", result)
	}
}

func TestAPCentroid(t *testing.T) {
	db := NewDB()
	db.AddNetworks([]NetworkRecord{
		{BSSID: "bb:00:00:00:00:01", Lat: 52.52, Lon: 13.40, AccuracyM: 20, QoS: 5},
		{BSSID: "bb:00:00:00:00:02", Lat: 52.52, Lon: 13.41, AccuracyM: 20, QoS: 5},
		{BSSID: "bb:00:00:00:00:03", Lat: 52.53, Lon: 13.40, AccuracyM: 20, QoS: 5},
	})
	result, err := db.Locate(scan(map[string]int{
		"bb:00:00:00:00:01": -50,
		"bb:00:00:00:00:02": -55,
		"bb:00:00:00:00:03": -60,
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Method != "ap-centroid" || result.Shared != 3 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestObservationGrouping(t *testing.T) {
	db := NewDB()
	db.AddObservationRecords([]ObservationRecord{
		{BSSID: "cc:00:00:00:00:01", Lat: 52.52, Lon: 13.40, SignalDBM: -50, Time: "2020-01-01T10:00:00Z"},
		{BSSID: "cc:00:00:00:00:02", Lat: 52.52, Lon: 13.40, SignalDBM: -60, Time: "2020-01-01T10:00:00Z"},
		{BSSID: "cc:00:00:00:00:03", Lat: 52.52, Lon: 13.40, SignalDBM: -70, Time: "2020-01-01T10:00:00Z"},
		{BSSID: "cc:00:00:00:00:04", Lat: 52.52, Lon: 13.40, SignalDBM: -80, Time: "2020-01-01T10:00:00Z"},
	})
	if len(db.Fingerprints) != 1 {
		t.Fatalf("got %d fingerprints", len(db.Fingerprints))
	}
	result, err := db.Locate(scan(map[string]int{
		"cc:00:00:00:00:01": -51,
		"cc:00:00:00:00:02": -61,
		"cc:00:00:00:00:03": -71,
	}), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Source != "wigle" {
		t.Fatalf("unexpected source: %+v", result)
	}
}

func TestWiGLEFixture(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "wigle")
	if _, err := os.Stat(filepath.Join(dir, "networks.jsonl")); err != nil {
		t.Skip("WiGLE fixture not generated")
	}
	db, err := LoadFixtureDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.APs) == 0 || len(db.Fingerprints) == 0 {
		t.Fatalf("unexpected fixture DB: %d APs, %d fingerprints", len(db.APs), len(db.Fingerprints))
	}
	fingerprint := db.Fingerprints[0]
	var scan []model.Observation
	for _, observation := range fingerprint.Observations {
		rssi := int(observation.RSSIDBM)
		scan = append(scan, model.Observation{BSSID: observation.BSSID, RSSIDBM: &rssi})
	}
	result, err := db.Locate(scan, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Method != "fingerprint-knn" {
		t.Fatalf("unexpected method: %+v", result)
	}
	distance := geo.DistanceMeters(geo.Point{Lat: fingerprint.Lat, Lon: fingerprint.Lon}, geo.Point{Lat: result.Lat, Lon: result.Lon})
	if distance > 1000 {
		t.Fatalf("fixture estimate too far: %.0f m (%+v)", distance, result)
	}
}

func TestAddSessionFingerprints(t *testing.T) {
	for _, source := range []string{"gpsd", "android-gps"} {
		t.Run(source, func(t *testing.T) {
			root := t.TempDir()
			session := filepath.Join(root, "session")
			if err := os.MkdirAll(session, 0o755); err != nil {
				t.Fatal(err)
			}
			rssi1, rssi2, rssi3 := -50, -60, -70
			batch := model.ScanBatch{
				V:      1,
				TS:     "2020-01-01T10:00:00Z",
				Origin: "mock",
				Fix:    &model.FixSummary{Lat: 52.52, Lon: 13.40, Source: source},
				APs: []model.Observation{
					{BSSID: "ee:00:00:00:00:01", RSSIDBM: &rssi1},
					{BSSID: "ee:00:00:00:00:02", RSSIDBM: &rssi2},
					{BSSID: "ee:00:00:00:00:03", RSSIDBM: &rssi3},
				},
			}
			data, _ := json.Marshal(batch)
			if err := os.WriteFile(filepath.Join(session, "scans.jsonl"), append(data, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			count, err := AddSessionFingerprints(root, session)
			if err != nil || count != 1 {
				t.Fatalf("count=%d err=%v", count, err)
			}
			db, err := LoadDataDir(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(db.Fingerprints) != 1 || db.Fingerprints[0].Source != "own" {
				t.Fatalf("unexpected DB: %+v", db.Fingerprints)
			}
		})
	}
}

func TestLoadFixtureDir(t *testing.T) {
	dir := t.TempDir()
	network := NetworkRecord{BSSID: "dd:00:00:00:00:01", Lat: 52.52, Lon: 13.40, QoS: 5, Source: "wigle"}
	data, _ := json.Marshal(network)
	if err := os.WriteFile(filepath.Join(dir, "networks.jsonl"), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	observation := ObservationRecord{BSSID: "dd:00:00:00:00:02", Lat: 52.52, Lon: 13.40, SignalDBM: -50, Time: "2020-01-01T10:00:00Z"}
	data, _ = json.Marshal(observation)
	if err := os.WriteFile(filepath.Join(dir, "observations.jsonl"), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := LoadFixtureDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.APs) != 1 || len(db.Fingerprints) != 0 {
		t.Fatalf("unexpected DB: %+v", db)
	}
}
