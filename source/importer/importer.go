// Package importer imports Android JSONL sessions and WiGLE CSV exports,
// including files stored inside zip archives, and finalizes them into normal
// wifimap sessions with aggregates and local fingerprints.
package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"wifimap/aggregate"
	"wifimap/model"
	androidimport "wifimap/parsers/android"
	"wifimap/parsers/wigle"
	"wifimap/positioning"
	"wifimap/store"
)

// DefaultCSVTypes includes Wi-Fi and all supported cell radio types so an
// Android WiGLE CSV export imports both Wi-Fi and cell observations.
var DefaultCSVTypes = []string{"WIFI", "GSM", "WCDMA", "LTE", "CDMA", "NR"}

// Options controls an import run.
type Options struct {
	DataRoot   string
	CSVTypes   []string
	Since      *time.Time
	DryRun     bool
	NamePrefix string
}

// Result describes one imported file or archive entry.
type Result struct {
	File               string   `json:"file"`
	Entry              string   `json:"entry,omitempty"`
	Format             string   `json:"format,omitempty"`
	SessionID          string   `json:"session_id,omitempty"`
	SessionDir         string   `json:"session_dir,omitempty"`
	WiFiObservations   int64    `json:"wifi_observations,omitempty"`
	WiFiAccessPoints   int64    `json:"wifi_access_points,omitempty"`
	CellObservations   int64    `json:"cell_observations,omitempty"`
	CellTowers         int64    `json:"cell_towers,omitempty"`
	ClientObservations int64    `json:"client_observations,omitempty"`
	ClientStations     int64    `json:"client_stations,omitempty"`
	GPSRecords         int64    `json:"gps_records,omitempty"`
	Fingerprints       int64    `json:"fingerprints,omitempty"`
	Skipped            int64    `json:"skipped,omitempty"`
	SkippedReason      string   `json:"skipped_reason,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
	Error              string   `json:"error,omitempty"`
}

// Import auto-detects a .zip, .jsonl, or .csv input and imports it. A zip
// archive may produce multiple results. Per-entry failures are reported in
// Result.Error; the returned error is only for archive or format detection
// failures.
func Import(ctx context.Context, path string, opts Options) ([]Result, error) {
	format, err := detectFormat(path)
	if err != nil {
		return nil, err
	}
	switch format {
	case "zip":
		return importZip(ctx, path, opts)
	case "jsonl":
		return []Result{importAndroid(ctx, path, "", opts)}, nil
	case "csv":
		return []Result{importCSV(ctx, path, "", opts)}, nil
	default:
		return nil, fmt.Errorf("unsupported import format %q", format)
	}
}

func importZip(ctx context.Context, path string, opts Options) ([]Result, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	type archiveEntry struct {
		file *zip.File
		kind string
		stem string
	}
	var entries []archiveEntry
	jsonlStems := map[string]bool{}
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(file.Name)
		if strings.HasPrefix(file.Name, "__MACOSX/") || strings.HasPrefix(base, ".") {
			continue
		}
		kind := formatForExtension(base)
		if kind != "jsonl" && kind != "csv" {
			continue
		}
		stem := strings.TrimSuffix(strings.ToLower(base), strings.ToLower(filepath.Ext(base)))
		if kind == "jsonl" {
			jsonlStems[stem] = true
		}
		entries = append(entries, archiveEntry{file: file, kind: kind, stem: stem})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no .jsonl or .csv files found in %s", path)
	}

	tempDir, err := os.MkdirTemp("", "wifimap-import-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)

	var results []Result
	for index, entry := range entries {
		if err := ctx.Err(); err != nil {
			results = append(results, Result{File: path, Entry: entry.file.Name, Error: err.Error()})
			break
		}
		if entry.kind == "csv" && jsonlStems[entry.stem] {
			results = append(results, Result{
				File:          path,
				Entry:         entry.file.Name,
				Format:        "wigle-csv",
				SkippedReason: "matching JSONL imported instead",
			})
			continue
		}
		extracted := filepath.Join(tempDir, fmt.Sprintf("%03d-%s", index, filepath.Base(entry.file.Name)))
		if err := extractEntry(entry.file, extracted); err != nil {
			results = append(results, Result{
				File:  path,
				Entry: entry.file.Name,
				Error: "extract: " + err.Error(),
			})
			continue
		}
		var result Result
		if entry.kind == "jsonl" {
			result = importAndroid(ctx, extracted, entry.file.Name, opts)
		} else {
			result = importCSV(ctx, extracted, entry.file.Name, opts)
		}
		result.File = path
		result.Entry = entry.file.Name
		results = append(results, result)
	}
	return results, nil
}

func extractEntry(file *zip.File, destination string) error {
	source, err := file.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, source); err != nil {
		_ = output.Close()
		return err
	}
	return output.Close()
}

func importAndroid(ctx context.Context, path, entry string, opts Options) Result {
	result := Result{File: path, Entry: entry, Format: "android-jsonl"}
	sourceName := path
	if entry != "" {
		sourceName = entry
	}
	if opts.DryRun {
		summary, err := androidimport.ImportJSONL(ctx, path, nil)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		applyAndroidSummary(&result, summary)
		return result
	}

	sessionName := opts.NamePrefix
	if sessionName == "" {
		sessionName = "android import " + filepath.Base(path)
	}
	writer, err := store.New(opts.DataRoot).NewSession(store.NewSessionOptions{
		Name:   sessionName,
		Source: model.OriginAndroid,
		Device: deviceInfo("android-jsonl"),
	})
	if err != nil {
		result.Error = "create session: " + err.Error()
		return result
	}
	summary, importErr := androidimport.ImportJSONL(ctx, path, writer)
	if importErr != nil {
		_ = writer.Abort()
		result.Error = importErr.Error()
		return result
	}
	applyAndroidSummary(&result, summary)
	if err := writer.UpdateMeta(func(meta *model.Session) {
		if len(summary.Device) > 0 {
			meta.Device = summary.Device
		}
		if summary.StartedAt != "" {
			meta.StartedAt = summary.StartedAt
		}
		if summary.Session != "" && opts.NamePrefix == "" {
			meta.Name = summary.Session
		}
		meta.Notes = "imported from " + sourceName
	}); err != nil {
		_ = writer.Abort()
		result.Error = "update session: " + err.Error()
		return result
	}
	if err := ctx.Err(); err != nil {
		_ = writer.Abort()
		result.Error = err.Error()
		return result
	}
	if err := writer.Close(); err != nil {
		result.Error = "close session: " + err.Error()
		return result
	}
	result.SessionID = writer.ID()
	result.SessionDir = writer.Dir()
	if summary.EndedAt != "" {
		_ = store.UpdateSessionMeta(writer.Dir(), func(meta *model.Session) {
			meta.EndedAt = summary.EndedAt
			if summary.Status != "" && summary.Status != "complete" {
				meta.Status = "incomplete"
			}
		})
	}
	finalize(ctx, opts.DataRoot, writer.Dir(), &result)
	return result
}

func applyAndroidSummary(result *Result, summary androidimport.Summary) {
	result.WiFiObservations = summary.APRecords
	result.CellObservations = summary.CellRecords
	result.ClientObservations = summary.ClientRecords
	result.GPSRecords = summary.GPSRecords
	result.Skipped = summary.SkippedLines
	result.Warnings = summary.Warnings
}

func importCSV(ctx context.Context, path, entry string, opts Options) Result {
	result := Result{File: path, Entry: entry, Format: "wigle-csv"}
	sourceName := path
	if entry != "" {
		sourceName = entry
	}
	types := opts.CSVTypes
	if len(types) == 0 {
		types = DefaultCSVTypes
	}
	importOptions := wigle.ImportOptions{Types: types, Since: opts.Since, DryRun: opts.DryRun}
	if opts.DryRun {
		summary, err := wigle.ImportCSV(ctx, path, nil, importOptions)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		applyCSVSummary(&result, summary)
		return result
	}

	sessionName := opts.NamePrefix
	if sessionName == "" {
		sessionName = "wigle import " + filepath.Base(path)
	}
	writer, err := store.New(opts.DataRoot).NewSession(store.NewSessionOptions{
		Name:   sessionName,
		Source: model.OriginWigle,
		Device: deviceInfo("wigle-csv"),
		Wigle:  &model.WigleProvenance{File: sourceName},
	})
	if err != nil {
		result.Error = "create session: " + err.Error()
		return result
	}
	summary, importErr := wigle.ImportCSV(ctx, path, writer, importOptions)
	if importErr != nil {
		_ = writer.Abort()
		result.Error = importErr.Error()
		return result
	}
	applyCSVSummary(&result, summary)
	_ = writer.SetWigle(&model.WigleProvenance{
		Format:       summary.Format.Version,
		Preheader:    summary.Format.Preheader,
		File:         sourceName,
		ImportedRows: summary.Imported,
		SkippedRows:  summary.SkippedType + summary.Invalid,
	})
	if err := ctx.Err(); err != nil {
		_ = writer.Abort()
		result.Error = err.Error()
		return result
	}
	if err := writer.Close(); err != nil {
		result.Error = "close session: " + err.Error()
		return result
	}
	result.SessionID = writer.ID()
	result.SessionDir = writer.Dir()
	finalize(ctx, opts.DataRoot, writer.Dir(), &result)
	return result
}

func applyCSVSummary(result *Result, summary wigle.Summary) {
	for rowType, count := range summary.Types {
		if strings.EqualFold(strings.TrimSpace(rowType), "WIFI") {
			result.WiFiObservations += count
			continue
		}
		if isCellType(rowType) {
			result.CellObservations += count
		}
	}
	result.Skipped = summary.SkippedType + summary.Invalid
	result.Warnings = summary.Warnings
}

func finalize(ctx context.Context, dataRoot, sessionDir string, result *Result) {
	if err := ctx.Err(); err != nil {
		result.Error = err.Error()
		return
	}
	aggregated, _, err := aggregate.WriteSession(sessionDir)
	if err != nil {
		result.Error = "aggregate session: " + err.Error()
		return
	}
	result.WiFiAccessPoints = int64(len(aggregated.APs))
	result.CellTowers = int64(len(aggregated.Cells))
	result.ClientStations = int64(len(aggregated.Clients))
	count, err := positioning.AddSessionFingerprints(store.New(dataRoot).Root, sessionDir)
	if err != nil {
		result.Error = "add fingerprints: " + err.Error()
		return
	}
	result.Fingerprints = int64(count)
}

func detectFormat(path string) (string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".zip":
		return "zip", nil
	case ".jsonl":
		return "jsonl", nil
	case ".csv":
		return "csv", nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	header := make([]byte, 4096)
	read, err := file.Read(header)
	if err != nil && err != io.EOF {
		return "", err
	}
	header = header[:read]
	if bytes.HasPrefix(header, []byte{'P', 'K', 3, 4}) {
		return "zip", nil
	}
	trimmed := bytes.TrimSpace(header)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		return "jsonl", nil
	}
	lower := strings.ToLower(string(trimmed))
	if strings.HasPrefix(lower, "wiglewifi") || strings.HasPrefix(lower, "mac,ssid") || strings.Contains(lower, "\nmac,ssid") {
		return "csv", nil
	}
	return "", fmt.Errorf("unsupported import format for %s", path)
}

func formatForExtension(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".zip":
		return "zip"
	case ".jsonl":
		return "jsonl"
	case ".csv":
		return "csv"
	default:
		return ""
	}
}

func isCellType(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "GSM", "WCDMA", "LTE", "CDMA", "NR":
		return true
	default:
		return false
	}
}

func deviceInfo(source string) map[string]string {
	hostname, _ := os.Hostname()
	return map[string]string{
		"source":   source,
		"hostname": hostname,
		"os":       runtime.GOOS,
	}
}
