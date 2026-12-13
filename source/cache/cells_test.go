package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wifimap/aggregate"
	"wifimap/geo"
	"wifimap/model"
)

func TestBuildPointsIncludesCells(t *testing.T) {
	dataRoot := t.TempDir()
	sessionDir := filepath.Join(dataRoot, "sessions", "session-1")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	result := aggregate.Result{
		V:           model.Version,
		GeneratedAt: "2026-12-08T07:55:03Z",
		Cells: []aggregate.CellSummary{
			{
				CellKey:      "26201_12345_67890",
				Type:         "LTE",
				NetworkName:  "Carrier",
				MCC:          "262",
				MNC:          "01",
				TAC:          12345,
				CID:          67890,
				ARFCN:        6300,
				SiteKey:      "lte|262|01|12345|265",
				Observations: 1,
				Estimate:     &aggregate.Estimate{Lat: 49.42, Lon: 11.03, RadiusM: 20, Method: "osm-tower-cluster"},
				Best:         &aggregate.Best{RSSIDBM: -95, Lat: 49.42, Lon: 11.03},
			},
		},
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "wifi.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	bounds := geo.Bounds{Min: geo.Point{Lat: 49, Lon: 10}, Max: geo.Point{Lat: 50, Lon: 12}}
	points, err := BuildPoints(dataRoot, bounds)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 {
		t.Fatalf("got %d points, want 1: %+v", len(points), points)
	}
	point := points[0]
	if point.Kind != "cell" || point.CellType != "LTE" || point.BSSID != "26201_12345_67890" {
		t.Fatalf("unexpected cell point: %+v", point)
	}
	if point.SignalDBM != -95 {
		t.Fatalf("unexpected signal: %+v", point)
	}
	if point.SiteKey != "lte|262|01|12345|265" || point.PositionMethod != "osm-tower-cluster" {
		t.Fatalf("unexpected cell site fields: %+v", point)
	}
	if point.RangeM != 20 {
		t.Fatalf("unexpected cell range: %+v", point)
	}
}

func TestMergeCandidatesPrefersTowerPosition(t *testing.T) {
	point, ok := mergeCandidates("cell:lte|262|01|23456|48225", []pointCandidate{
		{Lat: 52.5316064, Lon: 13.4249336, AccuracyM: 93, SignalDBM: -79, Source: "own", Kind: "cell", PositionMethod: "own-weighted-centroid"},
		{Lat: 52.5300030, Lon: 13.4249912, AccuracyM: 15, RangeM: 15, SignalDBM: -79, Source: "own", Kind: "cell", PositionMethod: "osm-tower-cluster", SiteKey: "lte|262|01|23456|48225"},
	})
	if !ok {
		t.Fatal("mergeCandidates returned false")
	}
	if point.Lat != 52.5300030 || point.Lon != 13.4249912 {
		t.Fatalf("tower position was not authoritative: %+v", point)
	}
	if point.PositionMethod != "osm-tower-cluster" || point.SiteKey == "" || point.RangeM != 15 {
		t.Fatalf("unexpected tower fields: %+v", point)
	}
}
