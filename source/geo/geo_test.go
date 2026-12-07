package geo

import (
	"math"
	"testing"
)

func TestDistanceMeters(t *testing.T) {
	berlin := Point{Lat: 52.52, Lon: 13.405}
	paris := Point{Lat: 48.8566, Lon: 2.3522}
	got := DistanceMeters(berlin, paris)
	want := 877500.0
	if math.Abs(got-want) > 10000 {
		t.Fatalf("distance = %.0f, want about %.0f", got, want)
	}
}

func TestTileBoundsAndRange(t *testing.T) {
	b := TileBounds(0, 0, 0)
	if math.Abs(b.Min.Lat+85.05112878) > 0.0001 || math.Abs(b.Max.Lon-180) > 0.0001 {
		t.Fatalf("unexpected world bounds: %+v", b)
	}
	b = TileBounds(10, 550, 335)
	if b.Min.Lat >= b.Max.Lat || b.Min.Lon >= b.Max.Lon {
		t.Fatalf("invalid tile bounds: %+v", b)
	}
	minX, minY, maxX, maxY := TileRange(Bounds{
		Min: Point{Lat: 52.4, Lon: 13.2},
		Max: Point{Lat: 52.6, Lon: 13.5},
	}, 12)
	if minX > maxX || minY > maxY {
		t.Fatalf("invalid tile range: %d,%d .. %d,%d", minX, minY, maxX, maxY)
	}
}

func TestDestination(t *testing.T) {
	start := Point{Lat: 52.52, Lon: 13.405}
	end := Destination(start, 90, 1000)
	if d := DistanceMeters(start, end); math.Abs(d-1000) > 1 {
		t.Fatalf("destination distance = %.2f", d)
	}
}
