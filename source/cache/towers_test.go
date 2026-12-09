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
		Min: geo.Point{Lat: 52.38, Lon: 4.63},
		Max: geo.Point{Lat: 52.39, Lon: 4.65},
	}
	towers := []osmtowers.Tower{
		{OSMType: "node", OSMID: 1, Lat: 52.3840406, Lon: 4.6394714, Technology: "UMTS"},
		{OSMType: "node", OSMID: 2, Lat: 52.3840466, Lon: 4.6394538, Technology: "GSM 900"},
	}
	path, err := store.WriteAreaTowers("haarlem-nl-15km", TowerMeta{BBox: bounds}, towers)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(store.TowersDir(), "haarlem-nl-15km.jsonl") {
		t.Fatalf("unexpected path: %s", path)
	}
	loaded, meta, err := store.LoadAreaTowers("haarlem-nl-15km")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 2 || meta.Count != 2 || meta.License != osmtowers.License {
		t.Fatalf("unexpected towers: %+v meta=%+v", loaded, meta)
	}
	if meta.Schema != osmtowers.Schema || meta.Area != "haarlem-nl-15km" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	areas, err := store.TowerAreaFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(areas) != 1 || areas[0].Area != "haarlem-nl-15km" {
		t.Fatalf("unexpected area list: %+v", areas)
	}
}
