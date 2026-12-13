package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"wifimap/aggregate"
	"wifimap/cache"
	"wifimap/osmtowers"
	"wifimap/store"
)

func cmdCells(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl cells {sites} ...")
		return 2
	}
	switch args[0] {
	case "sites":
		return cmdCellsSites(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown cells command %q\n", args[0])
		return 2
	}
}

func cmdCellsSites(args []string) int {
	fs := flag.NewFlagSet("cells sites", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataRoot := fs.String("data", "", "data directory")
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	atlasFlag := fs.String("atlas", "", "atlas path or cached basename")
	areaFlag := fs.String("area", "", "atlas area name")
	towersFlag := fs.String("towers", "", "tower JSONL file (default: cached area towers)")
	write := fs.Bool("write", false, "write the aggregate with detected tower positions")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := parseWithPositional(fs, args); err != nil {
		return 2
	}
	st := store.New(*dataRoot)
	sessionArg := fs.Arg(0)
	if sessionArg == "" {
		list, err := st.ListSessions()
		if err != nil || len(list) == 0 {
			fmt.Fprintln(os.Stderr, "wifimapctl cells sites: no sessions found")
			return 1
		}
		sessionArg = list[len(list)-1].ID
	}
	dir, err := st.FindSession(sessionArg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl cells sites: %v\n", err)
		return 1
	}
	cacheStore := cache.New(*cacheRoot)
	towers, err := loadSiteTowers(cacheStore, *towersFlag, *atlasFlag, *areaFlag, dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl cells sites: %v\n", err)
		return 1
	}
	if len(towers) == 0 {
		fmt.Fprintln(os.Stderr, "wifimapctl cells sites: no towers available; run \"wifimapctl towers fetch --atlas <file>\" or pass --towers")
		return 1
	}
	result, err := aggregate.AggregateSessionWithTowers(dir, towers)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl cells sites: %v\n", err)
		return 1
	}
	path := ""
	if *write {
		result, path, err = aggregate.WriteSessionWithTowers(dir, towers)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl cells sites: %v\n", err)
			return 1
		}
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Path string            `json:"path"`
			Data *aggregate.Result `json:"data"`
		}{Path: path, Data: result})
		return 0
	}
	fmt.Printf("session: %s\n", dir)
	fmt.Printf("towers: %d\n", len(towers))
	for _, site := range result.CellSites {
		fmt.Printf("site %s: %s %.7f,%.7f radius=%.0fm confidence=%s mast=%s ambiguous=%t\n",
			site.SiteKey, site.Method, site.Lat, site.Lon, site.RadiusM,
			site.Confidence, site.MastConfidence, site.Ambiguous)
		for _, candidate := range site.Candidates {
			fmt.Printf("  candidate %s/%d %.7f,%.7f score=%.1f dB distance=%.0fm cluster=%t\n",
				candidate.Tower.OSMType, candidate.Tower.OSMID,
				candidate.Tower.Lat, candidate.Tower.Lon,
				candidate.ScoreDB, candidate.DistanceM, candidate.InCluster)
		}
	}
	if *write {
		fmt.Printf("wrote %s\n", path)
	}
	return 0
}

func loadSiteTowers(cacheStore *cache.Cache, towersPath, atlasFlag, areaFlag, sessionDir string) ([]osmtowers.Tower, error) {
	if towersPath != "" {
		return osmtowers.LoadFile(towersPath)
	}
	area := resolveTowerArea(cacheStore, atlasFlag, areaFlag, sessionDir)
	if area == "" {
		return nil, nil
	}
	towers, _, err := cacheStore.LoadAreaTowers(area)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return towers, nil
}
