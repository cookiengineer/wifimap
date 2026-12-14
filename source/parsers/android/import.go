// Package androidimport imports the append-only JSONL stream produced by the
// Wi-Fi Map Android app into a normal wifimap session.
package androidimport

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"wifimap/model"
	"wifimap/store"
)

// Summary describes what an Android JSONL import did.
type Summary struct {
	File          string            `json:"file,omitempty"`
	Session       string            `json:"session,omitempty"`
	Schema        string            `json:"schema,omitempty"`
	StartedAt     string            `json:"started_at,omitempty"`
	EndedAt       string            `json:"ended_at,omitempty"`
	Status        string            `json:"status,omitempty"`
	App           string            `json:"app,omitempty"`
	Device        map[string]string `json:"device,omitempty"`
	GPSRecords    int64             `json:"gps_records"`
	ScanRecords   int64             `json:"scan_records"`
	APRecords     int64             `json:"ap_records"`
	CellRecords   int64             `json:"cell_records"`
	ClientRecords int64             `json:"client_records"`
	SkippedLines  int64             `json:"skipped_lines"`
	Warnings      []string          `json:"warnings,omitempty"`
}

type recordHeader struct {
	V             int               `json:"v"`
	Kind          string            `json:"kind"`
	Schema        string            `json:"schema,omitempty"`
	Session       string            `json:"session,omitempty"`
	StartedAt     string            `json:"started_at,omitempty"`
	EndedAt       string            `json:"ts,omitempty"`
	Status        string            `json:"status,omitempty"`
	App           string            `json:"app,omitempty"`
	Device        map[string]string `json:"device,omitempty"`
	Settings      json.RawMessage   `json:"settings,omitempty"`
	GPSRecords    int64             `json:"gps_records,omitempty"`
	ScanRecords   int64             `json:"scan_records,omitempty"`
	APRecords     int64             `json:"ap_records,omitempty"`
	CellRecords   int64             `json:"cell_records,omitempty"`
	ClientRecords int64             `json:"client_records,omitempty"`
}

// ImportJSONL streams an Android session JSONL file into writer. When writer
// is nil the records are parsed and summarised but not persisted.
func ImportJSONL(ctx context.Context, path string, writer *store.SessionWriter) (Summary, error) {
	summary := Summary{File: path, Session: strings.TrimSuffix(filepath.Base(path), ".jsonl")}
	file, err := os.Open(path)
	if err != nil {
		return summary, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	line := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		line++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var header recordHeader
		if err := json.Unmarshal([]byte(raw), &header); err != nil {
			summary.SkippedLines++
			addWarning(&summary, fmt.Sprintf("line %d: invalid JSON: %v", line, err))
			continue
		}
		switch header.Kind {
		case "session":
			if header.Schema != "" {
				summary.Schema = header.Schema
			}
			if header.Session != "" {
				summary.Session = header.Session
			}
			summary.StartedAt = header.StartedAt
			summary.App = header.App
			if len(header.Device) > 0 {
				summary.Device = header.Device
			}
		case "gps":
			var fix model.GPSFix
			if err := json.Unmarshal([]byte(raw), &fix); err != nil {
				summary.SkippedLines++
				addWarning(&summary, fmt.Sprintf("line %d: invalid GPS record: %v", line, err))
				continue
			}
			if writer != nil {
				if err := writer.AppendGPS(fix); err != nil {
					return summary, err
				}
			}
			summary.GPSRecords++
		case "scan":
			var batch model.ScanBatch
			if err := json.Unmarshal([]byte(raw), &batch); err != nil {
				summary.SkippedLines++
				addWarning(&summary, fmt.Sprintf("line %d: invalid scan record: %v", line, err))
				continue
			}
			if batch.V == 0 {
				batch.V = model.Version
			}
			if batch.Origin == "" {
				batch.Origin = model.OriginAndroid
			}
			if writer != nil {
				if err := writer.AppendScan(batch); err != nil {
					return summary, err
				}
			}
			summary.ScanRecords++
			summary.APRecords += int64(len(batch.APs))
			summary.CellRecords += int64(len(batch.Cells))
			summary.ClientRecords += int64(len(batch.Clients))
		case "session_end":
			summary.EndedAt = header.EndedAt
			summary.Status = header.Status
			if header.GPSRecords > 0 {
				summary.GPSRecords = header.GPSRecords
			}
			if header.ScanRecords > 0 {
				summary.ScanRecords = header.ScanRecords
			}
			if header.APRecords > 0 {
				summary.APRecords = header.APRecords
			}
			if header.CellRecords > 0 {
				summary.CellRecords = header.CellRecords
			}
			if header.ClientRecords > 0 {
				summary.ClientRecords = header.ClientRecords
			}
		default:
			summary.SkippedLines++
			if header.Kind == "" {
				addWarning(&summary, fmt.Sprintf("line %d: record has no kind", line))
			} else {
				addWarning(&summary, fmt.Sprintf("line %d: unknown record kind %q", line, header.Kind))
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return summary, err
	}
	if summary.Status == "" {
		summary.Status = "incomplete"
	}
	return summary, nil
}

func addWarning(summary *Summary, warning string) {
	if len(summary.Warnings) >= 50 {
		return
	}
	summary.Warnings = append(summary.Warnings, warning)
}
