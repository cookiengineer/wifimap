// Command wifimap-import converts WiGLE KML, CSV, API JSON, and wifimap
// sessions into wifimap's local positioning database or committed fixtures.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wifimap/model"
	androidimport "wifimap/parsers/android"
	"wifimap/parsers/wigle"
	"wifimap/positioning"
	"wifimap/store"
	"wifimap/wigleapi"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "kml":
		return cmdKML(args[1:])
	case "csv":
		return cmdCSV(args[1:])
	case "apijson":
		return cmdAPIJSON(args[1:])
	case "android":
		return cmdAndroid(args[1:])
	case "session":
		return cmdSession(args[1:])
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
	fmt.Fprint(os.Stderr, `wifimap-import - import WiGLE and wifimap data

Usage:
  wifimap-import kml --input DIR [--output DIR] [--data DIR] [options]
  wifimap-import csv --input FILE|DIR [--data DIR] [options]
  wifimap-import apijson --input FILE [--data DIR] [options]
  wifimap-import android --input FILE|DIR [--data DIR] [options]
  wifimap-import session --input SESSION_DIR [--data DIR] [options]

KML options:
  --area-map FILE       explicit area assignment map
  --sanitize            write deterministic pseudonyms to --output
  --include-outliers    keep auto-classified single-file areas
  --min-files N         minimum source files for an auto-classified area (default 2)
  --min-observations N  minimum observations for an auto-classified area (default 50)
  --min-match-aps N     minimum BSSIDs per reconstructed fingerprint (default 3)

Common options:
  --data DIR            wifimap data root (default: $XDG_DATA_HOME/wifimap)
  --json                print a JSON report

Examples:
  wifimap-import kml --input testdata/wigle/raw \
    --output testdata/wigle/kml \
    --area-map testdata/wigle/kml/areas.json --sanitize

  wifimap-import kml --input testdata/wigle/raw --data ~/.local/share/wifimap

  wifimap-import csv --input WigleWifi.csv --data ~/.local/share/wifimap

  wifimap-import apijson --input wigle-raw.json --data ~/.local/share/wifimap

  wifimap-import android --input "2026-12-08 07-50-03.jsonl" \
    --data ~/.local/share/wifimap

  wifimap-import session --input ~/.local/share/wifimap/sessions/<id> \
    --data ~/.local/share/wifimap
`)
}

type kmlReport struct {
	Index             *wigle.KMLIndex           `json:"index"`
	Output            string                    `json:"output,omitempty"`
	Data              string                    `json:"data,omitempty"`
	Seeded            *positioning.MergeSummary `json:"seeded,omitempty"`
	TotalAPs          int                       `json:"total_aps,omitempty"`
	TotalFingerprints int                       `json:"total_fingerprints,omitempty"`
}

func cmdKML(args []string) int {
	fs := flag.NewFlagSet("kml", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "directory containing .kml files")
	output := fs.String("output", "", "fixture output directory")
	dataRoot := fs.String("data", "", "wifimap data directory")
	areaMapPath := fs.String("area-map", "", "explicit area map JSON")
	sanitize := fs.Bool("sanitize", false, "pseudonymize BSSIDs and SSIDs")
	includeOutliers := fs.Bool("include-outliers", false, "keep auto-classified single-file areas")
	minFiles := fs.Int("min-files", 2, "minimum source files for an auto-classified area")
	minObservations := fs.Int("min-observations", 50, "minimum observations for an auto-classified area")
	minMatchAPs := fs.Int("min-match-aps", 3, "minimum BSSIDs per reconstructed fingerprint")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" || (*output == "" && *dataRoot == "") {
		fmt.Fprintln(os.Stderr, "wifimap-import kml: --input and at least one of --output/--data are required")
		return 2
	}
	if *output != "" && !*sanitize {
		fmt.Fprintln(os.Stderr, "wifimap-import kml: warning: writing fixtures without --sanitize exposes real BSSIDs")
	}

	var areaMap *wigle.KMLAreaMap
	if *areaMapPath != "" {
		loaded, err := wigle.LoadKMLAreaMap(*areaMapPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap-import kml: %v\n", err)
			return 1
		}
		areaMap = loaded
	}

	result, err := wigle.ImportKML(wigle.KMLImportOptions{
		InputDir:        *input,
		AreaMap:         areaMap,
		Sanitize:        *sanitize,
		IncludeOutliers: *includeOutliers,
		MinFiles:        *minFiles,
		MinObservations: *minObservations,
		MinMatchAPs:     *minMatchAPs,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import kml: %v\n", err)
		return 1
	}

	report := kmlReport{Output: *output, Data: *dataRoot}
	if *output != "" {
		index, err := wigle.WriteKMLAreas(*output, result)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap-import kml: write fixtures: %v\n", err)
			return 1
		}
		report.Index = index
	} else {
		report.Index = &result.Index
	}

	if *dataRoot != "" {
		db, summary, err := wigle.SeedKMLAreas(*dataRoot, result.Areas)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap-import kml: seed data: %v\n", err)
			return 1
		}
		report.Seeded = &summary
		report.TotalAPs = len(db.APs)
		report.TotalFingerprints = len(db.Fingerprints)
	}

	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(report)
		return 0
	}
	for _, area := range result.Areas {
		fmt.Printf("%s: %d files, %d observations, %d networks, %d fingerprints\n",
			area.Area, len(area.SourceFiles), len(area.Observations), len(area.Networks), len(area.Fingerprints))
	}
	for _, skipped := range result.Skipped {
		fmt.Printf("skipped %s: %s (%d files, %d observations)\n",
			skipped.Area, skipped.Reason, skipped.Files, skipped.Observations)
	}
	if *output != "" {
		fmt.Printf("wrote %s\n", filepath.Join(*output, "index.json"))
	}
	if report.Seeded != nil {
		fmt.Printf("seeded %s: +%d APs, +%d fingerprints (%d APs, %d fingerprints total)\n",
			*dataRoot, report.Seeded.AccessPoints, report.Seeded.Fingerprints, report.TotalAPs, report.TotalFingerprints)
	}
	return 0
}

func cmdAndroid(args []string) int {
	fs := flag.NewFlagSet("android", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "Android session .jsonl file or directory")
	dataRoot := fs.String("data", "", "wifimap data directory")
	name := fs.String("name", "", "session name prefix")
	dryRun := fs.Bool("dry-run", false, "parse without creating sessions")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" {
		fmt.Fprintln(os.Stderr, "wifimap-import android: --input is required")
		return 2
	}
	paths, err := androidFiles(*input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import android: %v\n", err)
		return 1
	}
	if len(paths) == 0 {
		fmt.Fprintf(os.Stderr, "wifimap-import android: no .jsonl files found in %s\n", *input)
		return 1
	}
	st := store.New(*dataRoot)
	var reports []androidReport
	for _, path := range paths {
		report := androidReport{File: path}
		var writer *store.SessionWriter
		if !*dryRun {
			sessionName := *name
			if sessionName == "" {
				sessionName = "android import " + filepath.Base(path)
			}
			writer, err = st.NewSession(store.NewSessionOptions{
				Name:   sessionName,
				Source: model.OriginAndroid,
				Device: map[string]string{
					"source": "android-jsonl",
				},
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "wifimap-import android: create session: %v\n", err)
				return 1
			}
		}
		summary, importErr := androidimport.ImportJSONL(context.Background(), path, writer)
		if importErr != nil {
			if writer != nil {
				_ = writer.Abort()
			}
			fmt.Fprintf(os.Stderr, "wifimap-import android: %s: %v\n", path, importErr)
			return 1
		}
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
				fmt.Fprintf(os.Stderr, "wifimap-import android: close session: %v\n", err)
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
			report.SessionID = writer.ID()
			report.SessionDir = writer.Dir()
		}
		report.Summary = summary
		reports = append(reports, report)
		if !*jsonOut {
			fmt.Printf("%s: gps=%d scans=%d aps=%d cells=%d skipped=%d",
				filepath.Base(path), summary.GPSRecords, summary.ScanRecords, summary.APRecords, summary.CellRecords, summary.SkippedLines)
			if report.SessionID != "" {
				fmt.Printf(" session=%s", report.SessionID)
			}
			fmt.Println()
			for _, warning := range summary.Warnings {
				fmt.Fprintf(os.Stderr, "warning: %s\n", warning)
			}
		}
	}
	if *jsonOut {
		if len(reports) == 1 {
			_ = json.NewEncoder(os.Stdout).Encode(reports[0])
		} else {
			_ = json.NewEncoder(os.Stdout).Encode(reports)
		}
	}
	return 0
}

type androidReport struct {
	File       string                `json:"file"`
	SessionID  string                `json:"session_id,omitempty"`
	SessionDir string                `json:"session_dir,omitempty"`
	Summary    androidimport.Summary `json:"summary"`
}

func androidFiles(input string) ([]string, error) {
	info, err := os.Stat(input)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{input}, nil
	}
	paths, err := filepath.Glob(filepath.Join(input, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	return paths, nil
}

func cmdCSV(args []string) int {
	fs := flag.NewFlagSet("csv", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "WiGLE CSV file or directory")
	dataRoot := fs.String("data", "", "wifimap data directory")
	types := fs.String("types", "WIFI", "comma-separated observation types")
	since := fs.String("since", "", "ignore observations before this RFC3339 date or YYYY-MM-DD")
	name := fs.String("name", "", "session name prefix")
	dryRun := fs.Bool("dry-run", false, "parse without creating sessions")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" {
		fmt.Fprintln(os.Stderr, "wifimap-import csv: --input is required")
		return 2
	}
	var sinceTime *time.Time
	if *since != "" {
		parsed, err := parseSince(*since)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap-import csv: invalid --since: %v\n", err)
			return 2
		}
		sinceTime = &parsed
	}
	paths, err := csvFiles(*input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import csv: %v\n", err)
		return 1
	}
	if len(paths) == 0 {
		fmt.Fprintf(os.Stderr, "wifimap-import csv: no CSV files found in %s\n", *input)
		return 1
	}
	root := store.New(*dataRoot).Root
	options := wigle.ImportOptions{Types: splitList(*types), Since: sinceTime, DryRun: *dryRun}
	var summaries []wigle.Summary
	for _, path := range paths {
		summary, sessionDir, err := importCSVFile(context.Background(), path, root, *name, options)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap-import csv: %s: %v\n", path, err)
			return 1
		}
		summary.File = path
		summaries = append(summaries, summary)
		if !*jsonOut {
			fmt.Printf("%s: rows=%d imported=%d skipped_type=%d invalid=%d", filepath.Base(path), summary.Rows, summary.Imported, summary.SkippedType, summary.Invalid)
			if sessionDir != "" {
				fmt.Printf(" session=%s", sessionDir)
			}
			fmt.Println()
		}
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"data":      root,
			"dry_run":   *dryRun,
			"summaries": summaries,
		})
	}
	return 0
}

func importCSVFile(ctx context.Context, path, root, namePrefix string, options wigle.ImportOptions) (wigle.Summary, string, error) {
	if options.DryRun {
		summary, err := wigle.ImportCSV(ctx, path, nil, options)
		return summary, "", err
	}
	sessionName := namePrefix
	if sessionName == "" {
		sessionName = "wigle import " + filepath.Base(path)
	}
	st := store.New(root)
	writer, err := st.NewSession(store.NewSessionOptions{
		Name:   sessionName,
		Source: "wigle-csv",
	})
	if err != nil {
		return wigle.Summary{}, "", err
	}
	summary, err := wigle.ImportCSV(ctx, path, writer, options)
	if err != nil {
		_ = writer.Abort()
		return summary, "", err
	}
	provenance := &model.WigleProvenance{
		Format:       summary.Format.Version,
		Preheader:    summary.Format.Preheader,
		File:         path,
		ImportedRows: summary.Imported,
		SkippedRows:  summary.SkippedType + summary.Invalid,
	}
	_ = writer.SetWigle(provenance)
	if err := writer.Close(); err != nil {
		return summary, "", err
	}
	return summary, writer.Dir(), nil
}

func cmdAPIJSON(args []string) int {
	fs := flag.NewFlagSet("apijson", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "raw WiGLE API dataset JSON")
	dataRoot := fs.String("data", "", "wifimap data directory")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" {
		fmt.Fprintln(os.Stderr, "wifimap-import apijson: --input is required")
		return 2
	}
	dataset, err := wigleapi.Load(*input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import apijson: %v\n", err)
		return 1
	}
	root := store.New(*dataRoot).Root
	incoming := dataset.PositioningDB()
	db, summary, err := positioning.MergeDataDir(root, incoming)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import apijson: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"data":               root,
			"seeded":             summary,
			"total_aps":          len(db.APs),
			"total_fingerprints": len(db.Fingerprints),
		})
		return 0
	}
	fmt.Printf("seeded %s: +%d APs, +%d fingerprints (%d APs, %d fingerprints total)\n",
		root, summary.AccessPoints, summary.Fingerprints, len(db.APs), len(db.Fingerprints))
	return 0
}

func cmdSession(args []string) int {
	fs := flag.NewFlagSet("session", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	input := fs.String("input", "", "wifimap session directory")
	dataRoot := fs.String("data", "", "wifimap data directory")
	jsonOut := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *input == "" {
		fmt.Fprintln(os.Stderr, "wifimap-import session: --input is required")
		return 2
	}
	fingerprints, err := positioning.SessionFingerprints(*input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import session: %v\n", err)
		return 1
	}
	incoming := positioning.NewDB()
	for _, fingerprint := range fingerprints {
		incoming.AddFingerprint(fingerprint)
	}
	root := store.New(*dataRoot).Root
	db, summary, err := positioning.MergeDataDir(root, incoming)
	if err != nil {
		fmt.Fprintf(os.Stderr, "wifimap-import session: %v\n", err)
		return 1
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"data":               root,
			"session":            *input,
			"seeded":             summary,
			"total_aps":          len(db.APs),
			"total_fingerprints": len(db.Fingerprints),
		})
		return 0
	}
	fmt.Printf("imported %d session fingerprints from %s; +%d APs, +%d fingerprints (%d APs, %d fingerprints total)\n",
		len(fingerprints), *input, summary.AccessPoints, summary.Fingerprints, len(db.APs), len(db.Fingerprints))
	return 0
}

func csvFiles(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{root}, nil
	}
	var paths []string
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(path), ".csv") {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

func parseSince(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%q", value)
}

func splitList(value string) []string {
	var result []string
	for _, field := range strings.Split(value, ",") {
		field = strings.TrimSpace(field)
		if field != "" {
			result = append(result, field)
		}
	}
	return result
}
