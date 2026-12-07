//go:build shumate

// Package shumate contains the minimal libshumate bindings used by the map
// spike and the wifimap GUI.
package shumate

/*
#cgo pkg-config: gtk4 shumate-1.0
#include <stdint.h>
#include <stdlib.h>

extern void *shumateMapNewWithStyle(const char *id, const char *style_json, char **error_message);
extern void shumateMapSetView(void *map, double latitude, double longitude, double zoom);
extern void shumateMapLocationToWidgetCoords(void *map, void *widget, double latitude, double longitude, double *x, double *y);
extern void shumateFreeString(char *value);
extern void *gtk4MapOverlayNew(void *map);
extern void gtk4MapOverlayAddCircle(void *overlay, double lat, double lon, double radius_m, double r, double g, double b, double a, double line_width);
extern void gtk4MapOverlayAddPoint(void *overlay, double lat, double lon, double r, double g, double b, double a, double size);
extern void gtk4MapOverlayClearContent(void *overlay);
extern void gtk4MapOverlaySetPosition(void *overlay, int has_position, double lat, double lon, double radius_m);
*/
import "C"

import (
	"fmt"
	"unsafe"

	"wifimap/bindings/gtk4"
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

// SetView centers the map and sets the zoom level.
func (m *Map) SetView(latitude, longitude, zoom float64) {
	C.shumateMapSetView(m.Ptr(), C.double(latitude), C.double(longitude), C.double(zoom))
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

// AddPoint adds a fixed-size marker in widget pixels.
func (o *Overlay) AddPoint(latitude, longitude float64, color Color, size float64) {
	C.gtk4MapOverlayAddPoint(o.Ptr(),
		C.double(latitude), C.double(longitude),
		C.double(color.R), C.double(color.G), C.double(color.B), C.double(color.A),
		C.double(size))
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
