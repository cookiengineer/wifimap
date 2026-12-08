package aggregate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wifimap/model"
	"wifimap/store"
)

func TestAggregateSessionCells(t *testing.T) {
	dir := t.TempDir()
	signal := -95
	batch := model.ScanBatch{
		V:      model.Version,
		TS:     "2026-12-08T07:50:05Z",
		Origin: model.OriginAndroid,
		Fix:    &model.FixSummary{Lat: 49.42, Lon: 11.03},
		APs:    []model.Observation{},
		Cells: []model.CellObservation{
			{
				Type:      "LTE",
				CellKey:   "26201_12345_67890",
				MCC:       "262",
				MNC:       "01",
				TAC:       12345,
				CID:       67890,
				SignalDBM: &signal,
			},
		},
	}
	line, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, store.ScansFile), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := AggregateSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.APs) != 0 || len(result.Cells) != 1 {
		t.Fatalf("unexpected aggregate: %+v", result)
	}
	cell := result.Cells[0]
	if cell.CellKey != "26201_12345_67890" || cell.Type != "LTE" {
		t.Fatalf("unexpected cell: %+v", cell)
	}
	if cell.Estimate == nil || cell.Best == nil {
		t.Fatalf("missing cell estimate: %+v", cell)
	}
	if _, _, err := WriteSession(dir); err != nil {
		t.Fatalf("cells-only session should still write: %v", err)
	}
}
