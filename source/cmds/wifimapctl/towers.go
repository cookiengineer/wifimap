package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"wifimap/atlas"
	"wifimap/cache"
	"wifimap/geo"
	"wifimap/osmtowers"
	"wifimap/store"
	"wifimap/towerfetch"
)

func cmdTowers(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl towers {fetch|import|info} ...")
		return 2
	}
	switch args[0] {
	case "fetch":
		return cmdTowersFetch(args[1:])
	case "import":
		return cmdTowersImport(args[1:])
	case "info":
		return cmdTowersInfo(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown towers command %q\n", args[0])
		return 2
	}
}

func cmdTowersFetch(args []string) int {
	fs := flag.NewFlagSet("towers fetch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	atlasFlag := fs.String("atlas", "", "atlas path or cached basename")
	bboxText := fs.String("bbox", "", "minLon,minLat,maxLon,maxLat")
	areaName := fs.String("area", "", "area name (default: atlas basename)")
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	endpoint := fs.String("endpoint", "", "Overpass API endpoint")
	refresh := fs.Bool("refresh", false, "replace an existing tower cache")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cacheStore := cache.New(*cacheRoot)
	if err := cacheStore.EnsureDirs(); err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers fetch: %v\n", err)
		return 1
	}

	atlasPath := ""
	if *atlasFlag != "" {
		resolved, err := cacheStore.ResolveAtlas(*atlasFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl towers fetch: %v\n", err)
			return 1
		}
		atlasPath = resolved
	}
	var bounds geo.Bounds
	if *bboxText != "" {
		parsed, err := atlas.ParseBBox(*bboxText)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl towers fetch: %v\n", err)
			return 1
		}
		bounds = parsed
	} else if atlasPath != "" {
		loaded, err := atlas.Load(atlasPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl towers fetch: %v\n", err)
			return 1
		}
		bounds = loaded.BBox
	} else {
		fmt.Fprintln(os.Stderr, "wifimapctl towers fetch: --atlas or --bbox is required")
		return 2
	}

	area := *areaName
	if area == "" && atlasPath != "" {
		area = cache.AreaName(atlasPath)
	}
	if area == "" {
		center := bounds.Center()
		area = fmt.Sprintf("towers-%.4f-%.4f", center.Lat, center.Lon)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	result, err := towerfetch.Run(ctx, towerfetch.Options{
		Cache:    cacheStore,
		Area:     area,
		Bounds:   bounds,
		Endpoint: *endpoint,
		Atlas:    filepath.Base(atlasPath),
		Refresh:  *refresh,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers fetch: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return 0
	}
	if result.Skipped {
		fmt.Printf("towers: %s already cached (%d towers); use --refresh to update\n", area, result.Count)
		return 0
	}
	fmt.Printf("wrote %s: %d communication towers\n", result.Path, result.Count)
	return 0
}

func cmdTowersImport(args []string) int {
	fs := flag.NewFlagSet("towers import", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	osmPath := fs.String("osm", "", "local OSM XML file")
	atlasFlag := fs.String("atlas", "", "atlas path or cached basename")
	areaName := fs.String("area", "", "area name (default: atlas basename)")
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *osmPath == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl towers import: --osm is required")
		return 2
	}
	cacheStore := cache.New(*cacheRoot)
	if err := cacheStore.EnsureDirs(); err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers import: %v\n", err)
		return 1
	}
	atlasPath := ""
	if *atlasFlag != "" {
		resolved, err := cacheStore.ResolveAtlas(*atlasFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl towers import: %v\n", err)
			return 1
		}
		atlasPath = resolved
	}
	area := *areaName
	if area == "" && atlasPath != "" {
		area = cache.AreaName(atlasPath)
	}
	if area == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl towers import: --area or --atlas is required")
		return 2
	}
	file, err := os.Open(*osmPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers import: %v\n", err)
		return 1
	}
	defer file.Close()
	towers, err := osmtowers.ParseOSM(file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers import: %v\n", err)
		return 1
	}
	bounds := boundsOfTowers(towers)
	if atlasPath != "" {
		if loaded, err := atlas.Load(atlasPath); err == nil {
			bounds = loaded.BBox
		}
	}
	meta := cache.TowerMeta{
		Schema:      osmtowers.Schema,
		Area:        area,
		BBox:        bounds,
		Source:      "openstreetmap",
		License:     osmtowers.License,
		Attribution: "© OpenStreetMap contributors",
		FetchedAt:   time.Now().UTC().Format(time.RFC3339),
		Count:       len(towers),
	}
	if atlasPath != "" {
		meta.Atlas = filepath.Base(atlasPath)
	}
	path, err := cacheStore.WriteAreaTowers(area, meta, towers)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers import: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"area":  area,
			"path":  path,
			"count": len(towers),
			"meta":  meta,
		})
		return 0
	}
	fmt.Printf("wrote %s: %d communication towers\n", path, len(towers))
	return 0
}

func boundsOfTowers(towers []osmtowers.Tower) geo.Bounds {
	if len(towers) == 0 {
		return geo.Bounds{}
	}
	bounds := geo.Bounds{
		Min: geo.Point{Lat: towers[0].Lat, Lon: towers[0].Lon},
		Max: geo.Point{Lat: towers[0].Lat, Lon: towers[0].Lon},
	}
	for _, tower := range towers[1:] {
		bounds.Min.Lat = math.Min(bounds.Min.Lat, tower.Lat)
		bounds.Min.Lon = math.Min(bounds.Min.Lon, tower.Lon)
		bounds.Max.Lat = math.Max(bounds.Max.Lat, tower.Lat)
		bounds.Max.Lon = math.Max(bounds.Max.Lon, tower.Lon)
	}
	return bounds
}

func cmdTowersInfo(args []string) int {
	fs := flag.NewFlagSet("towers info", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cacheStore := cache.New(*cacheRoot)
	areas, err := cacheStore.TowerAreaFiles()
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl towers info: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"cache":  cacheStore.Root,
			"towers": areas,
		})
		return 0
	}
	fmt.Printf("cache: %s\n", cacheStore.Root)
	if len(areas) == 0 {
		fmt.Println("towers: none cached")
		return 0
	}
	for _, area := range areas {
		fmt.Printf("towers: %s (%d, %s, fetched %s)\n",
			area.Area, area.Count, area.Source, area.FetchedAt)
	}
	return 0
}

func loadCachedTowers(cacheStore *cache.Cache, area string) []osmtowers.Tower {
	if cacheStore == nil || area == "" {
		return nil
	}
	towers, _, err := cacheStore.LoadAreaTowers(area)
	if err != nil {
		return nil
	}
	return towers
}

func resolveTowerArea(cacheStore *cache.Cache, atlasFlag, areaFlag, sessionDir string) string {
	if areaFlag != "" {
		return areaFlag
	}
	if atlasFlag != "" {
		if resolved, err := cacheStore.ResolveAtlas(atlasFlag); err == nil {
			return cache.AreaName(resolved)
		}
	}
	if sessionDir != "" {
		if session, err := store.LoadSession(sessionDir); err == nil {
			if session.Area != "" {
				return session.Area
			}
			if session.Atlas != "" {
				return cache.AreaName(session.Atlas)
			}
		}
	}
	return ""
}
