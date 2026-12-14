package androidimport

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wifimap/model"
	"wifimap/store"
)

func TestImportJSONL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-12-08 07-50-03.jsonl")
	content := strings.Join([]string{
		`{"v":1,"kind":"session","schema":"wifimap/android-session/v1","session":"2026-12-08 07-50-03","started_at":"2026-12-08T07:50:03Z","app":"wifimap-android/0.1.0","device":{"model":"Test"}}`,
		`{"v":1,"kind":"gps","ts":"2026-12-08T07:50:04Z","lat":49.42,"lon":11.03,"eph_m":8.0,"mode":3,"sats":8,"source":"android-gps"}`,
		`{"v":1,"kind":"scan","ts":"2026-12-08T07:50:05Z","origin":"android","fix":{"lat":49.42,"lon":11.03,"eph_m":8.0,"mode":3},"aps":[{"bssid":"aa:bb:cc:dd:ee:ff","ssid":"test","rssi_dbm":-45,"type":"WIFI"}],"cells":[{"type":"LTE","cell_key":"26201_1_2","mcc":"262","mnc":"01","tac":1,"cid":2,"signal_dbm":-95}],"clients":[{"mac":"a4:bb:cc:dd:ee:10","bssid":"aa:bb:cc:dd:ee:ff","ssid":"test","probed_ssids":["test"],"rssi_dbm":-60,"type":"WIFI_CLIENT"}]}`,
		`{"v":1,"kind":"session_end","ts":"2026-12-08T07:55:03Z","status":"complete","gps_records":1,"scan_records":1,"ap_records":1,"cell_records":1,"client_records":1}`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dataRoot := filepath.Join(dir, "data")
	st := store.New(dataRoot)
	writer, err := st.NewSession(store.NewSessionOptions{Name: "android import", Source: model.OriginAndroid})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := ImportJSONL(context.Background(), path, writer)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if summary.Schema != "wifimap/android-session/v1" {
		t.Fatalf("schema = %q", summary.Schema)
	}
	if summary.GPSRecords != 1 || summary.ScanRecords != 1 || summary.APRecords != 1 || summary.CellRecords != 1 || summary.ClientRecords != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	scans, err := os.ReadFile(filepath.Join(writer.Dir(), store.ScansFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(scans), `"clients":[{"mac":"a4:bb:cc:dd:ee:10"`) {
		t.Fatalf("cell records not written: %s", scans)
	}
	fixes, err := os.ReadFile(filepath.Join(writer.Dir(), store.GPSFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fixes), `"lat":49.42`) {
		t.Fatalf("GPS records not written: %s", fixes)
	}
}
