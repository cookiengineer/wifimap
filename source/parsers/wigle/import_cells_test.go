package wigle

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wifimap/model"
	"wifimap/store"
)

func TestImportCSVCells(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "cells.csv")
	content := `WigleWifi-1.6,appRelease=test
MAC,SSID,AuthMode,FirstSeen,Channel,Frequency,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,RCOIs,MfgrId,Type
26201_12345_67890,Carrier,LTE;26201,2020-01-02 03:04:07,,6300,-95,52.5,13.4,10,8,,,LTE
`
	if err := os.WriteFile(csvPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	st := store.New(filepath.Join(dir, "data"))
	writer, err := st.NewSession(store.NewSessionOptions{Name: "cell test", Source: "wigle-csv"})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := ImportCSV(context.Background(), csvPath, writer, ImportOptions{
		Types: []string{"WIFI", "LTE"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if summary.Imported != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	file, err := os.Open(filepath.Join(writer.Dir(), store.ScansFile))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		t.Fatal("no scan record")
	}
	var batch model.ScanBatch
	if err := json.Unmarshal(scanner.Bytes(), &batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Cells) != 1 {
		t.Fatalf("got %d cells, want 1", len(batch.Cells))
	}
	cell := batch.Cells[0]
	if cell.Type != "LTE" || cell.CellKey != "26201_12345_67890" {
		t.Fatalf("unexpected cell: %+v", cell)
	}
	if cell.ARFCN != 6300 || cell.SignalDBM == nil || *cell.SignalDBM != -95 {
		t.Fatalf("unexpected cell signal: %+v", cell)
	}
	if cell.MCC != "262" || cell.MNC != "01" || cell.TAC != 12345 || cell.CID != 67890 {
		t.Fatalf("unexpected cell identity: %+v", cell)
	}
}
