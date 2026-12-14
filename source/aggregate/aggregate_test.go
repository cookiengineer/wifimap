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

func TestAggregateSessionClients(t *testing.T) {
	dir := t.TempDir()
	strong := -50
	weak := -70
	batches := []model.ScanBatch{
		{
			V:      model.Version,
			TS:     "2026-12-08T07:50:05Z",
			Origin: model.OriginKismet,
			Fix:    &model.FixSummary{Lat: 49.42, Lon: 11.03},
			APs:    []model.Observation{},
			Clients: []model.ClientObservation{{
				MAC:         "aa:bb:cc:dd:ee:10",
				BSSID:       "aa:bb:cc:dd:ee:01",
				SSID:        "HomeNet",
				ProbedSSIDs: []string{"HomeNet"},
				RSSIDBM:     &weak,
				SeenMS:      1000,
			}},
		},
		{
			V:      model.Version,
			TS:     "2026-12-08T07:50:10Z",
			Origin: model.OriginKismet,
			Fix:    &model.FixSummary{Lat: 49.43, Lon: 11.04},
			APs:    []model.Observation{},
			Clients: []model.ClientObservation{{
				MAC:         "aa:bb:cc:dd:ee:10",
				BSSID:       "aa:bb:cc:dd:ee:02",
				SSID:        "CafeNet",
				ProbedSSIDs: []string{"CafeNet"},
				RSSIDBM:     &strong,
				SeenMS:      500,
			}},
		},
	}
	var lines []byte
	for _, batch := range batches {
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

	result, err := AggregateSession(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.APs) != 0 || len(result.Cells) != 0 || len(result.Clients) != 1 {
		t.Fatalf("unexpected aggregate: %+v", result)
	}
	client := result.Clients[0]
	if client.MAC != "aa:bb:cc:dd:ee:10" || client.Observations != 2 {
		t.Fatalf("unexpected client summary: %+v", client)
	}
	if client.BSSID != "aa:bb:cc:dd:ee:02" || client.SSID != "CafeNet" {
		t.Fatalf("last BSSID/SSID not retained: %+v", client)
	}
	if len(client.ProbedSSIDs) != 2 ||
		client.ProbedSSIDs[0] != "CafeNet" ||
		client.ProbedSSIDs[1] != "HomeNet" {
		t.Fatalf("unexpected probed SSIDs: %+v", client.ProbedSSIDs)
	}
	if client.Best == nil || client.Best.RSSIDBM != strong || client.Best.Lat != 49.43 {
		t.Fatalf("unexpected best client sighting: %+v", client.Best)
	}
	if client.FirstSeen != "2026-12-08T07:50:05Z" || client.LastSeen != "2026-12-08T07:50:10Z" {
		t.Fatalf("unexpected client times: %+v", client)
	}
	if _, _, err := WriteSession(dir); err != nil {
		t.Fatalf("clients-only session should still write: %v", err)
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
		{"2026-12-08T10:10:20Z", 52.5258426, 13.4274372, "26201_23456_12345621", 12345621, 19, -95},
		{"2026-12-08T10:10:46Z", 52.5258112, 13.4270562, "26201_23456_12345621", 12345621, 19, -102},
		{"2026-12-08T10:21:29Z", 52.5316737, 13.4249061, "26201_23456_12345621", 12345621, 19, -79},
		{"2026-12-08T10:23:40Z", 52.5328931, 13.4253093, "26201_23456_12345622", 12345622, 9, -94},
		{"2026-12-08T10:24:36Z", 52.5333851, 13.4252386, "26201_23456_12345622", 12345622, 9, -99},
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
				NetworkName: "Telekom DE",
				MCC:         "262",
				MNC:         "01",
				TAC:         23456,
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
		{OSMType: "node", OSMID: 1001, Lat: 52.5300000, Lon: 13.4250000, Technology: "UMTS"},
		{OSMType: "node", OSMID: 1002, Lat: 52.5300060, Lon: 13.4249824, Technology: "GSM 900"},
		{OSMType: "node", OSMID: 1003, Lat: 52.5299878, Lon: 13.4239358, Technology: "GSM 1800"},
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
	if site.SiteKey != "lte|262|01|23456|48225" || site.Method != "osm-tower-cluster" {
		t.Fatalf("unexpected site: %+v", site)
	}
	if len(result.CellLinks) != 5 {
		t.Fatalf("got %d cell links, want 5: %+v", len(result.CellLinks), result.CellLinks)
	}
	for _, link := range result.CellLinks {
		if link.SiteKey != site.SiteKey || link.TowerLat != 52.5300000 || link.TowerLon != 13.4250000 {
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
