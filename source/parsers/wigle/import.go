package wigle

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"wifimap/geo"
	"wifimap/model"
	"wifimap/store"
)

// ImportOptions controls the CSV import.
type ImportOptions struct {
	Types  []string
	Since  *time.Time
	DryRun bool
}

// Summary describes what an import did.
type Summary struct {
	File        string           `json:"file,omitempty"`
	Format      Format           `json:"format"`
	Rows        int64            `json:"rows"`
	Imported    int64            `json:"imported"`
	SkippedType int64            `json:"skipped_type"`
	Invalid     int64            `json:"invalid"`
	NoLocation  int64            `json:"no_location"`
	NoTime      int64            `json:"no_time"`
	Types       map[string]int64 `json:"types,omitempty"`
	FirstSeen   string           `json:"first_seen,omitempty"`
	LastSeen    string           `json:"last_seen,omitempty"`
	Bounds      *geo.Bounds      `json:"bounds,omitempty"`
	Warnings    []string         `json:"warnings,omitempty"`
}

// ImportCSV streams a WiGLE CSV file into a session. If writer is nil or
// opts.DryRun is true, the file is parsed and summarised but nothing is
// written.
func ImportCSV(ctx context.Context, path string, writer *store.SessionWriter, opts ImportOptions) (Summary, error) {
	summary := Summary{File: path, Types: map[string]int64{}}
	file, err := os.Open(path)
	if err != nil {
		return summary, err
	}
	defer file.Close()

	reader, err := NewReader(file)
	if err != nil {
		return summary, err
	}
	summary.Format = reader.Format()

	allowed := make(map[string]bool)
	for _, value := range opts.Types {
		value = strings.ToUpper(strings.TrimSpace(value))
		if value != "" {
			allowed[value] = true
		}
	}
	if len(allowed) == 0 {
		allowed["WIFI"] = true
	}

	var first, last time.Time
	var bounds geo.Bounds
	haveBounds := false

	for {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return summary, fmt.Errorf("wigle: line %d: %w", reader.Line(), err)
		}
		summary.Rows++
		rowType := row.Type
		if rowType == "" {
			rowType = "WIFI"
		}
		summary.Types[rowType]++
		if !allowed[rowType] {
			summary.SkippedType++
			continue
		}
		if opts.Since != nil && (!row.TimeValid || row.FirstSeen.Before(*opts.Since)) {
			continue
		}
		if row.MAC == "" {
			summary.Invalid++
			continue
		}
		isCell := isCellType(rowType)
		if rowType == "WIFI" {
			if _, ok := normalizeMAC(row.MAC); !ok {
				summary.Invalid++
				continue
			}
		} else if !isCell {
			summary.Invalid++
			continue
		}

		if !row.TimeValid {
			summary.NoTime++
		} else {
			if first.IsZero() || row.FirstSeen.Before(first) {
				first = row.FirstSeen
			}
			if last.IsZero() || row.FirstSeen.After(last) {
				last = row.FirstSeen
			}
		}

		var fix *model.FixSummary
		if row.Latitude != nil && row.Longitude != nil {
			point := geo.Point{Lat: *row.Latitude, Lon: *row.Longitude}
			if !haveBounds {
				bounds = geo.Bounds{Min: point, Max: point}
				haveBounds = true
			} else {
				bounds = bounds.Union(geo.Bounds{Min: point, Max: point})
			}
			fix = &model.FixSummary{Lat: point.Lat, Lon: point.Lon, EPHM: row.Accuracy}
		} else {
			summary.NoLocation++
		}

		var batch model.ScanBatch
		if isCell {
			batch = model.ScanBatch{
				V:      model.Version,
				Origin: model.OriginWigle,
				Fix:    fix,
				APs:    []model.Observation{},
				Cells:  []model.CellObservation{cellFromWigleRow(row)},
			}
		} else {
			obs := model.Observation{
				BSSID:       row.MAC,
				SSID:        row.SSID,
				AuthModeRaw: row.AuthMode,
				Security:    securityFromAuthMode(row.AuthMode),
				Type:        rowType,
				ImportMeta:  copyMeta(row.Raw),
			}
			if row.Frequency != nil {
				obs.FrequencyMHz = *row.Frequency
			}
			if row.Channel != nil {
				obs.Channel = *row.Channel
			}
			if row.RSSI != nil {
				rssi := *row.RSSI
				obs.RSSIDBM = &rssi
			}
			batch = model.ScanBatch{
				V:      model.Version,
				Origin: model.OriginWigle,
				Fix:    fix,
				APs:    []model.Observation{obs},
			}
		}
		if row.TimeValid {
			batch.TS = row.FirstSeen.UTC().Format(time.RFC3339Nano)
		}
		if writer != nil && !opts.DryRun {
			if err := writer.AppendScan(batch); err != nil {
				return summary, err
			}
		}
		summary.Imported++

		for _, warning := range row.Warnings {
			if len(summary.Warnings) >= 50 {
				break
			}
			summary.Warnings = append(summary.Warnings, fmt.Sprintf("line %d: %s", reader.Line(), warning))
		}
	}

	if !first.IsZero() {
		summary.FirstSeen = first.UTC().Format(time.RFC3339Nano)
	}
	if !last.IsZero() {
		summary.LastSeen = last.UTC().Format(time.RFC3339Nano)
	}
	if haveBounds {
		summary.Bounds = &bounds
	}
	return summary, nil
}

func isCellType(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "GSM", "WCDMA", "LTE", "CDMA", "NR":
		return true
	default:
		return false
	}
}

func cellFromWigleRow(row *Row) model.CellObservation {
	cellType := strings.ToUpper(strings.TrimSpace(row.Type))
	cell := model.CellObservation{
		Type:         cellType,
		CellKey:      row.MAC,
		NetworkName:  row.SSID,
		SignalSource: "wigle-csv",
	}
	if row.Frequency != nil {
		cell.ARFCN = *row.Frequency
	}
	if row.RSSI != nil {
		signal := *row.RSSI
		cell.SignalDBM = &signal
	}
	parts := strings.Split(row.MAC, "_")
	if cellType == "CDMA" {
		if len(parts) == 3 {
			cell.SID = parseCellInt(parts[0])
			cell.NID = parseCellInt(parts[1])
			cell.BID = parseCellInt(parts[2])
		}
		return cell
	}
	auth := strings.SplitN(row.AuthMode, ";", 2)
	if len(auth) == 2 {
		operator := strings.TrimSpace(auth[1])
		if len(operator) >= 5 {
			cell.MCC = operator[:3]
			cell.MNC = operator[3:]
		}
	}
	if len(parts) == 3 {
		xac := parseCellInt64(parts[1])
		cid := parseCellInt64(parts[2])
		cell.CID = cid
		if cellType == "LTE" || cellType == "NR" {
			cell.TAC = xac
		} else {
			cell.LAC = xac
		}
	}
	return cell
}

func parseCellInt(value string) int {
	parsed, _ := strconv.Atoi(strings.TrimSpace(value))
	return parsed
}

func parseCellInt64(value string) int64 {
	parsed, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return parsed
}

func securityFromAuthMode(value string) string {
	upper := strings.ToUpper(value)
	switch {
	case strings.Contains(upper, "WPA3") || strings.Contains(upper, "SAE"):
		return "WPA3"
	case strings.Contains(upper, "WPA2") || strings.Contains(upper, "RSN"):
		return "WPA2"
	case strings.Contains(upper, "WPA"):
		return "WPA"
	case strings.Contains(upper, "WEP"):
		return "WEP"
	case upper == "":
		return ""
	default:
		return "OPEN"
	}
}

func copyMeta(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}
