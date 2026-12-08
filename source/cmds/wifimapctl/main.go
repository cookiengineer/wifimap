// Command wifimapctl is the headless control tool for wifimap.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wifimap/aggregate"
	"wifimap/atlas"
	"wifimap/beacondb"
	"wifimap/cache"
	"wifimap/geo"
	"wifimap/location"
	"wifimap/model"
	androidimport "wifimap/parsers/android"
	"wifimap/parsers/wigle"
	"wifimap/positioning"
	"wifimap/sampler"
	"wifimap/scanner"
	"wifimap/scanner/kismet"
	"wifimap/store"
	"wifimap/wigleapi"
)

const version = "0.1.0-dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "scan":
		return cmdScan(args[1:])
	case "doctor":
		return cmdDoctor(args[1:])
	case "import":
		return cmdImport(args[1:])
	case "sessions":
		return cmdSessions(args[1:])
	case "aggregate":
		return cmdAggregate(args[1:])
	case "atlas":
		return cmdAtlas(args[1:])
	case "wigle":
		return cmdWigle(args[1:])
	case "cache":
		return cmdCache(args[1:])
	case "version":
		fmt.Printf("wifimapctl %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return 0
	case "help", "-h", "--help":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `wifimapctl - Wi-Fi mapping control tool

Usage:
  wifimapctl scan [options]
  wifimapctl doctor [--json]
  wifimapctl import wigle <file.csv> [options]
  wifimapctl import android <file.jsonl> [options]
  wifimapctl sessions list [--json]
  wifimapctl aggregate [session-id|session-dir] [--json]
  wifimapctl atlas info <file.pmtiles> [--json]
  wifimapctl atlas plan --bbox minLon,minLat,maxLon,maxLat --zoom 6-15
  wifimapctl atlas fetch --input <url|file> --output <file.pmtiles> --bbox ... --zoom 6-15
  wifimapctl atlas serve <file.pmtiles> [--addr 127.0.0.1:0]
  wifimapctl wigle profile|transactions|search|pull|sanitize ...
  wifimapctl cache migrate|points|info ...
  wifimapctl version

Run "wifimapctl <command> -h" for command options.
`)
}

func cmdScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	backendName := fs.String("backend", "auto", "scanner backend: auto, iw, nmcli, kismet, mock")
	iface := fs.String("iface", "", "wireless interface (auto-detected when empty)")
	kismetAddr := fs.String("kismet", "http://127.0.0.1:2501", "Kismet API address")
	kismetKey := fs.String("kismet-key", "", "Kismet API key")
	kismetUser := fs.String("kismet-user", "", "Kismet username")
	kismetPass := fs.String("kismet-pass", "", "Kismet password")
	gpsName := fs.String("gps", "none", "GPS provider: none, mock, gpsd, geoclue, auto")
	gpsAddr := fs.String("gps-addr", "127.0.0.1:2947", "gpsd address")
	lat := fs.Float64("lat", 0, "mock latitude")
	lon := fs.Float64("lon", 0, "mock longitude")
	accuracy := fs.Float64("accuracy", 5, "mock/GPS accuracy in metres")
	step := fs.Float64("step", 0, "mock movement per fix in metres")
	interval := fs.Duration("interval", 3*time.Second, "scan interval")
	duration := fs.Duration("duration", 0, "stop after this duration (0 = until signal)")
	once := fs.Bool("once", false, "perform exactly one scan")
	dataRoot := fs.String("data", "", "data directory (default: XDG data dir)")
	wpsDir := fs.String("wps-dir", "", "local WPS database directory (default: data dir)")
	wpsFixture := fs.String("wps-fixture", "", "sanitized WiGLE fixture directory for local WPS")
	beaconURL := fs.String("beacondb-url", "", "beaconDB geolocation endpoint (empty = disabled)")
	wigleLive := fs.Bool("wigle-live", false, "use WiGLE AP lookup for unknown BSSIDs (requires WIGLE_API_NAME/WIGLE_API_TOKEN)")
	name := fs.String("name", "", "session name")
	atlasFlag := fs.String("atlas", "", "atlas path or cached basename")
	pointsFlag := fs.String("points", "", "points file path or cached basename")
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	jsonOut := fs.Bool("json", false, "print a JSON summary to stdout")
	requireAPs := fs.Bool("require-aps", false, "exit nonzero if no access points were seen")
	timeout := fs.Duration("timeout", 20*time.Second, "single scan timeout")
	quiet := fs.Bool("quiet", false, "suppress scan progress logs")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *iface == "" &&
		!strings.EqualFold(*backendName, "mock") &&
		!strings.EqualFold(*backendName, "kismet") {
		detected, err := scanner.FirstInterface()
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl scan: %v\n", err)
			return 1
		}
		*iface = detected
	}

	backend, err := scanner.New(*backendName, scanner.Options{
		Interface: *iface,
		Timeout:   *timeout,
		Kismet: kismet.Options{
			Address:  *kismetAddr,
			APIKey:   *kismetKey,
			User:     *kismetUser,
			Password: *kismetPass,
			Timeout:  *timeout,
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl scan: %v\n", err)
		return 1
	}
	defer backend.Close()

	baseGPS := *gpsName
	useGeoClueLocator := false
	switch baseGPS {
	case "auto":
		baseGPS = "gpsd"
		useGeoClueLocator = true
	case "geoclue", "geoclue2":
		baseGPS = "none"
		useGeoClueLocator = true
	}
	loc, err := location.New(baseGPS, location.Options{
		Address:        *gpsAddr,
		Lat:            *lat,
		Lon:            *lon,
		AccuracyMeters: *accuracy,
		StepMeters:     *step,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl scan: %v\n", err)
		return 1
	}
	defer loc.Close()

	st := store.New(*dataRoot)
	wpsPath := *wpsDir
	var wps *positioning.DB
	var wpsErr error
	if *wpsFixture != "" {
		wps, wpsErr = positioning.LoadFixtureDir(*wpsFixture)
	} else {
		if wpsPath == "" {
			wpsPath = st.Root
		}
		wps, wpsErr = positioning.LoadDataDir(wpsPath)
	}
	if wpsErr != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl scan: WPS database: %v\n", wpsErr)
		wps = nil
	}
	var locators []sampler.ScanLocator
	if wps != nil {
		locators = append(locators, wps)
	}
	if useGeoClueLocator {
		if geoClue, geoErr := location.NewGeoClue(""); geoErr == nil {
			locators = append(locators, location.FixLocator{Provider: geoClue})
		} else {
			fmt.Fprintf(os.Stderr, "wifimapctl scan: GeoClue unavailable: %v\n", geoErr)
		}
	}
	if *beaconURL != "" {
		locators = append(locators, beacondb.New(*beaconURL))
	}
	if *wigleLive {
		name, token := wigleCredentials()
		if name != "" && token != "" {
			locators = append(locators, wigleapi.NewLocator(wigleapi.New(name, token)))
		}
	}
	cacheStore := cache.New(*cacheRoot)
	_ = cacheStore.EnsureDirs()
	atlasResolved, err := cacheStore.ResolveAtlas(*atlasFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl scan: %v\n", err)
		return 1
	}
	area := ""
	pointsResolved := ""
	if atlasResolved != "" {
		area = cache.AreaName(atlasResolved)
	}
	if *pointsFlag != "" {
		pointsResolved = cacheStore.ResolvePoints(*pointsFlag)
	} else if area != "" {
		pointsResolved = cacheStore.PointsPathForArea(area)
	}
	atlasName := ""
	if atlasResolved != "" {
		atlasName = filepath.Base(atlasResolved)
	}
	pointsName := ""
	if pointsResolved != "" {
		pointsName = filepath.Base(pointsResolved)
	}
	hostname, _ := os.Hostname()
	sessionName := *name
	if sessionName == "" {
		sessionName = time.Now().Format("2006-01-02 15:04:05")
	}
	writer, err := st.NewSession(store.NewSessionOptions{
		Name:   sessionName,
		Source: "scan:" + backend.Name(),
		Device: map[string]string{
			"hostname":  hostname,
			"os":        runtime.GOOS,
			"backend":   backend.Name(),
			"gps":       loc.Name(),
			"interface": *iface,
			"version":   version,
		},
		Area:   area,
		Atlas:  atlasName,
		Points: pointsName,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl scan: create session: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *duration > 0 && !*once {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}

	logger := log.New(io.Discard, "", 0)
	if !*quiet {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	stats, runErr := sampler.Run(ctx, backend, loc, writer, sampler.Options{
		Interval: *interval,
		Once:     *once,
		Locators: locators,
		Logger:   logger,
	})
	if runErr != nil {
		_ = writer.Abort()
		fmt.Fprintf(os.Stderr, "wifimapctl scan: %v\n", runErr)
		return 1
	}
	if err := writer.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl scan: close session: %v\n", err)
		return 1
	}
	if count, err := positioning.AddSessionFingerprints(st.Root, writer.Dir()); err == nil && count > 0 {
		logger.Printf("local fingerprints: %d new scan fingerprints", count)
	}
	pointsCount := 0
	if atlasResolved != "" && pointsResolved != "" {
		if _, _, err := aggregate.WriteSession(writer.Dir()); err != nil {
			logger.Printf("aggregate session: %v", err)
		}
		document, err := cacheStore.WriteAreaPoints(st.Root, atlasResolved, area, pointsResolved)
		if err != nil {
			logger.Printf("points cache: %v", err)
		} else {
			pointsCount = len(document.Points)
		}
	}

	summary := struct {
		SessionID  string        `json:"session_id"`
		SessionDir string        `json:"session_dir"`
		Backend    string        `json:"backend"`
		GPS        string        `json:"gps"`
		Interface  string        `json:"interface,omitempty"`
		Area       string        `json:"area,omitempty"`
		Atlas      string        `json:"atlas,omitempty"`
		Points     string        `json:"points,omitempty"`
		PointCount int           `json:"point_count,omitempty"`
		Stats      sampler.Stats `json:"stats"`
	}{
		SessionID:  writer.ID(),
		SessionDir: writer.Dir(),
		Backend:    backend.Name(),
		GPS:        loc.Name(),
		Interface:  *iface,
		Area:       area,
		Atlas:      atlasName,
		Points:     pointsName,
		PointCount: pointsCount,
		Stats:      stats,
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
	} else {
		fmt.Printf("session: %s\n", summary.SessionID)
		fmt.Printf("directory: %s\n", summary.SessionDir)
		fmt.Printf("scans: %d, observations: %d, fixes: %d\n", stats.Scans, stats.Observations, stats.Fixes)
		if area != "" {
			fmt.Printf("area: %s, points: %s (%d)\n", area, filepath.Base(pointsResolved), pointsCount)
		}
	}
	if *requireAPs && stats.Observations == 0 {
		fmt.Fprintln(os.Stderr, "wifimapctl scan: no access points were observed")
		return 2
	}
	return 0
}

func cmdCache(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl cache {migrate|points|info} ...")
		return 2
	}
	switch args[0] {
	case "migrate":
		return cmdCacheMigrate(args[1:])
	case "points":
		return cmdCachePoints(args[1:])
	case "info":
		return cmdCacheInfo(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown cache command %q\n", args[0])
		return 2
	}
}

func cmdCacheMigrate(args []string) int {
	fs := flag.NewFlagSet("cache migrate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataRoot := fs.String("data", "", "wifimap data directory")
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	storeRoot := store.New(*dataRoot).Root
	cacheStore := cache.New(*cacheRoot)
	moved, err := cacheStore.MigrateAtlases(storeRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl cache migrate: %v\n", err)
		return 1
	}
	summary := map[string]any{
		"data":    storeRoot,
		"cache":   cacheStore.Root,
		"atlases": cacheStore.AtlasesDir(),
		"moved":   moved,
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
	} else {
		fmt.Printf("moved %d atlas file(s) to %s\n", moved, cacheStore.AtlasesDir())
	}
	return 0
}

func cmdCachePoints(args []string) int {
	fs := flag.NewFlagSet("cache points", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataRoot := fs.String("data", "", "wifimap data directory")
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	atlasPath := fs.String("atlas", "", "atlas path or cached basename")
	area := fs.String("area", "", "area name (default: atlas basename)")
	pointsPath := fs.String("points", "", "points file path or cached basename")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cacheStore := cache.New(*cacheRoot)
	_ = cacheStore.EnsureDirs()
	resolvedAtlas, err := cacheStore.ResolveAtlas(*atlasPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl cache points: %v\n", err)
		return 1
	}
	areaName := *area
	if areaName == "" && resolvedAtlas != "" {
		areaName = cache.AreaName(resolvedAtlas)
	}
	if areaName == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl cache points: --atlas or --area is required")
		return 2
	}
	resolvedPoints := cacheStore.ResolvePoints(*pointsPath)
	if resolvedPoints == "" {
		resolvedPoints = cacheStore.PointsPathForArea(areaName)
	}
	document, err := cacheStore.WriteAreaPoints(store.New(*dataRoot).Root, resolvedAtlas, areaName, resolvedPoints)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl cache points: %v\n", err)
		return 1
	}
	summary := map[string]any{
		"area":   document.Area,
		"atlas":  document.Atlas,
		"points": resolvedPoints,
		"count":  document.Count,
		"bbox":   document.BBox,
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
	} else {
		fmt.Printf("wrote %s: %d points\n", resolvedPoints, document.Count)
	}
	return 0
}

func cmdCacheInfo(args []string) int {
	fs := flag.NewFlagSet("cache info", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cacheRoot := fs.String("cache", "", "cache directory (default: XDG cache dir)")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cacheStore := cache.New(*cacheRoot)
	atlases, _ := cacheStore.AtlasFiles()
	pointFiles, _ := filepath.Glob(filepath.Join(cacheStore.PointsDir(), "*.jsonl"))
	pointFilesJSON, _ := filepath.Glob(filepath.Join(cacheStore.PointsDir(), "*.json"))
	pointFiles = append(pointFiles, pointFilesJSON...)
	type pointInfo struct {
		File  string `json:"file"`
		Area  string `json:"area,omitempty"`
		Atlas string `json:"atlas,omitempty"`
		Count int    `json:"count"`
	}
	var points []pointInfo
	for _, path := range pointFiles {
		if strings.HasSuffix(path, ".meta.json") {
			continue
		}
		document, err := cache.LoadPointsFile(path)
		if err != nil {
			continue
		}
		points = append(points, pointInfo{
			File:  path,
			Area:  document.Area,
			Atlas: document.Atlas,
			Count: document.Count,
		})
	}
	state := cacheStore.LoadState()
	summary := map[string]any{
		"cache":   cacheStore.Root,
		"atlases": atlases,
		"points":  points,
		"state":   state,
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
		return 0
	}
	fmt.Printf("cache: %s\n", cacheStore.Root)
	for _, path := range atlases {
		fmt.Printf("atlas: %s\n", path)
	}
	for _, point := range points {
		fmt.Printf("points: %s (%d, area=%s atlas=%s)\n", point.File, point.Count, point.Area, point.Atlas)
	}
	if state.LastAtlas != "" {
		fmt.Printf("last atlas: %s\n", state.LastAtlas)
	}
	if state.LastPoints != "" {
		fmt.Printf("last points: %s\n", state.LastPoints)
	}
	return 0
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	type report struct {
		Version        string            `json:"version"`
		UID            int               `json:"uid"`
		Root           bool              `json:"root"`
		Commands       map[string]string `json:"commands"`
		Interfaces     []string          `json:"interfaces"`
		Wireless       []string          `json:"wireless"`
		NetworkManager string            `json:"networkmanager,omitempty"`
		Rfkill         string            `json:"rfkill,omitempty"`
		Routes         string            `json:"routes,omitempty"`
		DataRoot       string            `json:"data_root"`
		DataWritable   bool              `json:"data_writable"`
	}
	rep := report{
		Version:  version,
		UID:      os.Geteuid(),
		Root:     os.Geteuid() == 0,
		Commands: map[string]string{},
		DataRoot: store.DefaultRoot(),
	}
	for _, name := range []string{"iw", "nmcli", "rfkill", "ip", "gpsd", "kismet", "gpsfake"} {
		if path, err := exec.LookPath(name); err == nil {
			rep.Commands[name] = path
		} else {
			rep.Commands[name] = ""
		}
	}
	if ifaces, err := scanner.DetectInterfaces(); err == nil {
		rep.Wireless = ifaces
	}
	if entries, err := os.ReadDir("/sys/class/net"); err == nil {
		for _, entry := range entries {
			rep.Interfaces = append(rep.Interfaces, entry.Name())
		}
	}
	rep.NetworkManager = commandText("nmcli", "-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device", "status")
	rep.Rfkill = commandText("rfkill", "list")
	rep.Routes = commandText("ip", "route")
	if err := os.MkdirAll(rep.DataRoot, 0o755); err == nil {
		test := filepath.Join(rep.DataRoot, ".doctor-write-test")
		if err := os.WriteFile(test, []byte("ok"), 0o644); err == nil {
			rep.DataWritable = true
			_ = os.Remove(test)
		}
	}

	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(rep)
		return 0
	}
	fmt.Printf("wifimapctl %s (%s/%s)\n", rep.Version, runtime.GOOS, runtime.GOARCH)
	fmt.Printf("uid: %d (root=%v)\n", rep.UID, rep.Root)
	fmt.Printf("data: %s (writable=%v)\n", rep.DataRoot, rep.DataWritable)
	fmt.Printf("wireless: %s\n", strings.Join(rep.Wireless, ", "))
	for _, name := range []string{"iw", "nmcli", "rfkill", "ip", "gpsd", "kismet", "gpsfake"} {
		fmt.Printf("%-8s %s\n", name+":", rep.Commands[name])
	}
	if rep.NetworkManager != "" {
		fmt.Println("NetworkManager:")
		fmt.Println(indent(rep.NetworkManager))
	}
	if rep.Rfkill != "" {
		fmt.Println("rfkill:")
		fmt.Println(indent(rep.Rfkill))
	}
	if rep.Routes != "" {
		fmt.Println("routes:")
		fmt.Println(indent(rep.Routes))
	}
	return 0
}

func cmdImport(args []string) int {
	if len(args) > 0 && args[0] == "android" {
		return cmdImportAndroid(args[1:])
	}
	if len(args) == 0 || args[0] != "wigle" {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl import wigle <file.csv> [options] | wifimapctl import android <file.jsonl> [options]")
		return 2
	}
	fs := flag.NewFlagSet("import wigle", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataRoot := fs.String("data", "", "data directory")
	name := fs.String("name", "", "session name")
	dryRun := fs.Bool("dry-run", false, "parse without writing")
	jsonOut := fs.Bool("json", false, "print JSON")
	types := fs.String("types", "WIFI", "comma-separated types to import")
	sinceText := fs.String("since", "", "only rows at or after this time (RFC3339 or YYYY-MM-DD)")
	if err := parseWithPositional(fs, args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl import wigle <file.csv> [options] | wifimapctl import android <file.jsonl> [options]")
		return 2
	}
	path := fs.Arg(0)

	var since *time.Time
	if *sinceText != "" {
		parsed, err := parseSince(*sinceText)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl import: invalid --since: %v\n", err)
			return 2
		}
		since = &parsed
	}
	typeList := splitList(*types)

	st := store.New(*dataRoot)
	var writer *store.SessionWriter
	var err error
	if !*dryRun {
		sessionName := *name
		if sessionName == "" {
			sessionName = "wigle import " + filepath.Base(path)
		}
		writer, err = st.NewSession(store.NewSessionOptions{
			Name:   sessionName,
			Source: "wigle-csv",
			Device: map[string]string{
				"hostname": hostname(),
				"os":       runtime.GOOS,
				"version":  version,
			},
			Wigle: &model.WigleProvenance{File: path},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl import: create session: %v\n", err)
			return 1
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	summary, importErr := wigle.ImportCSV(ctx, path, writer, wigle.ImportOptions{
		Types:  typeList,
		Since:  since,
		DryRun: *dryRun,
	})
	if importErr != nil {
		if writer != nil {
			_ = writer.Abort()
		}
		fmt.Fprintf(os.Stderr, "wifimapctl import: %v\n", importErr)
		return 1
	}

	sessionID, sessionDir := "", ""
	if writer != nil {
		_ = writer.SetWigle(&model.WigleProvenance{
			Format:       summary.Format.Version,
			Preheader:    summary.Format.Preheader,
			File:         path,
			ImportedRows: summary.Imported,
			SkippedRows:  summary.SkippedType + summary.Invalid,
		})
		if err := writer.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl import: close session: %v\n", err)
			return 1
		}
		sessionID, sessionDir = writer.ID(), writer.Dir()
	}

	result := struct {
		SessionID  string        `json:"session_id,omitempty"`
		SessionDir string        `json:"session_dir,omitempty"`
		Summary    wigle.Summary `json:"summary"`
	}{SessionID: sessionID, SessionDir: sessionDir, Summary: summary}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return 0
	}
	fmt.Printf("file: %s (WiGLE %s)\n", path, summary.Format.Version)
	fmt.Printf("rows=%d imported=%d skipped_type=%d invalid=%d no_location=%d no_time=%d\n",
		summary.Rows, summary.Imported, summary.SkippedType, summary.Invalid, summary.NoLocation, summary.NoTime)
	if summary.FirstSeen != "" {
		fmt.Printf("time range: %s .. %s\n", summary.FirstSeen, summary.LastSeen)
	}
	if summary.Bounds != nil {
		fmt.Printf("bbox: %.6f,%.6f .. %.6f,%.6f\n",
			summary.Bounds.Min.Lat, summary.Bounds.Min.Lon, summary.Bounds.Max.Lat, summary.Bounds.Max.Lon)
	}
	if sessionID != "" {
		fmt.Printf("session: %s\n", sessionID)
		fmt.Printf("directory: %s\n", sessionDir)
	}
	for _, warning := range summary.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
	return 0
}

func cmdImportAndroid(args []string) int {
	fs := flag.NewFlagSet("import android", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataRoot := fs.String("data", "", "data directory")
	name := fs.String("name", "", "session name")
	dryRun := fs.Bool("dry-run", false, "parse without writing")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := parseWithPositional(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl import android <file.jsonl> [options]")
		return 2
	}
	path := fs.Arg(0)
	st := store.New(*dataRoot)
	var writer *store.SessionWriter
	var err error
	if !*dryRun {
		sessionName := *name
		if sessionName == "" {
			sessionName = "android import " + filepath.Base(path)
		}
		writer, err = st.NewSession(store.NewSessionOptions{
			Name:   sessionName,
			Source: model.OriginAndroid,
			Device: map[string]string{
				"hostname": hostname(),
				"os":       runtime.GOOS,
				"version":  version,
			},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl import android: create session: %v\n", err)
			return 1
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	summary, importErr := androidimport.ImportJSONL(ctx, path, writer)
	if importErr != nil {
		if writer != nil {
			_ = writer.Abort()
		}
		fmt.Fprintf(os.Stderr, "wifimapctl import android: %v\n", importErr)
		return 1
	}
	sessionID, sessionDir := "", ""
	if writer != nil {
		_ = writer.UpdateMeta(func(meta *model.Session) {
			if len(summary.Device) > 0 {
				meta.Device = summary.Device
			}
			if summary.StartedAt != "" {
				meta.StartedAt = summary.StartedAt
			}
			if summary.Session != "" && *name == "" {
				meta.Name = summary.Session
			}
			meta.Notes = "imported from " + path
		})
		if err := writer.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl import android: close session: %v\n", err)
			return 1
		}
		if summary.EndedAt != "" {
			_ = store.UpdateSessionMeta(writer.Dir(), func(meta *model.Session) {
				meta.EndedAt = summary.EndedAt
				if summary.Status != "" && summary.Status != "complete" {
					meta.Status = "incomplete"
				}
			})
		}
		sessionID, sessionDir = writer.ID(), writer.Dir()
	}
	result := struct {
		SessionID  string                `json:"session_id,omitempty"`
		SessionDir string                `json:"session_dir,omitempty"`
		Summary    androidimport.Summary `json:"summary"`
	}{SessionID: sessionID, SessionDir: sessionDir, Summary: summary}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return 0
	}
	fmt.Printf("file: %s\n", path)
	fmt.Printf("gps=%d scans=%d aps=%d cells=%d skipped=%d\n",
		summary.GPSRecords, summary.ScanRecords, summary.APRecords, summary.CellRecords, summary.SkippedLines)
	if sessionID != "" {
		fmt.Printf("session: %s\n", sessionID)
		fmt.Printf("directory: %s\n", sessionDir)
	}
	for _, warning := range summary.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
	}
	return 0
}

func cmdSessions(args []string) int {
	if len(args) == 0 || args[0] != "list" {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl sessions list [--json]")
		return 2
	}
	fs := flag.NewFlagSet("sessions list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "print JSON")
	dataRoot := fs.String("data", "", "data directory")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	list, err := store.New(*dataRoot).ListSessions()
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl sessions: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(list)
		return 0
	}
	for _, session := range list {
		fmt.Printf("%s  %-10s %-14s scans=%-6d gps=%-6d %s\n",
			session.ID, session.Status, session.Source, session.Scans, session.GPS, session.Name)
	}
	return 0
}

func cmdAggregate(args []string) int {
	fs := flag.NewFlagSet("aggregate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "print JSON")
	dataRoot := fs.String("data", "", "data directory")
	if err := parseWithPositional(fs, args); err != nil {
		return 2
	}
	st := store.New(*dataRoot)
	sessionArg := fs.Arg(0)
	if sessionArg == "" {
		list, err := st.ListSessions()
		if err != nil || len(list) == 0 {
			fmt.Fprintln(os.Stderr, "wifimapctl aggregate: no sessions found")
			return 1
		}
		sessionArg = list[len(list)-1].ID
	}
	dir, err := st.FindSession(sessionArg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl aggregate: %v\n", err)
		return 1
	}
	result, path, err := aggregate.WriteSession(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl aggregate: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(struct {
			Path string            `json:"path"`
			APs  int               `json:"aps"`
			Data *aggregate.Result `json:"data"`
		}{Path: path, APs: len(result.APs), Data: result})
		return 0
	}
	fmt.Printf("wrote %s (%d access points, %d cells)\n", path, len(result.APs), len(result.Cells))
	return 0
}

// parseWithPositional allows flags before or after a positional argument.
// The standard flag package stops at the first non-flag, which is awkward for
// commands like "import wigle file.csv --data DIR".
func cmdAtlas(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl atlas {info|plan|fetch|serve} ...")
		return 2
	}
	switch args[0] {
	case "info":
		return cmdAtlasInfo(args[1:])
	case "plan":
		return cmdAtlasPlan(args[1:])
	case "fetch":
		return cmdAtlasFetch(args[1:])
	case "serve":
		return cmdAtlasServe(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown atlas command %q\n", args[0])
		return 2
	}
}

func cmdAtlasInfo(args []string) int {
	fs := flag.NewFlagSet("atlas info", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := parseWithPositional(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl atlas info <file.pmtiles> [--json]")
		return 2
	}
	value, err := atlas.Load(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl atlas info: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(value)
		return 0
	}
	fmt.Printf("name: %s\n", value.Name)
	fmt.Printf("path: %s\n", value.Path)
	fmt.Printf("format: %s (%s)\n", value.Format, value.TileType)
	fmt.Printf("zoom: %d-%d\n", value.MinZoom, value.MaxZoom)
	fmt.Printf("bbox: %.6f,%.6f .. %.6f,%.6f\n",
		value.BBox.Min.Lat, value.BBox.Min.Lon, value.BBox.Max.Lat, value.BBox.Max.Lon)
	fmt.Printf("tiles: %d\n", value.Tiles)
	fmt.Printf("size: %.1f MiB\n", float64(value.SizeBytes)/(1024*1024))
	if value.Attribution != "" {
		fmt.Printf("attribution: %s\n", value.Attribution)
	}
	return 0
}

func cmdAtlasPlan(args []string) int {
	fs := flag.NewFlagSet("atlas plan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	bboxText := fs.String("bbox", "", "minLon,minLat,maxLon,maxLat")
	zoomText := fs.String("zoom", "6-15", "min-max zoom")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *bboxText == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl atlas plan: --bbox is required")
		return 2
	}
	bounds, err := atlas.ParseBBox(*bboxText)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl atlas plan: %v\n", err)
		return 1
	}
	minZoom, maxZoom, err := parseZoomRange(*zoomText)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl atlas plan: %v\n", err)
		return 1
	}
	plan := atlas.MakePlan(bounds, minZoom, maxZoom)
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(plan)
		return 0
	}
	fmt.Printf("bbox: %.6f,%.6f .. %.6f,%.6f\n",
		plan.BBox.Min.Lat, plan.BBox.Min.Lon, plan.BBox.Max.Lat, plan.BBox.Max.Lon)
	fmt.Printf("zoom: %d-%d\n", plan.MinZoom, plan.MaxZoom)
	for zoom := plan.MinZoom; zoom <= plan.MaxZoom; zoom++ {
		fmt.Printf("  z%-2d %8d tiles\n", zoom, plan.TilesByZoom[zoom])
	}
	fmt.Printf("total: %d tiles, about %.1f MiB\n", plan.TotalTiles, float64(plan.EstimatedBytes)/(1024*1024))
	return 0
}

func cmdAtlasFetch(args []string) int {
	fs := flag.NewFlagSet("atlas fetch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "source .pmtiles URL or local file")
	output := fs.String("output", "", "output .pmtiles file")
	dataRoot := fs.String("data", "", "data directory")
	name := fs.String("name", "", "atlas name")
	bboxText := fs.String("bbox", "", "minLon,minLat,maxLon,maxLat")
	region := fs.String("region", "", "GeoJSON region file")
	zoomText := fs.String("zoom", "6-15", "min-max zoom")
	threads := fs.Int("threads", 4, "download threads")
	dryRun := fs.Bool("dry-run", false, "estimate only")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl atlas fetch: --input is required")
		return 2
	}
	if *output == "" {
		atlasName := *name
		if atlasName == "" {
			base := filepath.Base(*input)
			atlasName = strings.TrimSuffix(base, filepath.Ext(base))
		}
		if atlasName == "" || atlasName == "." {
			atlasName = "atlas"
		}
		*output = filepath.Join(store.New(*dataRoot).Root, "atlases", atlasName+".pmtiles")
	}
	minZoom, maxZoom, err := parseZoomRange(*zoomText)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl atlas fetch: %v\n", err)
		return 1
	}
	if *dryRun {
		if *bboxText == "" {
			fmt.Fprintln(os.Stderr, "wifimapctl atlas fetch: --dry-run needs --bbox")
			return 2
		}
		bounds, err := atlas.ParseBBox(*bboxText)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl atlas fetch: %v\n", err)
			return 1
		}
		plan := atlas.MakePlan(bounds, minZoom, maxZoom)
		if *jsonOut {
			_ = json.NewEncoder(os.Stdout).Encode(plan)
		} else {
			fmt.Printf("output: %s\n", *output)
			fmt.Printf("total: %d tiles, about %.1f MiB\n", plan.TotalTiles, float64(plan.EstimatedBytes)/(1024*1024))
		}
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	result, err := atlas.Fetch(ctx, atlas.FetchOptions{
		Input:      *input,
		Output:     *output,
		BBox:       *bboxText,
		RegionFile: *region,
		MinZoom:    minZoom,
		MaxZoom:    maxZoom,
		Threads:    *threads,
		DryRun:     false,
		Logger:     log.New(os.Stderr, "atlas ", 0),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl atlas fetch: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return 0
	}
	fmt.Printf("wrote %s (%d tiles, %.1f MiB)\n", result.Path, result.Tiles, float64(result.SizeBytes)/(1024*1024))
	return 0
}

func cmdAtlasServe(args []string) int {
	fs := flag.NewFlagSet("atlas serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	address := fs.String("addr", "127.0.0.1:0", "listen address")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := parseWithPositional(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl atlas serve <file.pmtiles> [--addr 127.0.0.1:0]")
		return 2
	}
	server, err := atlas.Serve(fs.Arg(0), *address)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl atlas serve: %v\n", err)
		return 1
	}
	defer server.Close()
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]string{
			"url":      server.URL,
			"tile_url": server.TileURL,
		})
	} else {
		fmt.Printf("atlas: %s\n", server.Atlas.Name)
		fmt.Printf("url: %s\n", server.URL)
		fmt.Printf("tile URL: %s\n", server.TileURL)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return 0
}

func cmdWigle(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl wigle {profile|transactions|search|pull|sanitize} ...")
		return 2
	}
	switch args[0] {
	case "profile":
		return cmdWigleProfile(args[1:])
	case "transactions":
		return cmdWigleTransactions(args[1:])
	case "search":
		return cmdWigleSearch(args[1:])
	case "pull":
		return cmdWiglePull(args[1:])
	case "sanitize":
		return cmdWigleSanitize(args[1:])
	case "seed":
		return cmdWigleSeed(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown wigle command %q\n", args[0])
		return 2
	}
}

func wigleCredentials() (string, string) {
	return os.Getenv("WIGLE_API_NAME"), os.Getenv("WIGLE_API_TOKEN")
}

func cmdWigleProfile(args []string) int {
	fs := flag.NewFlagSet("wigle profile", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	apiName := fs.String("api-name", "", "WiGLE API name (default: WIGLE_API_NAME)")
	apiToken := fs.String("api-token", "", "WiGLE API token (default: WIGLE_API_TOKEN)")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	name, token := wigleCredentials()
	if *apiName != "" {
		name = *apiName
	}
	if *apiToken != "" {
		token = *apiToken
	}
	if name == "" || token == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl wigle: set WIGLE_API_NAME and WIGLE_API_TOKEN, or use --api-name/--api-token")
		return 2
	}
	client := wigleapi.New(name, token)
	profile, err := client.Profile(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle profile: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(profile)
		return 0
	}
	fmt.Printf("WiGLE user: %v\n", profile.UserID)
	fmt.Printf("joined: %s\n", profile.JoinDate)
	fmt.Printf("last login: %s\n", profile.LastLogin)
	return 0
}

func cmdWigleTransactions(args []string) int {
	fs := flag.NewFlagSet("wigle transactions", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	apiName := fs.String("api-name", "", "WiGLE API name")
	apiToken := fs.String("api-token", "", "WiGLE API token")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	name, token := wigleCredentials()
	if *apiName != "" {
		name = *apiName
	}
	if *apiToken != "" {
		token = *apiToken
	}
	client := wigleapi.New(name, token)
	transactions, err := client.Transactions(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle transactions: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(transactions)
		return 0
	}
	for _, transaction := range transactions {
		fmt.Printf("%s  %-10s %8d lines  %s\n", transaction.TransID, transaction.Status, transaction.FileLines, transaction.FileName)
	}
	return 0
}

func cmdWigleSearch(args []string) int {
	fs := flag.NewFlagSet("wigle search", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	bboxText := fs.String("bbox", "", "minLon,minLat,maxLon,maxLat")
	onlyMine := fs.Bool("only-mine", true, "only networks first discovered by this account")
	limit := fs.Int("limit", 100, "results to fetch (max 100 per page)")
	apiName := fs.String("api-name", "", "WiGLE API name")
	apiToken := fs.String("api-token", "", "WiGLE API token")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	var bounds *geo.Bounds
	if *bboxText != "" {
		value, err := atlas.ParseBBox(*bboxText)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl wigle search: %v\n", err)
			return 1
		}
		bounds = &value
	}
	name, token := wigleCredentials()
	if *apiName != "" {
		name = *apiName
	}
	if *apiToken != "" {
		token = *apiToken
	}
	client := wigleapi.New(name, token)
	result, err := client.Search(context.Background(), wigleapi.SearchParams{
		OnlyMine:       *onlyMine,
		BBox:           bounds,
		ResultsPerPage: *limit,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle search: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return 0
	}
	fmt.Printf("total: %d, returned: %d\n", result.TotalResults, len(result.Networks))
	for _, network := range result.Networks {
		fmt.Printf("%s  %-32s %8.5f,%8.5f qos=%d\n", network.NetID, network.SSID, network.Trilat, network.Trilong, network.QoS)
	}
	return 0
}

func cmdWiglePull(args []string) int {
	fs := flag.NewFlagSet("wigle pull", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	bboxText := fs.String("bbox", "", "minLon,minLat,maxLon,maxLat")
	onlyMine := fs.Bool("only-mine", true, "only networks first discovered by this account")
	maxNetworks := fs.Int("max-networks", 5000, "maximum network records")
	maxDetails := fs.Int("max-details", 200, "maximum per-BSSID detail requests")
	detailDelay := fs.Duration("detail-delay", 250*time.Millisecond, "delay between detail requests")
	retryDelay := fs.Duration("retry-delay", 20*time.Second, "delay after a rate-limit response")
	maxRetries := fs.Int("max-retries", 2, "rate-limit retries")
	output := fs.String("output", "", "raw dataset output path")
	timeout := fs.Duration("timeout", 30*time.Minute, "overall timeout")
	apiName := fs.String("api-name", "", "WiGLE API name")
	apiToken := fs.String("api-token", "", "WiGLE API token")
	jsonOut := fs.Bool("json", false, "print JSON summary")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *bboxText == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl wigle pull: --bbox is required")
		return 2
	}
	if *output == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl wigle pull: --output is required")
		return 2
	}
	bounds, err := atlas.ParseBBox(*bboxText)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle pull: %v\n", err)
		return 1
	}
	name, token := wigleCredentials()
	if *apiName != "" {
		name = *apiName
	}
	if *apiToken != "" {
		token = *apiToken
	}
	if name == "" || token == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl wigle pull: set WIGLE_API_NAME and WIGLE_API_TOKEN")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}
	dataset, err := wigleapi.Pull(ctx, wigleapi.New(name, token), wigleapi.PullOptions{
		BBox:        bounds,
		OnlyMine:    *onlyMine,
		MaxNetworks: *maxNetworks,
		MaxDetails:  *maxDetails,
		DetailDelay: *detailDelay,
		RetryDelay:  *retryDelay,
		MaxRetries:  *maxRetries,
		Logger:      log.New(os.Stderr, "wigle ", 0),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle pull: %v\n", err)
		return 1
	}
	if err := dataset.Save(*output); err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle pull: save: %v\n", err)
		return 1
	}
	summary := map[string]any{
		"output":     *output,
		"networks":   len(dataset.Networks),
		"details":    len(dataset.Details),
		"bbox":       dataset.BBox,
		"fetched_at": dataset.FetchedAt,
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
	} else {
		fmt.Printf("wrote %s: %d networks, %d detail records\n", *output, len(dataset.Networks), len(dataset.Details))
	}
	return 0
}

func cmdWigleSanitize(args []string) int {
	fs := flag.NewFlagSet("wigle sanitize", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "raw dataset JSON")
	output := fs.String("output", "", "fixture output directory")
	jsonOut := fs.Bool("json", false, "print JSON summary")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" || *output == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl wigle sanitize: --input and --output are required")
		return 2
	}
	dataset, err := wigleapi.Load(*input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle sanitize: %v\n", err)
		return 1
	}
	stats, err := dataset.Sanitize(*output)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle sanitize: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(stats)
	} else {
		fmt.Printf("wrote %s and %s: %d networks, %d observations\n", stats.NetworksPath, stats.ObsPath, stats.Networks, stats.Observations)
	}
	return 0
}

func cmdWigleSeed(args []string) int {
	fs := flag.NewFlagSet("wigle seed", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fixture := fs.String("fixture", "", "sanitized fixture directory")
	input := fs.String("input", "", "raw wifimapctl wigle pull dataset")
	dataRoot := fs.String("data", "", "wifimap data directory")
	jsonOut := fs.Bool("json", false, "print JSON summary")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *fixture == "" && *input == "" {
		fmt.Fprintln(os.Stderr, "wifimapctl wigle seed: --fixture or --input is required")
		return 2
	}
	var db *positioning.DB
	var err error
	if *input != "" {
		dataset, loadErr := wigleapi.Load(*input)
		if loadErr != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl wigle seed: %v\n", loadErr)
			return 1
		}
		db = dataset.PositioningDB()
	} else {
		db, err = positioning.LoadFixtureDir(*fixture)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimapctl wigle seed: %v\n", err)
			return 1
		}
	}
	root := store.New(*dataRoot).Root
	existing, loadErr := positioning.LoadDataDir(root)
	if loadErr != nil {
		existing = positioning.NewDB()
	}
	for _, network := range db.APs {
		existing.AddNetworks([]positioning.NetworkRecord{network})
	}
	for _, fingerprint := range db.Fingerprints {
		existing.AddFingerprint(fingerprint)
	}
	db = existing
	if err := positioning.WriteDataDir(root, db); err != nil {
		fmt.Fprintf(os.Stderr, "wifimapctl wigle seed: %v\n", err)
		return 1
	}
	summary := map[string]any{
		"data":          root,
		"access_points": len(db.APs),
		"fingerprints":  len(db.Fingerprints),
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
	} else {
		fmt.Printf("seeded %s: %d APs, %d fingerprints\n", root, len(db.APs), len(db.Fingerprints))
	}
	return 0
}

func parseZoomRange(value string) (int, int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, 0, fmt.Errorf("empty zoom range")
	}
	parts := strings.SplitN(value, "-", 2)
	minZoom, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid zoom %q", value)
	}
	maxZoom := minZoom
	if len(parts) == 2 {
		maxZoom, err = strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			return 0, 0, fmt.Errorf("invalid zoom %q", value)
		}
	}
	if minZoom < 0 || maxZoom < minZoom || maxZoom > 22 {
		return 0, 0, fmt.Errorf("invalid zoom range %q", value)
	}
	return minZoom, maxZoom, nil
}

func parseWithPositional(fs *flag.FlagSet, args []string) error {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				continue
			}
			flagValue := fs.Lookup(name)
			if flagValue == nil {
				continue
			}
			if boolFlag, ok := flagValue.Value.(interface{ IsBoolFlag() bool }); ok && boolFlag.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positional = append(positional, arg)
		}
	}
	return fs.Parse(append(flags, positional...))
}

func commandText(name string, args ...string) string {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out))
	}
	return strings.TrimSpace(string(out))
}

func parseSince(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("expected RFC3339 or YYYY-MM-DD")
}

func splitList(value string) []string {
	var result []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

func indent(value string) string {
	if value == "" {
		return ""
	}
	lines := strings.Split(value, "\n")
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return strings.Join(lines, "\n")
}

func hostname() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}
