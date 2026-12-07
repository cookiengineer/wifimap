package wigle

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wifimap/aggregate"
	"wifimap/model"
	"wifimap/store"
)

func TestImportCSV(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "wigle.csv")
	content := `WigleWifi-1.6,appRelease=test
MAC,SSID,AuthMode,FirstSeen,Channel,Frequency,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,RCOIs,MfgrId,Type
AA:BB:CC:DD:EE:01,One,[WPA2][ESS],2020-01-02 03:04:05,1,2412,-50,52.5000,13.4000,10,5,,,WIFI
AA:BB:CC:DD:EE:01,One,[WPA2][ESS],2020-01-02 03:04:10,1,2412,-45,52.5001,13.4001,10,5,,,WIFI
AA:BB:CC:DD:EE:02,Two,[OPEN][ESS],2020-01-02 03:04:06,36,5180,-70,52.5002,13.4002,10,8,,,WIFI
12345,Cell,,2020-01-02 03:04:07,,,,52.5,13.4,10,8,,,LTE
`
	if err := os.WriteFile(csvPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	st := store.New(filepath.Join(dir, "data"))
	writer, err := st.NewSession(store.NewSessionOptions{Name: "wigle test", Source: "wigle-csv"})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := ImportCSV(context.Background(), csvPath, writer, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if summary.Rows != 4 || summary.Imported != 3 || summary.SkippedType != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.FirstSeen == "" || summary.Bounds == nil {
		t.Fatalf("missing summary details: %+v", summary)
	}

	scansPath := filepath.Join(writer.Dir(), store.ScansFile)
	file, err := os.Open(scansPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var batches []model.ScanBatch
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var batch model.ScanBatch
		if err := json.Unmarshal(scanner.Bytes(), &batch); err != nil {
			t.Fatal(err)
		}
		batches = append(batches, batch)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 3 {
		t.Fatalf("got %d batches, want 3", len(batches))
	}
	if batches[0].Origin != model.OriginWigle || batches[0].Fix == nil {
		t.Fatalf("unexpected batch: %+v", batches[0])
	}
	if batches[0].APs[0].RSSIDBM == nil || *batches[0].APs[0].RSSIDBM != -50 {
		t.Fatalf("unexpected RSSI: %+v", batches[0].APs[0])
	}

	result, path, err := aggregate.WriteSession(writer.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if path == "" || len(result.APs) != 2 {
		t.Fatalf("unexpected aggregate result: %+v", result)
	}
	if result.APs[0].Estimate == nil {
		t.Fatalf("missing estimate: %+v", result.APs[0])
	}
}

func TestImportDryRun(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "wigle.csv")
	if err := os.WriteFile(csvPath, []byte(csv16), 0o644); err != nil {
		t.Fatal(err)
	}
	summary, err := ImportCSV(context.Background(), csvPath, nil, ImportOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Imported != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
}
