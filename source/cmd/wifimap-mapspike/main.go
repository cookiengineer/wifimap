//go:build shumate

// Command wifimap-mapspike is a minimal libshumate + Protomaps rendering test.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sync"

	"wifimap/aggregate"
	"wifimap/assets"
	"wifimap/atlas"
	"wifimap/bindings/gtk4"
	"wifimap/bindings/shumate"
	"wifimap/geo"
)

func main() {
	atlasPath := flag.String("atlas", "", "local .pmtiles archive")
	tileURL := flag.String("tile-url", "", "tile URL template (if --atlas is not used)")
	wifiPath := flag.String("wifi", "", "aggregate wifi.json to overlay")
	lat := flag.Float64("lat", 52.52, "initial latitude")
	lon := flag.Float64("lon", 13.405, "initial longitude")
	zoom := flag.Float64("zoom", 11, "initial zoom")
	flag.Parse()

	var cleanup func()
	if *atlasPath != "" {
		server, err := atlas.Serve(*atlasPath, "127.0.0.1:0")
		if err != nil {
			fmt.Fprintf(os.Stderr, "mapspike: %v\n", err)
			os.Exit(1)
		}
		*tileURL = server.TileURL
		cleanup = func() { _ = server.Close() }
	}
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()
	if *tileURL == "" {
		fmt.Fprintln(os.Stderr, "mapspike: provide --atlas or --tile-url")
		os.Exit(2)
	}

	style, err := assets.ProtomapsStyle(*tileURL, 0, 15)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mapspike: style: %v\n", err)
		os.Exit(1)
	}
	mapWidget, err := shumate.NewMapWithStyle("protomaps", string(style))
	if err != nil {
		fmt.Fprintf(os.Stderr, "mapspike: %v\n", err)
		os.Exit(1)
	}

	overlayContainer := gtk4.OverlayNew()
	overlayContainer.SetChild(mapWidget.Widget)
	overlay := shumate.NewOverlay(mapWidget)
	overlayContainer.AddOverlay(overlay.Widget)
	overlay.SetPosition(true, *lat, *lon, 30)
	if *wifiPath != "" {
		if err := loadWiFi(overlay, *wifiPath); err != nil {
			fmt.Fprintf(os.Stderr, "mapspike: %v\n", err)
			os.Exit(1)
		}
	} else {
		// Visible demo data so the overlay can be checked without a session.
		for index, offset := range []geo.Point{
			{Lat: 0.006, Lon: 0.004},
			{Lat: -0.004, Lon: 0.007},
			{Lat: 0.002, Lon: -0.008},
		} {
			point := geo.Point{Lat: *lat + offset.Lat, Lon: *lon + offset.Lon}
			overlay.AddCircle(point.Lat, point.Lon, 80+float64(index)*40, shumate.Color{R: 0.2, G: 0.8, B: 0.4, A: 0.9}, 2)
			overlay.AddPoint(point.Lat, point.Lon, shumate.Color{R: 0.2, G: 0.8, B: 0.4, A: 1}, 10)
		}
	}

	app := gtk4.ApplicationNew("de.cookiengineer.wifimap.mapspike")
	var activated sync.Once
	app.OnActivate(func() {
		activated.Do(func() {
			window := gtk4.ApplicationWindowNew(app)
			window.SetTitle("wifimap mapspike")
			window.SetDefaultSize(1200, 800)
			window.SetChild(&overlayContainer.Widget)
			mapWidget.SetView(*lat, *lon, *zoom)
			window.Present()
		})
	})
	// GTKApplication parses its own command line; our flags have already been
	// consumed by the flag package.
	os.Exit(app.Run([]string{os.Args[0]}))
}

func loadWiFi(overlay *shumate.Overlay, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var result aggregate.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	for _, ap := range result.APs {
		if ap.Estimate == nil {
			continue
		}
		color := shumate.Color{R: 0.2, G: 0.8, B: 0.4, A: 0.9}
		if ap.Best != nil {
			switch {
			case ap.Best.RSSIDBM >= -55:
				color = shumate.Color{R: 0.1, G: 0.9, B: 0.3, A: 0.95}
			case ap.Best.RSSIDBM >= -70:
				color = shumate.Color{R: 0.95, G: 0.75, B: 0.1, A: 0.95}
			default:
				color = shumate.Color{R: 0.9, G: 0.25, B: 0.2, A: 0.95}
			}
		}
		overlay.AddCircle(ap.Estimate.Lat, ap.Estimate.Lon, ap.Estimate.RadiusM, color, 2)
		overlay.AddPoint(ap.Estimate.Lat, ap.Estimate.Lon, color, 8)
	}
	return nil
}
