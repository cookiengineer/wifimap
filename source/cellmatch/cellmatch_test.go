package cellmatch

import (
	"math"
	"testing"

	"wifimap/geo"
	"wifimap/osmtowers"
)

func TestMatchHaarlemSite(t *testing.T) {
	observations := []Observation{
		{CellKey: "20404_21916_26436630", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630, PCI: 19, ARFCN: 2850, SignalDBM: -95, Lat: 52.37988317, Lon: 4.6419086},
		{CellKey: "20404_21916_26436630", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630, PCI: 19, ARFCN: 2850, SignalDBM: -102, Lat: 52.37985181, Lon: 4.64152759},
		{CellKey: "20404_21916_26436630", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630, PCI: 19, ARFCN: 2850, SignalDBM: -79, Lat: 52.38571429, Lon: 4.63937748},
		{CellKey: "20404_21916_26436629", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436629, PCI: 9, ARFCN: 2850, SignalDBM: -94, Lat: 52.38693372, Lon: 4.63978066},
		{CellKey: "20404_21916_26436629", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436629, PCI: 9, ARFCN: 2850, SignalDBM: -99, Lat: 52.38742569, Lon: 4.63970996},
	}
	towers := []osmtowers.Tower{
		{OSMType: "node", OSMID: 599557489, Lat: 52.3840406, Lon: 4.6394714, Technology: "UMTS", HeightM: 26},
		{OSMType: "node", OSMID: 599557490, Lat: 52.3840466, Lon: 4.6394538, Technology: "GSM 900", HeightM: 28},
		{OSMType: "node", OSMID: 599557491, Lat: 52.3840284, Lon: 4.6384072, Technology: "GSM 1800", HeightM: 28},
	}
	sites := Match(observations, towers, Options{})
	if len(sites) != 1 {
		t.Fatalf("got %d sites, want 1: %+v", len(sites), sites)
	}
	site := sites[0]
	if site.SiteKey != "lte|204|04|21916|103268" {
		t.Fatalf("unexpected site key: %q", site.SiteKey)
	}
	if site.ENB != 103268 {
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
	want := geo.Point{Lat: 52.3840436, Lon: 4.6394626}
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
		if link.SiteKey != site.SiteKey || link.TowerLat != 52.3840406 || link.TowerLon != 4.6394714 {
			t.Fatalf("unexpected link: %+v", link)
		}
	}
}

func TestMatchRejectsOutOfRangeTower(t *testing.T) {
	observations := []Observation{
		{CellKey: "20404_21916_26436630", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630, SignalDBM: -79, Lat: 52.38571429, Lon: 4.63937748},
		{CellKey: "20404_21916_26436630", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630, SignalDBM: -95, Lat: 52.37988317, Lon: 4.6419086},
	}
	towers := []osmtowers.Tower{{OSMType: "node", OSMID: 1, Lat: 52.52, Lon: 13.40}}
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
	left := SiteKey(Observation{Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630})
	right := SiteKey(Observation{Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436631})
	if left != right {
		t.Fatalf("same eNB should share a site key: %q != %q", left, right)
	}
	other := SiteKey(Observation{Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436886})
	if left == other {
		t.Fatalf("different eNB should not share a site key: %q", left)
	}
}

func TestParseCellKey(t *testing.T) {
	mcc, mnc, tac, cid, ok := ParseCellKey("20404_21916_26436630")
	if !ok || mcc != "204" || mnc != "04" || tac != 21916 || cid != 26436630 {
		t.Fatalf("unexpected parse: %q %q %d %d %t", mcc, mnc, tac, cid, ok)
	}
	if math.Abs(float64(cid>>8)-103268) > 0 {
		t.Fatalf("unexpected eNB: %d", cid>>8)
	}
}

func TestLinksDedupeSameScanSite(t *testing.T) {
	observations := []Observation{
		{CellKey: "cell-a", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436629, SignalDBM: -90, Lat: 52.3869, Lon: 4.6397, TS: "2026-12-08T10:23:40Z"},
		{CellKey: "cell-b", Type: "LTE", MCC: "204", MNC: "04", TAC: 21916, CID: 26436630, SignalDBM: -91, Lat: 52.3869, Lon: 4.6397, TS: "2026-12-08T10:23:40Z"},
	}
	sites := []Site{{
		SiteKey: "lte|204|04|21916|103268",
		Candidates: []Candidate{{
			Tower: osmtowers.Tower{OSMType: "node", OSMID: 1, Lat: 52.3840406, Lon: 4.6394714},
		}},
	}}
	links := Links(observations, sites)
	if len(links) != 1 {
		t.Fatalf("got %d links, want 1: %+v", len(links), links)
	}
}
