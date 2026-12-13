package location

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"wifimap/model"
)

const (
	geoClueService   = "org.freedesktop.GeoClue2"
	geoClueManager   = "/org/freedesktop/GeoClue2/Manager"
	geoClueManagerIf = "org.freedesktop.GeoClue2.Manager"
	geoClueClientIf  = "org.freedesktop.GeoClue2.Client"
	geoClueLocation  = "org.freedesktop.GeoClue2.Location"
)

type geoClueProvider struct {
	mu         sync.Mutex
	conn       *dbus.Conn
	client     dbus.BusObject
	clientPath dbus.ObjectPath
	started    bool
	desktopID  string
}

// NewGeoClue returns a GeoClue2 location provider. It is most useful on
// Phosh/postmarketOS, where the system may use GPS, Wi-Fi, and cell data.
func NewGeoClue(desktopID string) (Provider, error) {
	if desktopID == "" {
		desktopID = "de.cookiengineer.wifimap"
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, fmt.Errorf("GeoClue system bus: %w", err)
	}
	manager := conn.Object(geoClueService, dbus.ObjectPath(geoClueManager))
	var clientPath dbus.ObjectPath
	if err := manager.Call(geoClueManagerIf+".GetClient", 0).Store(&clientPath); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("GeoClue GetClient: %w", err)
	}
	client := conn.Object(geoClueService, clientPath)
	provider := &geoClueProvider{conn: conn, client: client, clientPath: clientPath, desktopID: desktopID}
	if err := provider.setProperty("DesktopId", desktopID); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := provider.setProperty("RequestedAccuracyLevel", uint32(5)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := client.Call(geoClueClientIf+".Start", 0).Err; err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("GeoClue Start: %w", err)
	}
	provider.started = true
	return provider, nil
}

func (g *geoClueProvider) Name() string { return "geoclue" }

func (g *geoClueProvider) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.started {
		_ = g.client.Call(geoClueClientIf+".Stop", 0).Err
		g.started = false
	}
	if g.conn != nil {
		return g.conn.Close()
	}
	return nil
}

func (g *geoClueProvider) Current(ctx context.Context) (model.GPSFix, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.started {
		return model.GPSFix{}, fmt.Errorf("GeoClue client is not started")
	}
	deadline := time.Now().Add(5 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok {
		deadline = ctxDeadline
	}
	for {
		fix, ok, err := g.readLocation()
		if err != nil {
			return model.GPSFix{}, err
		}
		if ok {
			return fix, nil
		}
		if time.Now().After(deadline) {
			return model.GPSFix{}, ErrNoFix
		}
		select {
		case <-ctx.Done():
			return model.GPSFix{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (g *geoClueProvider) readLocation() (model.GPSFix, bool, error) {
	var path dbus.ObjectPath
	if err := g.client.Call("org.freedesktop.DBus.Properties.Get", 0, geoClueClientIf, "Location").Store(&path); err != nil {
		return model.GPSFix{}, false, fmt.Errorf("GeoClue location property: %w", err)
	}
	if path == "" || path == "/" {
		return model.GPSFix{}, false, nil
	}
	location := g.conn.Object(geoClueService, path)
	var properties map[string]dbus.Variant
	if err := location.Call("org.freedesktop.DBus.Properties.GetAll", 0, geoClueLocation).Store(&properties); err != nil {
		return model.GPSFix{}, false, fmt.Errorf("GeoClue location: %w", err)
	}
	lat, okLat := variantFloat(properties, "Latitude")
	lon, okLon := variantFloat(properties, "Longitude")
	if !okLat || !okLon || (lat == 0 && lon == 0) {
		return model.GPSFix{}, false, nil
	}
	accuracy, _ := variantFloat(properties, "Accuracy")
	altitude, _ := variantFloat(properties, "Altitude")
	speed, _ := variantFloat(properties, "Speed")
	heading, _ := variantFloat(properties, "Heading")
	fix := model.GPSFix{
		V:         model.Version,
		TS:        time.Now().UTC().Format(time.RFC3339Nano),
		Lat:       lat,
		Lon:       lon,
		Mode:      2,
		Source:    "geoclue",
		ValidTime: true,
	}
	if accuracy > 0 {
		fix.EPHM = &accuracy
	}
	if !math.IsNaN(altitude) {
		fix.AltM = &altitude
	}
	if !math.IsNaN(speed) {
		fix.SpeedMPS = &speed
	}
	if !math.IsNaN(heading) {
		fix.TrackDeg = &heading
	}
	return fix, true, nil
}

func (g *geoClueProvider) setProperty(name string, value any) error {
	err := g.client.Call("org.freedesktop.DBus.Properties.Set", 0,
		geoClueClientIf, name, dbus.MakeVariant(value)).Err
	if err != nil {
		return fmt.Errorf("GeoClue set %s: %w", name, err)
	}
	return nil
}

func variantFloat(properties map[string]dbus.Variant, key string) (float64, bool) {
	value, ok := properties[key]
	if !ok {
		return 0, false
	}
	switch typed := value.Value().(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case uint32:
		return float64(typed), true
	default:
		return 0, false
	}
}
