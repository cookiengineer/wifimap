package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/protomaps/go-pmtiles/pmtiles"

	"wifimap/aggregate"
	"wifimap/geo"
	"wifimap/positioning"
)

func TestDefaultRootUsesXDG(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", root)
	want := filepath.Join(root, "wifimap")
	if got := DefaultRoot(); got != want {
		t.Fatalf("DefaultRoot() = %q, want %q", got, want)
	}
}

func TestPointsJSONLRoundTrip(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "berlin-de.jsonl")
	document := &Document{
		Schema:      PointsSchema,
		Area:        "berlin-de",
		Atlas:       "berlin-de.pmtiles",
		BBox:        geo.Bounds{Min: geo.Point{Lat: 52.4, Lon: 13.3}, Max: geo.Point{Lat: 52.6, Lon: 13.5}},
		GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Points: []Point{
			{BSSID: "aa:bb:cc:dd:ee:01", SSID: "one", Lat: 52.5, Lon: 13.4, Source: "wigle-kml"},
			{BSSID: "aa:bb:cc:dd:ee:02", SSID: "two", Lat: 52.51, Lon: 13.41, Source: "own"},
		},
	}
	document.Count = len(document.Points)
	if err := WritePointsFile(path, document); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPointsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Count != 2 || loaded.Area != "berlin-de" || len(loaded.Points) != 2 {
		t.Fatalf("unexpected document: %+v", loaded)
	}
	metaPath := MetaPath(path)
	metaData, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta Meta
	if err := json.Unmarshal(metaData, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Count != 2 || meta.Sources["own"] != 1 || meta.Sources["wigle-kml"] != 1 {
		t.Fatalf("unexpected meta: %+v", meta)
	}
}

func TestPointsJSONRoundTrip(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "berlin-de.json")
	document := &Document{
		Schema: PointsSchema,
		Area:   "berlin-de",
		Points: []Point{{BSSID: "aa:bb:cc:dd:ee:01", Lat: 52.5, Lon: 13.4, Source: "wigle"}},
	}
	document.Count = len(document.Points)
	if err := WritePointsFile(path, document); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadPointsFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Count != 1 || loaded.Points[0].BSSID != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("unexpected document: %+v", loaded)
	}
	if _, err := os.Stat(MetaPath(path)); !os.IsNotExist(err) {
		t.Fatal("JSON document should not get a JSONL sidecar")
	}
}

func TestBuildPointsMergesSessionsAndFiltersOutside(t *testing.T) {
	dataRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataRoot, "apdb"), 0o755); err != nil {
		t.Fatal(err)
	}
	networks := []positioning.NetworkRecord{
		{BSSID: "aa:bb:cc:dd:ee:01", SSID: "berlin", Lat: 52.5, Lon: 13.4, Source: "wigle-kml", QoS: 5},
		{BSSID: "aa:bb:cc:dd:ee:04", SSID: "outside", Lat: 49.3, Lon: 8.5, Source: "wigle-kml"},
	}
	writeJSONLines(t, filepath.Join(dataRoot, "apdb", "wigle.jsonl"), networks)
	if err := os.MkdirAll(filepath.Join(dataRoot, "fingerprints"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONLines(t, filepath.Join(dataRoot, "fingerprints", "wigle.jsonl"), []positioning.Fingerprint{{
		Lat: 52.5, Lon: 13.4, Source: "wigle-kml",
		Observations: []positioning.Observation{
			{BSSID: "aa:bb:cc:dd:ee:01", RSSIDBM: -55},
			{BSSID: "aa:bb:cc:dd:ee:05", RSSIDBM: -65},
			{BSSID: "aa:bb:cc:dd:ee:99", RSSIDBM: 0},
		},
	}})

	sessionDir := filepath.Join(dataRoot, "sessions", "s1")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	result := aggregate.Result{
		V: 1,
		APs: []aggregate.APSummary{
			{BSSID: "aa:bb:cc:dd:ee:01", SSID: "berlin", Estimate: &aggregate.Estimate{Lat: 52.5005, Lon: 13.4005, RadiusM: 9}},
			{BSSID: "aa:bb:cc:dd:ee:03", SSID: "own", Estimate: &aggregate.Estimate{Lat: 52.51, Lon: 13.41, RadiusM: 12}},
		},
	}
	data, _ := json.Marshal(result)
	if err := os.WriteFile(filepath.Join(sessionDir, "wifi.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	bounds := geo.Bounds{Min: geo.Point{Lat: 52.4, Lon: 13.3}, Max: geo.Point{Lat: 52.6, Lon: 13.5}}
	points, err := BuildPoints(dataRoot, bounds)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 3 {
		t.Fatalf("got %d points, want 3: %+v", len(points), points)
	}
	byBSSID := map[string]Point{}
	for _, point := range points {
		byBSSID[point.BSSID] = point
	}
	if byBSSID["aa:bb:cc:dd:ee:01"].Source != "wigle-kml" {
		t.Fatalf("fingerprint should provide the primary candidate: %+v", byBSSID["aa:bb:cc:dd:ee:01"])
	}
	if byBSSID["aa:bb:cc:dd:ee:01"].SignalDBM != -55 {
		t.Fatalf("signal was not retained: %+v", byBSSID["aa:bb:cc:dd:ee:01"])
	}
	if byBSSID["aa:bb:cc:dd:ee:01"].SSID != "berlin" {
		t.Fatalf("SSID was not carried over from the AP record: %+v", byBSSID["aa:bb:cc:dd:ee:01"])
	}
	if byBSSID["aa:bb:cc:dd:ee:03"].Source != "own" {
		t.Fatalf("session fallback was not used: %+v", byBSSID["aa:bb:cc:dd:ee:03"])
	}
	if _, ok := byBSSID["aa:bb:cc:dd:ee:04"]; ok {
		t.Fatal("outside point was not filtered")
	}
}

func TestBuildPointsWeightedMerge(t *testing.T) {
	dataRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataRoot, "fingerprints"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSONLines(t, filepath.Join(dataRoot, "fingerprints", "wigle.jsonl"), []positioning.Fingerprint{
		{Lat: 52.5, Lon: 13.4, AccuracyM: 3, Time: "2020-01-01T10:00:00Z", Source: "wigle-kml", Observations: []positioning.Observation{
			{BSSID: "aa:bb:cc:dd:ee:06", RSSIDBM: -50},
			{BSSID: "aa:bb:cc:dd:ee:96", RSSIDBM: 0},
			{BSSID: "aa:bb:cc:dd:ee:97", RSSIDBM: 0},
		}},
		{Lat: 52.51, Lon: 13.41, AccuracyM: 5, Time: "2020-01-02T10:00:00Z", Source: "wigle-kml", Observations: []positioning.Observation{
			{BSSID: "aa:bb:cc:dd:ee:06", RSSIDBM: -60},
			{BSSID: "aa:bb:cc:dd:ee:96", RSSIDBM: 0},
			{BSSID: "aa:bb:cc:dd:ee:97", RSSIDBM: 0},
		}},
		{Lat: 52.52, Lon: 13.42, AccuracyM: 8, Time: "2020-01-03T10:00:00Z", Source: "wigle-kml", Observations: []positioning.Observation{
			{BSSID: "aa:bb:cc:dd:ee:06", RSSIDBM: -70},
			{BSSID: "aa:bb:cc:dd:ee:96", RSSIDBM: 0},
			{BSSID: "aa:bb:cc:dd:ee:97", RSSIDBM: 0},
		}},
	})
	bounds := geo.Bounds{Min: geo.Point{Lat: 52.4, Lon: 13.3}, Max: geo.Point{Lat: 52.6, Lon: 13.5}}
	points, err := BuildPoints(dataRoot, bounds)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 {
		t.Fatalf("got %d points, want 1: %+v", len(points), points)
	}
	point := points[0]
	if point.SignalDBM != -50 || point.Observations != 3 {
		t.Fatalf("unexpected merged point: %+v", point)
	}
	if point.Lat > 52.51 {
		t.Fatalf("weighted merge should be closer to the strongest candidate: %+v", point)
	}
}

func TestFilterByDistance(t *testing.T) {
	points := []Point{
		{BSSID: "aa:bb:cc:dd:ee:01", Lat: 52.5000, Lon: 13.4000, SignalDBM: -60},
		{BSSID: "aa:bb:cc:dd:ee:02", Lat: 52.5000, Lon: 13.4000, SignalDBM: -50},
		{BSSID: "aa:bb:cc:dd:ee:03", Lat: 52.6000, Lon: 13.5000, SignalDBM: -40},
	}
	origin := geo.Point{Lat: 52.5, Lon: 13.4}
	filtered := FilterByDistance(points, origin, 2000, 100)
	if len(filtered) != 2 {
		t.Fatalf("got %d points, want 2: %+v", len(filtered), filtered)
	}
	if filtered[0].BSSID != "aa:bb:cc:dd:ee:02" {
		t.Fatalf("same-position tie should sort by signal: %+v", filtered)
	}
	limited := FilterByDistance(points, origin, 2000, 1)
	if len(limited) != 1 || limited[0].BSSID != "aa:bb:cc:dd:ee:02" {
		t.Fatalf("unexpected limited result: %+v", limited)
	}
}

func TestMergeSessionPointsUnique(t *testing.T) {
	points := []Point{
		{BSSID: "aa:bb:cc:dd:ee:01", Lat: 52.5, Lon: 13.4, Source: "wigle-kml", SignalDBM: -55},
		{BSSID: "aa:bb:cc:dd:ee:02", Lat: 52.6, Lon: 13.5, Source: "wigle-kml", SignalDBM: -60},
	}
	aps := []aggregate.APSummary{
		{BSSID: "aa:bb:cc:dd:ee:01", SSID: "own", Estimate: &aggregate.Estimate{Lat: 52.5005, Lon: 13.4005, RadiusM: 9}, Best: &aggregate.Best{RSSIDBM: -50}},
	}
	merged := MergeSessionPoints(points, aps)
	if len(merged) != 2 {
		t.Fatalf("unexpected merged points: %+v", merged)
	}
	seen := map[string]bool{}
	for _, point := range merged {
		if seen[point.BSSID] {
			t.Fatalf("duplicate BSSID: %s", point.BSSID)
		}
		seen[point.BSSID] = true
	}
}

func TestFindAtlasCovers(t *testing.T) {
	cacheRoot := t.TempDir()
	cacheStore := New(cacheRoot)
	if err := cacheStore.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	small := writeTestAtlas(t, filepath.Join(cacheStore.AtlasesDir(), "berlin-de.pmtiles"), 52.4, 13.3, 52.6, 13.5)
	_ = writeTestAtlas(t, filepath.Join(cacheStore.AtlasesDir(), "europe.pmtiles"), 35, -10, 60, 30)

	inside := geo.Bounds{Min: geo.Point{Lat: 52.45, Lon: 13.35}, Max: geo.Point{Lat: 52.55, Lon: 13.45}}
	found, err := cacheStore.FindAtlas(inside)
	if err != nil {
		t.Fatal(err)
	}
	if found == nil || found.Path != small {
		t.Fatalf("expected small atlas, got %+v", found)
	}
	outside := geo.Bounds{Min: geo.Point{Lat: 70, Lon: 13.3}, Max: geo.Point{Lat: 71, Lon: 13.5}}
	found, err = cacheStore.FindAtlas(outside)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("expected no atlas, got %+v", found)
	}
}

func TestMigrateAtlases(t *testing.T) {
	dataRoot := t.TempDir()
	sourceDir := filepath.Join(dataRoot, "atlases")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	source := writeTestAtlas(t, filepath.Join(sourceDir, "berlin-de.pmtiles"), 52.4, 13.3, 52.6, 13.5)
	cacheStore := New(t.TempDir())
	moved, err := cacheStore.MigrateAtlases(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, want 1", moved)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("source atlas still exists")
	}
	if _, err := os.Stat(filepath.Join(cacheStore.AtlasesDir(), "berlin-de.pmtiles")); err != nil {
		t.Fatal(err)
	}
}

func TestStateRoundTrip(t *testing.T) {
	cacheStore := New(t.TempDir())
	state := &State{
		Schema:     StateSchema,
		LastAtlas:  "/tmp/berlin-de.pmtiles",
		LastPoints: "/tmp/berlin-de.jsonl",
		LastArea:   "berlin-de",
		View:       &View{Lat: 52.5, Lon: 13.4, Zoom: 12},
	}
	if err := cacheStore.SaveState(state); err != nil {
		t.Fatal(err)
	}
	loaded := cacheStore.LoadState()
	if loaded.LastArea != "berlin-de" || loaded.View == nil || loaded.View.Zoom != 12 {
		t.Fatalf("unexpected state: %+v", loaded)
	}
}

func TestSignalRadiusMeters(t *testing.T) {
	if SignalRadiusMeters(0) != 0 {
		t.Fatal("unknown signal should not produce a radius")
	}
	strong := SignalRadiusMeters(-40)
	weak := SignalRadiusMeters(-80)
	if strong <= weak {
		t.Fatalf("strong signal should have a larger radius: %.1f <= %.1f", strong, weak)
	}
	if strong > 120 || weak < 5 {
		t.Fatalf("unexpected radius range: strong=%.1f weak=%.1f", strong, weak)
	}
}

func TestResolvePoints(t *testing.T) {
	cacheStore := New(t.TempDir())
	if got := cacheStore.ResolvePoints("berlin-de"); got != filepath.Join(cacheStore.PointsDir(), "berlin-de.jsonl") {
		t.Fatalf("unexpected path: %q", got)
	}
	if got := cacheStore.ResolvePoints("berlin-de.json"); got != filepath.Join(cacheStore.PointsDir(), "berlin-de.json") {
		t.Fatalf("unexpected path: %q", got)
	}
	if got := cacheStore.ResolvePoints("/tmp/export.jsonl"); got != "/tmp/export.jsonl" {
		t.Fatalf("unexpected path: %q", got)
	}
}

func writeJSONLines(t *testing.T, path string, values any) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	switch typed := values.(type) {
	case []positioning.NetworkRecord:
		for _, value := range typed {
			data, _ := json.Marshal(value)
			if _, err := file.Write(append(data, '\n')); err != nil {
				t.Fatal(err)
			}
		}
	case []positioning.Fingerprint:
		for _, value := range typed {
			data, _ := json.Marshal(value)
			if _, err := file.Write(append(data, '\n')); err != nil {
				t.Fatal(err)
			}
		}
	default:
		t.Fatalf("unsupported type %T", values)
	}
}

func writeTestAtlas(t *testing.T, path string, minLat, minLon, maxLat, maxLon float64) string {
	t.Helper()
	header := pmtiles.HeaderV3{
		SpecVersion:         3,
		Clustered:           true,
		InternalCompression: pmtiles.Gzip,
		TileCompression:     pmtiles.Gzip,
		TileType:            pmtiles.Mvt,
		MinZoom:             6,
		MaxZoom:             14,
		MinLonE7:            int32(minLon * 1e7),
		MinLatE7:            int32(minLat * 1e7),
		MaxLonE7:            int32(maxLon * 1e7),
		MaxLatE7:            int32(maxLat * 1e7),
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pmtiles.SerializeHeader(header), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
