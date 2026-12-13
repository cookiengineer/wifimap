// Package geo contains the coordinate and slippy-map helpers used by wifimap.
package geo

import (
	"math"
)

const earthRadiusM = 6371008.8

// Point is a WGS84 coordinate.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Bounds is a WGS84 bounding box. Min is the south-west corner, Max the
// north-east corner.
type Bounds struct {
	Min Point `json:"min"`
	Max Point `json:"max"`
}

// NewBounds returns a normalised bounding box.
func NewBounds(a, b Point) Bounds {
	return Bounds{
		Min: Point{Lat: math.Min(a.Lat, b.Lat), Lon: math.Min(a.Lon, b.Lon)},
		Max: Point{Lat: math.Max(a.Lat, b.Lat), Lon: math.Max(a.Lon, b.Lon)},
	}
}

// Expand grows the bounds by the given number of degrees.
func (b Bounds) Expand(degrees float64) Bounds {
	return Bounds{
		Min: Point{Lat: b.Min.Lat - degrees, Lon: b.Min.Lon - degrees},
		Max: Point{Lat: b.Max.Lat + degrees, Lon: b.Max.Lon + degrees},
	}
}

// Union returns the smallest box containing both inputs.
func (b Bounds) Union(other Bounds) Bounds {
	return Bounds{
		Min: Point{Lat: math.Min(b.Min.Lat, other.Min.Lat), Lon: math.Min(b.Min.Lon, other.Min.Lon)},
		Max: Point{Lat: math.Max(b.Max.Lat, other.Max.Lat), Lon: math.Max(b.Max.Lon, other.Max.Lon)},
	}
}

// Contains reports whether p is inside the box (inclusive).
func (b Bounds) Contains(p Point) bool {
	return p.Lat >= b.Min.Lat && p.Lat <= b.Max.Lat &&
		p.Lon >= b.Min.Lon && p.Lon <= b.Max.Lon
}

// Center returns the box centre.
func (b Bounds) Center() Point {
	return Point{Lat: (b.Min.Lat + b.Max.Lat) / 2, Lon: (b.Min.Lon + b.Max.Lon) / 2}
}

// BoundsAround returns a bounding box enclosing a circle of radiusMeters
// around center.
func BoundsAround(center Point, radiusMeters float64) Bounds {
	north := Destination(center, 0, radiusMeters)
	south := Destination(center, 180, radiusMeters)
	east := Destination(center, 90, radiusMeters)
	west := Destination(center, 270, radiusMeters)
	return Bounds{
		Min: Point{Lat: south.Lat, Lon: west.Lon},
		Max: Point{Lat: north.Lat, Lon: east.Lon},
	}
}

// Valid reports whether the point is a plausible WGS84 coordinate.
func (p Point) Valid() bool {
	return p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180
}

// DistanceMeters returns the great-circle distance between two points.
func DistanceMeters(a, b Point) float64 {
	lat1 := a.Lat * math.Pi / 180
	lat2 := b.Lat * math.Pi / 180
	dLat := (b.Lat - a.Lat) * math.Pi / 180
	dLon := (b.Lon - a.Lon) * math.Pi / 180

	h := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1)*math.Cos(lat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// BearingDegrees returns the initial bearing from a to b.
func BearingDegrees(a, b Point) float64 {
	lat1 := a.Lat * math.Pi / 180
	lat2 := b.Lat * math.Pi / 180
	dLon := (b.Lon - a.Lon) * math.Pi / 180

	y := math.Sin(dLon) * math.Cos(lat2)
	x := math.Cos(lat1)*math.Sin(lat2) - math.Sin(lat1)*math.Cos(lat2)*math.Cos(dLon)
	return math.Mod(math.Atan2(y, x)*180/math.Pi+360, 360)
}

// Destination returns the point reached by travelling distanceMeters from p
// along bearingDegrees.
func Destination(p Point, bearingDegrees, distanceMeters float64) Point {
	angular := distanceMeters / earthRadiusM
	bearing := bearingDegrees * math.Pi / 180
	lat1 := p.Lat * math.Pi / 180
	lon1 := p.Lon * math.Pi / 180

	lat2 := math.Asin(math.Sin(lat1)*math.Cos(angular) +
		math.Cos(lat1)*math.Sin(angular)*math.Cos(bearing))
	lon2 := lon1 + math.Atan2(
		math.Sin(bearing)*math.Sin(angular)*math.Cos(lat1),
		math.Cos(angular)-math.Sin(lat1)*math.Sin(lat2),
	)

	return Point{Lat: lat2 * 180 / math.Pi, Lon: normalizeLon(lon2 * 180 / math.Pi)}
}

// CirclePoints returns a closed polygon approximating a circle.
func CirclePoints(center Point, radiusMeters float64, segments int) []Point {
	if segments < 8 {
		segments = 8
	}
	points := make([]Point, 0, segments+1)
	for i := 0; i <= segments; i++ {
		points = append(points, Destination(center, float64(i)*360/float64(segments), radiusMeters))
	}
	return points
}

func normalizeLon(lon float64) float64 {
	for lon > 180 {
		lon -= 360
	}
	for lon < -180 {
		lon += 360
	}
	return lon
}

// ZoomForBounds returns the fractional zoom level that fits bounds into a
// viewport of width x height pixels with optional padding.
func ZoomForBounds(bounds Bounds, width, height, padding float64) float64 {
	if width <= 0 || height <= 0 {
		return 0
	}
	if padding < 0 {
		padding = 0
	}
	usableWidth := width - 2*padding
	usableHeight := height - 2*padding
	if usableWidth <= 1 || usableHeight <= 1 {
		return 0
	}
	minLon := math.Max(-180, math.Min(180, bounds.Min.Lon))
	maxLon := math.Max(-180, math.Min(180, bounds.Max.Lon))
	north := math.Min(85.05112878, math.Max(-85.05112878, bounds.Max.Lat))
	south := math.Min(85.05112878, math.Max(-85.05112878, bounds.Min.Lat))
	dx := math.Abs((maxLon - minLon) / 360)
	dy := math.Abs(mercatorY(south) - mercatorY(north))
	if dx < 1e-12 {
		dx = 1e-12
	}
	if dy < 1e-12 {
		dy = 1e-12
	}
	// A zoom-0 world is 256 pixels wide.
	zoomX := math.Log2(usableWidth / (256 * dx))
	zoomY := math.Log2(usableHeight / (256 * dy))
	zoom := math.Min(zoomX, zoomY)
	if zoom < 0 {
		return 0
	}
	return zoom
}

func mercatorY(lat float64) float64 {
	radians := lat * math.Pi / 180
	return (1 - math.Log(math.Tan(radians)+1/math.Cos(radians))/math.Pi) / 2
}

// TileX returns the slippy-map tile X coordinate for a longitude.
func TileX(lon float64, z int) int {
	n := math.Exp2(float64(z))
	return int(math.Floor((lon + 180) / 360 * n))
}

// TileY returns the slippy-map tile Y coordinate for a latitude.
func TileY(lat float64, z int) int {
	rad := lat * math.Pi / 180
	n := math.Exp2(float64(z))
	return int(math.Floor((1 - math.Log(math.Tan(rad)+1/math.Cos(rad))/math.Pi) / 2 * n))
}

// TileBounds returns the geographic bounds of a tile.
func TileBounds(z, x, y int) Bounds {
	return Bounds{
		Min: Point{Lat: TileYToLat(y+1, z), Lon: TileXToLon(x, z)},
		Max: Point{Lat: TileYToLat(y, z), Lon: TileXToLon(x+1, z)},
	}
}

// TileXToLon converts a tile X edge to longitude.
func TileXToLon(x int, z int) float64 {
	n := math.Exp2(float64(z))
	return float64(x)/n*360 - 180
}

// TileYToLat converts a tile Y edge to latitude.
func TileYToLat(y int, z int) float64 {
	n := math.Exp2(float64(z))
	return math.Atan(math.Sinh(math.Pi*(1-2*float64(y)/n))) * 180 / math.Pi
}

// TileRange returns the inclusive tile range covering bounds at zoom z.
func TileRange(b Bounds, z int) (minX, minY, maxX, maxY int) {
	minX = TileX(b.Min.Lon, z)
	maxX = TileX(b.Max.Lon, z)
	minY = TileY(b.Max.Lat, z)
	maxY = TileY(b.Min.Lat, z)
	return
}
