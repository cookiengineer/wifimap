package atlas

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/protomaps/go-pmtiles/pmtiles"

	"wifimap/geo"
)

func TestParseBBox(t *testing.T) {
	bounds, err := ParseBBox("13.2,52.4,13.5,52.6")
	if err != nil {
		t.Fatal(err)
	}
	if bounds.Min.Lon != 13.2 || bounds.Min.Lat != 52.4 || bounds.Max.Lon != 13.5 || bounds.Max.Lat != 52.6 {
		t.Fatalf("unexpected bounds: %+v", bounds)
	}
	if _, err := ParseBBox("13.2,52.4,13.5"); err == nil {
		t.Fatal("expected bbox error")
	}
}

func TestMakePlan(t *testing.T) {
	bounds := geo.Bounds{
		Min: geo.Point{Lat: 52.4, Lon: 13.2},
		Max: geo.Point{Lat: 52.6, Lon: 13.5},
	}
	plan := MakePlan(bounds, 10, 12)
	if plan.TotalTiles == 0 || len(plan.TilesByZoom) != 3 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if plan.EstimatedBytes != plan.TotalTiles*plan.AverageTile {
		t.Fatalf("unexpected estimate: %+v", plan)
	}
	if plan.AverageTile != DefaultAverageTileBytes {
		t.Fatalf("average tile = %d, want %d", plan.AverageTile, DefaultAverageTileBytes)
	}
}

func TestCovers(t *testing.T) {
	cached := &Atlas{BBox: geo.Bounds{
		Min: geo.Point{Lat: 52.4, Lon: 13.3},
		Max: geo.Point{Lat: 52.6, Lon: 13.5},
	}}
	if !Covers(cached, geo.Bounds{Min: geo.Point{Lat: 52.45, Lon: 13.35}, Max: geo.Point{Lat: 52.55, Lon: 13.45}}) {
		t.Fatal("expected covered bounds")
	}
	if Covers(cached, geo.Bounds{Min: geo.Point{Lat: 52.7, Lon: 13.35}, Max: geo.Point{Lat: 52.8, Lon: 13.45}}) {
		t.Fatal("expected uncovered bounds")
	}
	if Covers(nil, geo.Bounds{}) {
		t.Fatal("nil atlas should not cover bounds")
	}
}

func TestLoadMinimalHeader(t *testing.T) {
	header := pmtiles.HeaderV3{
		SpecVersion:         3,
		Clustered:           true,
		InternalCompression: pmtiles.Gzip,
		TileCompression:     pmtiles.Gzip,
		TileType:            pmtiles.Mvt,
		MinZoom:             6,
		MaxZoom:             15,
		MinLonE7:            132000000,
		MinLatE7:            524000000,
		MaxLonE7:            135000000,
		MaxLatE7:            526000000,
	}
	data := pmtiles.SerializeHeader(header)
	path := filepath.Join(t.TempDir(), "berlin.pmtiles")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	atlas, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if atlas.Name != "berlin" || atlas.TileType != "mvt" {
		t.Fatalf("unexpected atlas: %+v", atlas)
	}
	if atlas.MinZoom != 6 || atlas.MaxZoom != 15 {
		t.Fatalf("unexpected zooms: %+v", atlas)
	}
	if atlas.BBox.Min.Lon != 13.2 || atlas.BBox.Max.Lat != 52.6 {
		t.Fatalf("unexpected bbox: %+v", atlas.BBox)
	}
	if atlas.TileExtension() != "mvt" {
		t.Fatalf("unexpected extension: %q", atlas.TileExtension())
	}
}
