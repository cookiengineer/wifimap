//go:build shumate

// Package shumate contains the minimal libshumate bindings used by the map
// spike and the wifimap GUI.
package shumate

/*
#cgo pkg-config: gtk4 shumate-1.0
#cgo LDFLAGS: -lm
#include <stdint.h>
#include <stdlib.h>

extern void *shumateMapNewWithStyle(const char *id, const char *style_json, char **error_message);
extern void shumateMapSetView(void *map, double latitude, double longitude, double zoom);
extern double shumateMapGetZoom(void *map);
extern void shumateMapGetZoomLimits(void *map, double *min_zoom, double *max_zoom);
extern void shumateMapSetZoomLimits(void *map, double min_zoom, double max_zoom);
extern void shumateMapGoTo(void *map, double latitude, double longitude, double zoom, unsigned int duration_ms);
extern int shumateMapGetBounds(void *map, void *widget, double *min_lat, double *min_lon, double *max_lat, double *max_lon);
extern int shumateMapSetStyle(void *map, const char *id, const char *style_json, char **error_message);
extern void shumateMapLocationToWidgetCoords(void *map, void *widget, double latitude, double longitude, double *x, double *y);
extern void shumateFreeString(char *value);
extern void *gtk4MapOverlayNew(void *map);
extern void gtk4MapOverlayAddCircle(void *overlay, double lat, double lon, double radius_m, double r, double g, double b, double a, double line_width);
extern void gtk4MapOverlayAddCircles(void *overlay, int count, const double *coords, const double *radii, double r, double g, double b, double a, double line_width);
extern void gtk4MapOverlayAddPoint(void *overlay, double lat, double lon, double r, double g, double b, double a, double size);
extern void gtk4MapOverlayAddDots(void *overlay, int count, const double *coords, double r, double g, double b, double a, double size);
extern void gtk4MapOverlayAddLine(void *overlay, int count, const double *coords, double r, double g, double b, double a, double line_width);
extern void gtk4MapOverlayClearContent(void *overlay);
extern void gtk4MapOverlaySetCenterMarker(void *overlay, int visible);
extern void gtk4MapOverlaySetPosition(void *overlay, int has_position, double lat, double lon, double radius_m);
*/
import "C"

import (
	"fmt"
	"unsafe"

	"wifimap/bindings/gtk4"
	"wifimap/geo"
)

// Map wraps a ShumateMap widget.
type Map struct {
	*gtk4.Widget
}

// NewMapWithStyle creates a ShumateMap backed by a vector renderer.
func NewMapWithStyle(id, styleJSON string) (*Map, error) {
	cID := C.CString(id)
	cStyle := C.CString(styleJSON)
	defer C.free(unsafe.Pointer(cID))
	defer C.free(unsafe.Pointer(cStyle))

	var cError *C.char
	ptr := C.shumateMapNewWithStyle(cID, cStyle, &cError)
	if ptr == nil {
		message := "shumate vector renderer failed"
		if cError != nil {
			message = C.GoString(cError)
			C.shumateFreeString(cError)
		}
		return nil, fmt.Errorf("%s", message)
	}
	return &Map{Widget: gtk4.WidgetFromPointer(ptr)}, nil
}

// SetStyle replaces the vector style/map source, for example after loading a
// newly downloaded atlas.
func (m *Map) SetStyle(id, styleJSON string) error {
	cID := C.CString(id)
	cStyle := C.CString(styleJSON)
	defer C.free(unsafe.Pointer(cID))
	defer C.free(unsafe.Pointer(cStyle))

	var cError *C.char
	if C.shumateMapSetStyle(m.Ptr(), cID, cStyle, &cError) == 0 {
		message := "shumate vector renderer failed"
		if cError != nil {
			message = C.GoString(cError)
			C.shumateFreeString(cError)
		}
		return fmt.Errorf("%s", message)
	}
	return nil
}

// SetView centers the map and sets the zoom level.
func (m *Map) SetView(latitude, longitude, zoom float64) {
	C.shumateMapSetView(m.Ptr(), C.double(latitude), C.double(longitude), C.double(zoom))
}

// GoTo animates the map to a new center and zoom level.
func (m *Map) GoTo(latitude, longitude, zoom float64) {
	C.shumateMapGoTo(m.Ptr(), C.double(latitude), C.double(longitude), C.double(zoom), C.uint(300))
}

// Zoom returns the current viewport zoom level.
func (m *Map) Zoom() float64 {
	return float64(C.shumateMapGetZoom(m.Ptr()))
}

// ZoomLimits returns the viewport's minimum and maximum zoom levels.
func (m *Map) ZoomLimits() (float64, float64) {
	var minZoom, maxZoom C.double
	C.shumateMapGetZoomLimits(m.Ptr(), &minZoom, &maxZoom)
	return float64(minZoom), float64(maxZoom)
}

// SetZoomLimits sets the viewport's minimum and maximum zoom levels.
func (m *Map) SetZoomLimits(minZoom, maxZoom float64) {
	C.shumateMapSetZoomLimits(m.Ptr(), C.double(minZoom), C.double(maxZoom))
}

// Bounds returns the geographic bounds of the visible viewport.
func (m *Map) Bounds(widget *gtk4.Widget) (geo.Bounds, bool) {
	if widget == nil {
		return geo.Bounds{}, false
	}
	var minLat, minLon, maxLat, maxLon C.double
	if C.shumateMapGetBounds(m.Ptr(), widget.Ptr(), &minLat, &minLon, &maxLat, &maxLon) == 0 {
		return geo.Bounds{}, false
	}
	bounds := geo.Bounds{
		Min: geo.Point{Lat: float64(minLat), Lon: float64(minLon)},
		Max: geo.Point{Lat: float64(maxLat), Lon: float64(maxLon)},
	}
	return bounds, bounds.Min.Valid() && bounds.Max.Valid()
}

// LocationToWidgetCoords projects a coordinate into widget coordinates.
func (m *Map) LocationToWidgetCoords(widget *gtk4.Widget, latitude, longitude float64) (float64, float64) {
	var x, y C.double
	C.shumateMapLocationToWidgetCoords(m.Ptr(), widget.Ptr(), C.double(latitude), C.double(longitude), &x, &y)
	return float64(x), float64(y)
}

// Color is an RGBA colour in the 0..1 range.
type Color struct {
	R float64
	G float64
	B float64
	A float64
}

// Overlay is a transparent Cairo layer on top of a Map.
type Overlay struct {
	*gtk4.Widget
}

// NewOverlay creates the transparent overlay for mapWidget.
func NewOverlay(mapWidget *Map) *Overlay {
	ptr := C.gtk4MapOverlayNew(mapWidget.Ptr())
	return &Overlay{Widget: gtk4.WidgetFromPointer(ptr)}
}

// Clear removes all circles and points.
func (o *Overlay) Clear() {
	C.gtk4MapOverlayClearContent(o.Ptr())
}

// AddCircle adds a geographic circle (for example an AP uncertainty radius).
func (o *Overlay) AddCircle(latitude, longitude, radiusMeters float64, color Color, lineWidth float64) {
	C.gtk4MapOverlayAddCircle(o.Ptr(),
		C.double(latitude), C.double(longitude), C.double(radiusMeters),
		C.double(color.R), C.double(color.G), C.double(color.B), C.double(color.A),
		C.double(lineWidth))
}

// AddCircles adds a batch of geographic circles.
func (o *Overlay) AddCircles(points []geo.Point, radii []float64, color Color, lineWidth float64) {
	if len(points) == 0 || len(points) != len(radii) {
		return
	}
	coords := make([]C.double, len(points)*2)
	radiusValues := make([]C.double, len(points))
	for index, point := range points {
		coords[index*2] = C.double(point.Lat)
		coords[index*2+1] = C.double(point.Lon)
		radiusValues[index] = C.double(radii[index])
	}
	C.gtk4MapOverlayAddCircles(o.Ptr(), C.int(len(points)), &coords[0], &radiusValues[0],
		C.double(color.R), C.double(color.G), C.double(color.B), C.double(color.A),
		C.double(lineWidth))
}

// AddPoint adds a fixed-size marker in widget pixels.
func (o *Overlay) AddPoint(latitude, longitude float64, color Color, size float64) {
	C.gtk4MapOverlayAddPoint(o.Ptr(),
		C.double(latitude), C.double(longitude),
		C.double(color.R), C.double(color.G), C.double(color.B), C.double(color.A),
		C.double(size))
}

// AddDots adds a batch of lightweight filled dots without outlines.
func (o *Overlay) AddDots(points []geo.Point, color Color, size float64) {
	if len(points) == 0 {
		return
	}
	coords := make([]C.double, len(points)*2)
	for index, point := range points {
		coords[index*2] = C.double(point.Lat)
		coords[index*2+1] = C.double(point.Lon)
	}
	C.gtk4MapOverlayAddDots(o.Ptr(), C.int(len(points)), &coords[0],
		C.double(color.R), C.double(color.G), C.double(color.B), C.double(color.A),
		C.double(size))
}

// AddLine adds a geographic polyline (for example the GPS track).
func (o *Overlay) AddLine(points []geo.Point, color Color, lineWidth float64) {
	if len(points) < 2 {
		return
	}
	coords := make([]C.double, len(points)*2)
	for index, point := range points {
		coords[index*2] = C.double(point.Lat)
		coords[index*2+1] = C.double(point.Lon)
	}
	C.gtk4MapOverlayAddLine(o.Ptr(), C.int(len(points)), &coords[0],
		C.double(color.R), C.double(color.G), C.double(color.B), C.double(color.A),
		C.double(lineWidth))
}

// SetCenterMarker shows or hides the fixed red dot at the viewport center.
func (o *Overlay) SetCenterMarker(visible bool) {
	value := C.int(0)
	if visible {
		value = 1
	}
	C.gtk4MapOverlaySetCenterMarker(o.Ptr(), value)
}

// SetPosition sets the current receiver position and accuracy radius.
func (o *Overlay) SetPosition(hasPosition bool, latitude, longitude, radiusMeters float64) {
	value := C.int(0)
	if hasPosition {
		value = 1
	}
	C.gtk4MapOverlaySetPosition(o.Ptr(), value,
		C.double(latitude), C.double(longitude), C.double(radiusMeters))
}
