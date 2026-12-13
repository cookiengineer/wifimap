package cellmatch

import (
	"math"
	"testing"

	"wifimap/geo"
	"wifimap/osmtowers"
)

func TestMatchBerlinSite(t *testing.T) {
	observations := []Observation{
		{CellKey: "26201_23456_12345621", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621, PCI: 19, ARFCN: 2850, SignalDBM: -95, Lat: 52.5258426, Lon: 13.4274372},
		{CellKey: "26201_23456_12345621", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621, PCI: 19, ARFCN: 2850, SignalDBM: -102, Lat: 52.5258112, Lon: 13.4270562},
		{CellKey: "26201_23456_12345621", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621, PCI: 19, ARFCN: 2850, SignalDBM: -79, Lat: 52.5316737, Lon: 13.4249061},
		{CellKey: "26201_23456_12345622", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345622, PCI: 9, ARFCN: 2850, SignalDBM: -94, Lat: 52.5328931, Lon: 13.4253093},
		{CellKey: "26201_23456_12345622", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345622, PCI: 9, ARFCN: 2850, SignalDBM: -99, Lat: 52.5333851, Lon: 13.4252386},
	}
	towers := []osmtowers.Tower{
		{OSMType: "node", OSMID: 1001, Lat: 52.5300000, Lon: 13.4250000, Technology: "UMTS", HeightM: 26},
		{OSMType: "node", OSMID: 1002, Lat: 52.5300060, Lon: 13.4249824, Technology: "GSM 900", HeightM: 28},
		{OSMType: "node", OSMID: 1003, Lat: 52.5299878, Lon: 13.4239358, Technology: "GSM 1800", HeightM: 28},
	}
	sites := Match(observations, towers, Options{})
	if len(sites) != 1 {
		t.Fatalf("got %d sites, want 1: %+v", len(sites), sites)
	}
	site := sites[0]
	if site.SiteKey != "lte|262|01|23456|48225" {
		t.Fatalf("unexpected site key: %q", site.SiteKey)
	}
	if site.ENB != 48225 {
		t.Fatalf("unexpected eNB: %d", site.ENB)
	}
	if len(site.Sectors) != 2 || site.Sectors[0] != 21 || site.Sectors[1] != 22 {
		t.Fatalf("unexpected sectors: %+v", site.Sectors)
	}
	if len(site.CellKeys) != 2 {
		t.Fatalf("unexpected cell keys: %+v", site.CellKeys)
	}
	if site.Method != "osm-tower-cluster" || site.Confidence != "high" {
		t.Fatalf("unexpected site result: %+v", site)
	}
	if site.ObservedRangeM < 480 || site.ObservedRangeM > 520 {
		t.Fatalf("unexpected observed range: %f", site.ObservedRangeM)
	}
	if !site.Ambiguous || site.MastConfidence != "low" {
		t.Fatalf("expected ambiguous mast confidence, got %+v", site)
	}
	anchor := geo.Point{Lat: site.Lat, Lon: site.Lon}
	want := geo.Point{Lat: 52.5300030, Lon: 13.4249912}
	if distance := geo.DistanceMeters(anchor, want); distance > 5 {
		t.Fatalf("site anchor %.7f,%.7f is %.1f m from expected %.7f,%.7f", site.Lat, site.Lon, distance, want.Lat, want.Lon)
	}
	if len(site.Candidates) != 3 {
		t.Fatalf("got %d candidates, want 3", len(site.Candidates))
	}
	inCluster := 0
	for _, candidate := range site.Candidates {
		if candidate.InCluster {
			inCluster++
		}
	}
	if inCluster != 2 {
		t.Fatalf("got %d clustered candidates, want 2: %+v", inCluster, site.Candidates)
	}
	links := Links(observations, sites)
	if len(links) != 5 {
		t.Fatalf("got %d links, want 5: %+v", len(links), links)
	}
	for _, link := range links {
		if link.SiteKey != site.SiteKey || link.TowerLat != 52.5300000 || link.TowerLon != 13.4250000 {
			t.Fatalf("unexpected link: %+v", link)
		}
	}
}

func TestMatchRejectsOutOfRangeTower(t *testing.T) {
	observations := []Observation{
		{CellKey: "26201_23456_12345621", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621, SignalDBM: -79, Lat: 52.5316737, Lon: 13.4249061},
		{CellKey: "26201_23456_12345621", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621, SignalDBM: -95, Lat: 52.5258426, Lon: 13.4274372},
	}
	towers := []osmtowers.Tower{{OSMType: "node", OSMID: 1, Lat: 48.1374, Lon: 11.5755}}
	sites := Match(observations, towers, Options{})
	if len(sites) != 1 {
		t.Fatalf("got %d sites, want 1", len(sites))
	}
	if sites[0].Method != "no-tower-candidate" {
		t.Fatalf("expected no-tower-candidate, got %+v", sites[0])
	}
	if len(sites[0].Candidates) != 0 {
		t.Fatalf("expected no candidates, got %+v", sites[0].Candidates)
	}
}

func TestSiteKeySeparatesENodeBs(t *testing.T) {
	left := SiteKey(Observation{Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621})
	right := SiteKey(Observation{Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345622})
	if left != right {
		t.Fatalf("same eNB should share a site key: %q != %q", left, right)
	}
	other := SiteKey(Observation{Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345877})
	if left == other {
		t.Fatalf("different eNB should not share a site key: %q", left)
	}
}

func TestParseCellKey(t *testing.T) {
	mcc, mnc, tac, cid, ok := ParseCellKey("26201_23456_12345621")
	if !ok || mcc != "262" || mnc != "01" || tac != 23456 || cid != 12345621 {
		t.Fatalf("unexpected parse: %q %q %d %d %t", mcc, mnc, tac, cid, ok)
	}
	if math.Abs(float64(cid>>8)-48225) > 0 {
		t.Fatalf("unexpected eNB: %d", cid>>8)
	}
}

func TestLinksDedupeSameScanSite(t *testing.T) {
	observations := []Observation{
		{CellKey: "cell-a", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345621, SignalDBM: -90, Lat: 52.5328594, Lon: 13.4252286, TS: "2026-12-08T10:23:40Z"},
		{CellKey: "cell-b", Type: "LTE", MCC: "262", MNC: "01", TAC: 23456, CID: 12345622, SignalDBM: -91, Lat: 52.5328594, Lon: 13.4252286, TS: "2026-12-08T10:23:40Z"},
	}
	sites := []Site{{
		SiteKey: "lte|262|01|23456|48225",
		Candidates: []Candidate{{
			Tower: osmtowers.Tower{OSMType: "node", OSMID: 1, Lat: 52.5300000, Lon: 13.4250000},
		}},
	}}
	links := Links(observations, sites)
	if len(links) != 1 {
		t.Fatalf("got %d links, want 1: %+v", len(links), links)
	}
}
