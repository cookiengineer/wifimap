package cache

import (
	"path/filepath"
	"testing"

	"wifimap/geo"
	"wifimap/osmtowers"
)

func TestAreaTowersRoundTrip(t *testing.T) {
	store := New(t.TempDir())
	bounds := geo.Bounds{
		Min: geo.Point{Lat: 52.52, Lon: 13.42},
		Max: geo.Point{Lat: 52.54, Lon: 13.43},
	}
	towers := []osmtowers.Tower{
		{OSMType: "node", OSMID: 1, Lat: 52.5300000, Lon: 13.4250000, Technology: "UMTS"},
		{OSMType: "node", OSMID: 2, Lat: 52.5300060, Lon: 13.4249824, Technology: "GSM 900"},
	}
	path, err := store.WriteAreaTowers("berlin-de-15km", TowerMeta{BBox: bounds}, towers)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(store.TowersDir(), "berlin-de-15km.jsonl") {
		t.Fatalf("unexpected path: %s", path)
	}
	loaded, meta, err := store.LoadAreaTowers("berlin-de-15km")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 2 || meta.Count != 2 || meta.License != osmtowers.License {
		t.Fatalf("unexpected towers: %+v meta=%+v", loaded, meta)
	}
	if meta.Schema != osmtowers.Schema || meta.Area != "berlin-de-15km" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	areas, err := store.TowerAreaFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(areas) != 1 || areas[0].Area != "berlin-de-15km" {
		t.Fatalf("unexpected area list: %+v", areas)
	}
}
