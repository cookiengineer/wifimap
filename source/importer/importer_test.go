package importer

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wifimap/aggregate"
	"wifimap/store"
)

func TestImportJSONLZipSkipsMatchingCSV(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "scan.zip")
	writeZip(t, archivePath, [][2]string{
		{"2026-12-08 11-10-10.jsonl", sampleJSONL()},
		{"2026-12-08 11-10-10.csv", sampleCSV()},
	})

	results, err := Import(context.Background(), archivePath, Options{DataRoot: filepath.Join(dir, "data")})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(results), results)
	}
	var imported, skipped Result
	for _, result := range results {
		if result.Entry == "2026-12-08 11-10-10.jsonl" {
			imported = result
		}
		if result.Entry == "2026-12-08 11-10-10.csv" {
			skipped = result
		}
	}
	if imported.Error != "" {
		t.Fatalf("jsonl import failed: %s", imported.Error)
	}
	if imported.WiFiObservations != 3 || imported.CellObservations != 1 || imported.GPSRecords != 1 {
		t.Fatalf("unexpected import counts: %+v", imported)
	}
	if imported.WiFiAccessPoints != 3 || imported.CellTowers != 1 {
		t.Fatalf("unexpected aggregate counts: %+v", imported)
	}
	if imported.Fingerprints != 1 {
		t.Fatalf("fingerprints = %d, want 1", imported.Fingerprints)
	}
	if skipped.SkippedReason == "" {
		t.Fatalf("matching CSV was not skipped: %+v", skipped)
	}

	dataRoot := filepath.Join(dir, "data")
	sessions, err := store.New(dataRoot).ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions, want 1", len(sessions))
	}
	aggregated := readAggregate(t, filepath.Join(sessions[0].Dir, store.WifiFile))
	if len(aggregated.APs) != 3 || len(aggregated.Cells) != 1 {
		t.Fatalf("unexpected wifi.json: aps=%d cells=%d", len(aggregated.APs), len(aggregated.Cells))
	}
	fingerprints := countLines(t, filepath.Join(dataRoot, "fingerprints", "own.jsonl"))
	if fingerprints != 1 {
		t.Fatalf("own fingerprints = %d, want 1", fingerprints)
	}
}

func TestImportCSVZipIncludesCells(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "scan.zip")
	writeZip(t, archivePath, [][2]string{
		{"2026-12-08 11-10-10.csv", sampleCSV()},
	})

	results, err := Import(context.Background(), archivePath, Options{DataRoot: filepath.Join(dir, "data")})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	result := results[0]
	if result.Error != "" {
		t.Fatalf("csv import failed: %s", result.Error)
	}
	if result.WiFiObservations != 3 || result.CellObservations != 1 {
		t.Fatalf("unexpected import counts: %+v", result)
	}
	if result.WiFiAccessPoints != 3 || result.CellTowers != 1 {
		t.Fatalf("unexpected aggregate counts: %+v", result)
	}

	aggregated := readAggregate(t, filepath.Join(result.SessionDir, store.WifiFile))
	if len(aggregated.APs) != 3 || len(aggregated.Cells) != 1 {
		t.Fatalf("unexpected wifi.json: aps=%d cells=%d", len(aggregated.APs), len(aggregated.Cells))
	}
	scans := readFile(t, filepath.Join(result.SessionDir, store.ScansFile))
	if !strings.Contains(scans, `"cells":[{"type":"LTE"`) {
		t.Fatalf("CSV cells missing from scans.jsonl: %s", scans)
	}
}

func TestImportDirectJSONL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte(sampleJSONL()), 0o600); err != nil {
		t.Fatal(err)
	}
	results, err := Import(context.Background(), path, Options{DataRoot: filepath.Join(dir, "data")})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Error != "" || results[0].SessionID == "" {
		t.Fatalf("unexpected result: %+v", results)
	}
}

func TestImportUnsupportedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "unknown.txt")
	if err := os.WriteFile(path, []byte("not a scan export"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(context.Background(), path, Options{DataRoot: filepath.Join(dir, "data")}); err == nil {
		t.Fatal("expected unsupported format error")
	}
}

func sampleJSONL() string {
	return strings.Join([]string{
		`{"v":1,"kind":"session","schema":"wifimap/android-session/v1","session":"test-session","started_at":"2026-12-08T10:10:10Z","app":"test","device":{"model":"Test"}}`,
		`{"v":1,"kind":"gps","ts":"2026-12-08T10:10:11Z","lat":52.5257594,"lon":13.4275286,"eph_m":5.0,"mode":3,"sats":8,"source":"android-gps"}`,
		`{"v":1,"kind":"scan","ts":"2026-12-08T10:10:20Z","origin":"android","fix":{"lat":52.5257594,"lon":13.4275286,"eph_m":5.0,"mode":3,"source":"android-gps"},"aps":[{"bssid":"aa:bb:cc:dd:ee:01","ssid":"one","rssi_dbm":-45,"type":"WIFI"},{"bssid":"aa:bb:cc:dd:ee:02","ssid":"two","rssi_dbm":-55,"type":"WIFI"},{"bssid":"aa:bb:cc:dd:ee:03","ssid":"three","rssi_dbm":-65,"type":"WIFI"}],"cells":[{"type":"LTE","cell_key":"26201_23456_12345621","mcc":"262","mnc":"01","tac":23456,"cid":12345621,"signal_dbm":-95}]}`,
		`{"v":1,"kind":"session_end","ts":"2026-12-08T10:15:10Z","status":"complete","gps_records":1,"scan_records":1,"ap_records":3,"cell_records":1}`,
	}, "\n") + "\n"
}

func sampleCSV() string {
	return `WigleWifi-1.6,appRelease=test
MAC,SSID,AuthMode,FirstSeen,Channel,Frequency,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,RCOIs,MfgrId,Type
aa:bb:cc:dd:ee:01,one,[WPA2-PSK-CCMP-128][ESS],2026-12-08 10:10:20,36,5180,-45,52.5257594,13.4275286,,5.0,,,WIFI
aa:bb:cc:dd:ee:02,two,[WPA2-PSK-CCMP-128][ESS],2026-12-08 10:10:21,36,5180,-55,52.5257594,13.4275286,,5.0,,,WIFI
aa:bb:cc:dd:ee:03,three,[WPA2-PSK-CCMP-128][ESS],2026-12-08 10:10:22,36,5180,-65,52.5257594,13.4275286,,5.0,,,WIFI
26201_23456_12345621,Telekom DE,LTE;26201,2026-12-08 10:10:23,,2850,-95,52.5257594,13.4275286,,5.0,,,LTE
`
}

func writeZip(t *testing.T, path string, entries [][2]string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for _, entry := range entries {
		part, err := writer.Create(entry[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(entry[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func readAggregate(t *testing.T, path string) *aggregate.Result {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var result aggregate.Result
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return &result
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func countLines(t *testing.T, path string) int {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	count := 0
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) != "" {
			count++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return count
}
