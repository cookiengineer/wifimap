package aggregate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wifimap/model"
	"wifimap/osmtowers"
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

func TestAggregateSessionWithTowers(t *testing.T) {
	dir := t.TempDir()
	type sample struct {
		ts     string
		lat    float64
		lon    float64
		cell   string
		cid    int64
		pci    int
		signal int
	}
	samples := []sample{
		{"2026-12-08T10:10:20Z", 52.37988317, 4.6419086, "20404_21916_26436630", 26436630, 19, -95},
		{"2026-12-08T10:10:46Z", 52.37985181, 4.64152759, "20404_21916_26436630", 26436630, 19, -102},
		{"2026-12-08T10:21:29Z", 52.38571429, 4.63937748, "20404_21916_26436630", 26436630, 19, -79},
		{"2026-12-08T10:23:40Z", 52.38693372, 4.63978066, "20404_21916_26436629", 26436629, 9, -94},
		{"2026-12-08T10:24:36Z", 52.38742569, 4.63970996, "20404_21916_26436629", 26436629, 9, -99},
	}
	var lines []byte
	for _, item := range samples {
		itemSignal := item.signal
		batch := model.ScanBatch{
			V:      model.Version,
			TS:     item.ts,
			Origin: model.OriginAndroid,
			Fix:    &model.FixSummary{Lat: item.lat, Lon: item.lon},
			APs:    []model.Observation{},
			Cells: []model.CellObservation{{
				Type:        "LTE",
				CellKey:     item.cell,
				NetworkName: "vodafone NL",
				MCC:         "204",
				MNC:         "04",
				TAC:         21916,
				CID:         item.cid,
				PCI:         item.pci,
				ARFCN:       2850,
				SignalDBM:   &itemSignal,
			}},
		}
		data, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, data...)
		lines = append(lines, '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, store.ScansFile), lines, 0o600); err != nil {
		t.Fatal(err)
	}
	towers := []osmtowers.Tower{
		{OSMType: "node", OSMID: 599557489, Lat: 52.3840406, Lon: 4.6394714, Technology: "UMTS"},
		{OSMType: "node", OSMID: 599557490, Lat: 52.3840466, Lon: 4.6394538, Technology: "GSM 900"},
		{OSMType: "node", OSMID: 599557491, Lat: 52.3840284, Lon: 4.6384072, Technology: "GSM 1800"},
	}
	result, err := AggregateSessionWithTowers(dir, towers)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Cells) != 2 {
		t.Fatalf("got %d cells, want 2", len(result.Cells))
	}
	if len(result.CellSites) != 1 {
		t.Fatalf("got %d cell sites, want 1", len(result.CellSites))
	}
	site := result.CellSites[0]
	if site.SiteKey != "lte|204|04|21916|103268" || site.Method != "osm-tower-cluster" {
		t.Fatalf("unexpected site: %+v", site)
	}
	if len(result.CellLinks) != 5 {
		t.Fatalf("got %d cell links, want 5: %+v", len(result.CellLinks), result.CellLinks)
	}
	for _, link := range result.CellLinks {
		if link.SiteKey != site.SiteKey || link.TowerLat != 52.3840406 || link.TowerLon != 4.6394714 {
			t.Fatalf("unexpected cell link: %+v", link)
		}
	}
	for _, cell := range result.Cells {
		if cell.SiteKey != site.SiteKey {
			t.Fatalf("unexpected cell site key: %+v", cell)
		}
		if cell.Estimate == nil || cell.Estimate.Method != "osm-tower-cluster" {
			t.Fatalf("unexpected cell estimate: %+v", cell)
		}
		if cell.Estimate.Lat != site.Lat || cell.Estimate.Lon != site.Lon {
			t.Fatalf("cell estimate not snapped to site: %+v", cell.Estimate)
		}
	}
}
