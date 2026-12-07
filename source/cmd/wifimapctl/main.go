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
	"wifimap/location"
	"wifimap/model"
	"wifimap/parsers/wigle"
	"wifimap/sampler"
	"wifimap/scanner"
	"wifimap/scanner/kismet"
	"wifimap/store"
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
  wifimapctl sessions list [--json]
  wifimapctl aggregate [session-id|session-dir] [--json]
  wifimapctl atlas info <file.pmtiles> [--json]
  wifimapctl atlas plan --bbox minLon,minLat,maxLon,maxLat --zoom 6-15
  wifimapctl atlas fetch --input <url|file> --output <file.pmtiles> --bbox ... --zoom 6-15
  wifimapctl atlas serve <file.pmtiles> [--addr 127.0.0.1:0]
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
	gpsName := fs.String("gps", "none", "GPS provider: none, mock, gpsd")
	gpsAddr := fs.String("gps-addr", "127.0.0.1:2947", "gpsd address")
	lat := fs.Float64("lat", 0, "mock latitude")
	lon := fs.Float64("lon", 0, "mock longitude")
	accuracy := fs.Float64("accuracy", 5, "mock/GPS accuracy in metres")
	step := fs.Float64("step", 0, "mock movement per fix in metres")
	interval := fs.Duration("interval", 3*time.Second, "scan interval")
	duration := fs.Duration("duration", 0, "stop after this duration (0 = until signal)")
	once := fs.Bool("once", false, "perform exactly one scan")
	dataRoot := fs.String("data", "", "data directory (default: XDG data dir)")
	name := fs.String("name", "", "session name")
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

	loc, err := location.New(*gpsName, location.Options{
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
	hostname, _ := os.Hostname()
	sessionName := *name
	if sessionName == "" {
		sessionName = "scan " + time.Now().UTC().Format("2006-01-02 15:04:05")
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

	summary := struct {
		SessionID  string        `json:"session_id"`
		SessionDir string        `json:"session_dir"`
		Backend    string        `json:"backend"`
		GPS        string        `json:"gps"`
		Interface  string        `json:"interface,omitempty"`
		Stats      sampler.Stats `json:"stats"`
	}{
		SessionID:  writer.ID(),
		SessionDir: writer.Dir(),
		Backend:    backend.Name(),
		GPS:        loc.Name(),
		Interface:  *iface,
		Stats:      stats,
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
	} else {
		fmt.Printf("session: %s\n", summary.SessionID)
		fmt.Printf("directory: %s\n", summary.SessionDir)
		fmt.Printf("scans: %d, observations: %d, fixes: %d\n", stats.Scans, stats.Observations, stats.Fixes)
	}
	if *requireAPs && stats.Observations == 0 {
		fmt.Fprintln(os.Stderr, "wifimapctl scan: no access points were observed")
		return 2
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
	if len(args) == 0 || args[0] != "wigle" {
		fmt.Fprintln(os.Stderr, "usage: wifimapctl import wigle <file.csv> [options]")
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
		fmt.Fprintln(os.Stderr, "usage: wifimapctl import wigle <file.csv> [options]")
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
	fmt.Printf("wrote %s (%d access points)\n", path, len(result.APs))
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
