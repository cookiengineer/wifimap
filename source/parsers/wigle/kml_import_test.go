package wigle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wifimap/geo"
	"wifimap/model"
	"wifimap/positioning"
)

func TestImportKMLAreas(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "raw")
	output := filepath.Join(root, "kml")
	if err := os.MkdirAll(input, 0o755); err != nil {
		t.Fatal(err)
	}

	writeKMLFile(t, filepath.Join(input, "berlin-a.kml"), []kmlTestPlacemark{
		{SSID: "Berlin-Cafe", BSSID: "aa:bb:cc:dd:ee:01", Time: "2018-04-04T00:22:21.000-07:00", Signal: -50, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Berlin-Cafe", BSSID: "aa:bb:cc:dd:ee:02", Time: "2018-04-04T00:22:21.000-07:00", Signal: -60, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Berlin-Cafe", BSSID: "aa:bb:cc:dd:ee:03", Time: "2018-04-04T00:22:21.000-07:00", Signal: -70, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Berlin-Cafe", BSSID: "aa:bb:cc:dd:ee:04", Time: "2018-04-04T00:22:21.000-07:00", Signal: -80, Lat: 52.5342, Lon: 13.4219},
	})
	writeKMLFile(t, filepath.Join(input, "berlin-b.kml"), []kmlTestPlacemark{
		{SSID: "Berlin-Second", BSSID: "bb:bb:cc:dd:ee:01", Time: "2018-04-04T00:25:21.000-07:00", Signal: -51, Lat: 52.5300, Lon: 13.4200},
		{SSID: "Berlin-Second", BSSID: "bb:bb:cc:dd:ee:02", Time: "2018-04-04T00:25:21.000-07:00", Signal: -61, Lat: 52.5300, Lon: 13.4200},
		{SSID: "Berlin-Second", BSSID: "bb:bb:cc:dd:ee:03", Time: "2018-04-04T00:25:21.000-07:00", Signal: -71, Lat: 52.5300, Lon: 13.4200},
	})
	writeKMLFile(t, filepath.Join(input, "hockenheim-a.kml"), []kmlTestPlacemark{
		{SSID: "Hockenheim-Net", BSSID: "cc:bb:cc:dd:ee:01", Time: "2018-04-22T10:00:00.000-07:00", Signal: -55, Lat: 49.3146, Lon: 8.5535},
		{SSID: "Hockenheim-Net", BSSID: "cc:bb:cc:dd:ee:02", Time: "2018-04-22T10:00:00.000-07:00", Signal: -65, Lat: 49.3146, Lon: 8.5535},
		{SSID: "Hockenheim-Net", BSSID: "cc:bb:cc:dd:ee:03", Time: "2018-04-22T10:00:00.000-07:00", Signal: -75, Lat: 49.3146, Lon: 8.5535},
	})
	writeKMLFile(t, filepath.Join(input, "single-outlier.kml"), []kmlTestPlacemark{
		{SSID: "Outlier", BSSID: "dd:bb:cc:dd:ee:01", Time: "2018-05-01T10:00:00.000-07:00", Signal: -55, Lat: 48.1000, Lon: 11.5000},
		{SSID: "Outlier", BSSID: "dd:bb:cc:dd:ee:02", Time: "2018-05-01T10:00:00.000-07:00", Signal: -65, Lat: 48.1000, Lon: 11.5000},
		{SSID: "Outlier", BSSID: "dd:bb:cc:dd:ee:03", Time: "2018-05-01T10:00:00.000-07:00", Signal: -75, Lat: 48.1000, Lon: 11.5000},
	})

	areaMap := &KMLAreaMap{Areas: map[string]KMLAreaSpec{
		"berlin": {
			Cities:   []string{"Berlin", "Potsdam"},
			District: "Prenzlauer Berg",
			Files:    []string{"berlin-*.kml"},
		},
		"hockenheim": {
			Cities:   []string{"Hockenheim"},
			District: "Hockenheim",
			Files:    []string{"hockenheim-*.kml"},
		},
	}}
	result, err := ImportKML(KMLImportOptions{
		InputDir:    input,
		AreaMap:     areaMap,
		Sanitize:    true,
		MinMatchAPs: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Areas) != 2 {
		t.Fatalf("got %d areas, want 2: %+v", len(result.Areas), result.Areas)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].Area == "" {
		t.Fatalf("expected one skipped outlier: %+v", result.Skipped)
	}

	var berlin, hockenheim *KMLArea
	for index := range result.Areas {
		switch result.Areas[index].Area {
		case "berlin":
			berlin = &result.Areas[index]
		case "hockenheim":
			hockenheim = &result.Areas[index]
		}
	}
	if berlin == nil || hockenheim == nil {
		t.Fatalf("missing areas: %+v", result.Areas)
	}
	if len(berlin.SourceFiles) != 2 || len(berlin.Observations) != 7 || len(berlin.Networks) != 7 || len(berlin.Fingerprints) != 2 {
		t.Fatalf("unexpected Berlin fixture: files=%d obs=%d aps=%d fps=%d",
			len(berlin.SourceFiles), len(berlin.Observations), len(berlin.Networks), len(berlin.Fingerprints))
	}
	if len(hockenheim.Observations) != 3 || len(hockenheim.Fingerprints) != 1 {
		t.Fatalf("unexpected Hockenheim fixture: %+v", hockenheim)
	}
	if !berlin.Sanitized || !hockenheim.Sanitized {
		t.Fatal("expected sanitized fixtures")
	}
	if strings.Join(berlin.Cities, ",") != "Berlin,Potsdam" || berlin.District != "Prenzlauer Berg" {
		t.Fatalf("unexpected Berlin metadata: %+v", berlin)
	}
	if !berlin.BBox.Contains(geo.Point{Lat: 52.5342, Lon: 13.4219}) {
		t.Fatalf("Berlin bbox does not contain observations: %+v", berlin.BBox)
	}
	if berlin.Networks[0].BSSID == "aa:bb:cc:dd:ee:01" || berlin.Networks[0].SSID == "Berlin-Cafe" {
		t.Fatalf("fixture leaked raw identifiers: %+v", berlin.Networks[0])
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"aa:bb:cc:dd:ee:01", "bb:bb:cc:dd:ee:01", "Berlin-Cafe", "Hockenheim-Net"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("sanitized output contains %q", secret)
		}
	}

	index, err := WriteKMLAreas(output, result)
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Areas) != 2 {
		t.Fatalf("unexpected index: %+v", index)
	}
	for _, entry := range index.Areas {
		if _, err := os.Stat(filepath.Join(output, entry.Path)); err != nil {
			t.Fatalf("missing area file %s: %v", entry.Path, err)
		}
	}
	loaded, err := LoadKMLArea(filepath.Join(output, "berlin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Schema != KMLAreaSchema || len(loaded.Fingerprints) != 2 {
		t.Fatalf("unexpected loaded area: %+v", loaded)
	}
}

func TestImportKMLSplitsMixedUpload(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "raw")
	if err := os.MkdirAll(input, 0o755); err != nil {
		t.Fatal(err)
	}
	// A single WiGLE upload can contain a trip through several areas.
	writeKMLFile(t, filepath.Join(input, "mixed.kml"), []kmlTestPlacemark{
		{SSID: "Berlin", BSSID: "aa:bb:cc:dd:ee:01", Time: "2018-05-15T22:09:32.000-07:00", Signal: -50, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Berlin", BSSID: "aa:bb:cc:dd:ee:02", Time: "2018-05-15T22:09:32.000-07:00", Signal: -60, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Hockenheim", BSSID: "bb:bb:cc:dd:ee:01", Time: "2018-04-27T06:00:00.000-07:00", Signal: -55, Lat: 49.3146, Lon: 8.5535},
		{SSID: "Hockenheim", BSSID: "bb:bb:cc:dd:ee:02", Time: "2018-04-27T06:00:00.000-07:00", Signal: -65, Lat: 49.3146, Lon: 8.5535},
	})
	areaMap := &KMLAreaMap{Areas: map[string]KMLAreaSpec{
		"berlin":     {Cities: []string{"Berlin"}, Files: []string{"mixed.kml"}},
		"hockenheim": {Cities: []string{"Hockenheim"}, Files: []string{"other.kml"}},
	}}
	result, err := ImportKML(KMLImportOptions{InputDir: input, AreaMap: areaMap, MinMatchAPs: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Areas) != 2 {
		t.Fatalf("got %d areas, want 2: %+v", len(result.Areas), result.Areas)
	}
	for _, area := range result.Areas {
		if len(area.Observations) != 2 {
			t.Fatalf("%s has %d observations, want 2", area.Area, len(area.Observations))
		}
		if len(area.SourceFiles) != 1 || area.SourceFiles[0].File != "mixed.kml" {
			t.Fatalf("%s source files: %+v", area.Area, area.SourceFiles)
		}
		switch area.Area {
		case "berlin":
			if area.BBox.Min.Lat < 52 {
				t.Fatalf("Berlin fixture contains Hockenheim coordinates: %+v", area.BBox)
			}
		case "hockenheim":
			if area.BBox.Max.Lat > 50 {
				t.Fatalf("Hockenheim fixture contains Berlin coordinates: %+v", area.BBox)
			}
		}
	}
}

func TestSeedKMLAreasIdempotent(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "raw")
	if err := os.MkdirAll(input, 0o755); err != nil {
		t.Fatal(err)
	}
	writeKMLFile(t, filepath.Join(input, "area.kml"), []kmlTestPlacemark{
		{SSID: "Net", BSSID: "aa:bb:cc:dd:ee:01", Time: "2018-04-04T00:22:21.000-07:00", Signal: -50, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Net", BSSID: "aa:bb:cc:dd:ee:02", Time: "2018-04-04T00:22:21.000-07:00", Signal: -60, Lat: 52.5342, Lon: 13.4219},
		{SSID: "Net", BSSID: "aa:bb:cc:dd:ee:03", Time: "2018-04-04T00:22:21.000-07:00", Signal: -70, Lat: 52.5342, Lon: 13.4219},
	})
	result, err := ImportKML(KMLImportOptions{
		InputDir:        input,
		IncludeOutliers: true,
		MinMatchAPs:     3,
	})
	if err != nil {
		t.Fatal(err)
	}
	dataRoot := filepath.Join(root, "data")
	db, first, err := SeedKMLAreas(dataRoot, result.Areas)
	if err != nil {
		t.Fatal(err)
	}
	if first.AccessPoints != 3 || first.Fingerprints != 1 || len(db.APs) != 3 {
		t.Fatalf("unexpected first seed: %+v (%d APs)", first, len(db.APs))
	}
	db, second, err := SeedKMLAreas(dataRoot, result.Areas)
	if err != nil {
		t.Fatal(err)
	}
	if second.AccessPoints != 0 || second.Fingerprints != 0 || len(db.Fingerprints) != 1 {
		t.Fatalf("second seed was not idempotent: %+v (%d fingerprints)", second, len(db.Fingerprints))
	}
}

func TestKMLFixtureLocate(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "wigle", "kml", "berlin.json")
	if _, err := os.Stat(path); err != nil {
		t.Skip("KML fixture not generated")
	}
	area, err := LoadKMLArea(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(area.Fingerprints) == 0 {
		t.Fatal("fixture has no fingerprints")
	}
	db := area.PositioningDB()
	fingerprint := area.Fingerprints[0]
	if len(fingerprint.Observations) < 3 {
		t.Fatalf("fingerprint too small: %+v", fingerprint)
	}
	var scan []model.Observation
	for _, observation := range fingerprint.Observations {
		rssi := int(observation.RSSIDBM)
		scan = append(scan, model.Observation{BSSID: observation.BSSID, RSSIDBM: &rssi})
	}
	result, err := db.Locate(scan, positioning.Options{})
	if err != nil {
		t.Fatal(err)
	}
	distance := geo.DistanceMeters(geo.Point{Lat: fingerprint.Lat, Lon: fingerprint.Lon}, geo.Point{Lat: result.Lat, Lon: result.Lon})
	if distance > 1000 {
		t.Fatalf("fixture estimate too far: %.0f m (%+v)", distance, result)
	}
}

type kmlTestPlacemark struct {
	SSID   string
	BSSID  string
	Time   string
	Signal float64
	Lat    float64
	Lon    float64
}

func writeKMLFile(t *testing.T, path string, placemarks []kmlTestPlacemark) {
	t.Helper()
	var builder strings.Builder
	builder.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<kml xmlns="http://www.opengis.net/kml/2.2"><Document><Folder><name>Wifi Networks</name>`)
	for _, placemark := range placemarks {
		fmt.Fprintf(&builder, `
<Placemark>
  <name>%s</name>
  <description>Network ID: %s
Encryption: WPA2
Time: %s
Signal: %.1f
Accuracy: 3.0
Type: WIFI
Frequency: 0</description>
  <styleUrl>#highConfidence</styleUrl>
  <Point><coordinates>%.8f,%.8f</coordinates></Point>
</Placemark>`, placemark.SSID, placemark.BSSID, placemark.Time, placemark.Signal, placemark.Lon, placemark.Lat)
	}
	builder.WriteString(`</Folder></Document></kml>`)
	if err := os.WriteFile(path, []byte(builder.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
