// Package wigle reads and writes WiGLE CSV files.
package wigle

import (
	"bufio"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Row is one parsed WiGLE CSV row.
type Row struct {
	MAC          string            `json:"mac"`
	SSID         string            `json:"ssid"`
	AuthMode     string            `json:"auth_mode,omitempty"`
	FirstSeenRaw string            `json:"first_seen_raw,omitempty"`
	FirstSeen    time.Time         `json:"first_seen,omitempty"`
	TimeValid    bool              `json:"time_valid,omitempty"`
	Channel      *int              `json:"channel,omitempty"`
	Frequency    *int              `json:"frequency,omitempty"`
	RSSI         *int              `json:"rssi,omitempty"`
	Latitude     *float64          `json:"latitude,omitempty"`
	Longitude    *float64          `json:"longitude,omitempty"`
	Altitude     *float64          `json:"altitude,omitempty"`
	Accuracy     *float64          `json:"accuracy,omitempty"`
	RCOIs        string            `json:"rcois,omitempty"`
	MfgrID       string            `json:"mfgrid,omitempty"`
	Type         string            `json:"type"`
	Raw          map[string]string `json:"raw,omitempty"`
	Warnings     []string          `json:"warnings,omitempty"`
}

// Reader streams rows from a WiGLE CSV file.
type Reader struct {
	cr     *csv.Reader
	format Format
	header []string
	line   int
	seen   int64
}

var firstSeenLayouts = []string{
	"2006-01-02 15:04:05",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02",
}

// NewReader detects the format and consumes the header.
func NewReader(r io.Reader) (*Reader, error) {
	cr := csv.NewReader(bufio.NewReader(r))
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	cr.LazyQuotes = true
	reader := &Reader{cr: cr}

	var header []string
	for attempt := 0; attempt < 100; attempt++ {
		record, err := reader.next()
		if err != nil {
			if err == io.EOF {
				return nil, fmt.Errorf("wigle: no CSV header found")
			}
			return nil, fmt.Errorf("wigle: read header: %w", err)
		}
		if isEmpty(record) {
			continue
		}
		if isComment(record) {
			continue
		}
		if isPreheader(record) {
			version, preheader := parsePreheader(record)
			reader.format.Version = version
			reader.format.Preheader = preheader
			continue
		}
		if looksLikeHeader(record) {
			header = record
			break
		}
		return nil, fmt.Errorf("wigle: unexpected preamble record %q", record[0])
	}
	if len(header) == 0 {
		return nil, fmt.Errorf("wigle: no CSV header found")
	}
	columns := buildColumns(header)
	if _, ok := columns["mac"]; !ok {
		return nil, fmt.Errorf("wigle: header has no MAC/BSSID column")
	}
	reader.header = append([]string(nil), header...)
	reader.format.Header = reader.header
	reader.format.Columns = columns
	if reader.format.Version == "" {
		if _, ok := columns["frequency"]; ok {
			reader.format.Version = "1.6"
		} else {
			reader.format.Version = "1.4"
		}
	}
	return reader, nil
}

// Format returns the detected format information.
func (r *Reader) Format() Format { return r.format }

// Line returns the approximate one-based CSV record number of the last row.
func (r *Reader) Line() int { return r.line }

// Read returns the next row, or io.EOF.
func (r *Reader) Read() (*Row, error) {
	for {
		record, err := r.next()
		if err != nil {
			return nil, err
		}
		if isEmpty(record) {
			continue
		}
		if isComment(record) {
			continue
		}
		if isPreheader(record) || looksLikeHeader(record) {
			continue
		}
		r.seen++
		row := r.parse(record)
		return row, nil
	}
}

func (r *Reader) next() ([]string, error) {
	record, err := r.cr.Read()
	if err != nil {
		return nil, err
	}
	r.line++
	if len(record) > 0 {
		record[0] = strings.TrimPrefix(record[0], "\ufeff")
	}
	return record, nil
}

func (r *Reader) parse(record []string) *Row {
	get := func(name string) string {
		index, ok := r.format.Columns[name]
		if !ok || index >= len(record) {
			return ""
		}
		return record[index]
	}

	row := &Row{
		MAC:          strings.TrimSpace(get("mac")),
		SSID:         get("ssid"),
		AuthMode:     strings.TrimSpace(get("authmode")),
		FirstSeenRaw: strings.TrimSpace(get("firstseen")),
		RCOIs:        strings.TrimSpace(get("rcois")),
		MfgrID:       strings.TrimSpace(get("mfgrid")),
		Type:         strings.ToUpper(strings.TrimSpace(get("type"))),
		Raw:          map[string]string{},
	}
	if row.Type == "" {
		row.Type = "WIFI"
	}

	if raw := row.SSID; strings.ToValidUTF8(raw, "\uFFFD") != raw {
		row.Raw["ssid_hex"] = hex.EncodeToString([]byte(raw))
		row.SSID = strings.ToValidUTF8(raw, "\uFFFD")
		row.Warnings = append(row.Warnings, "ssid contained invalid UTF-8")
	}

	if row.Type == "WIFI" {
		if normalized, ok := normalizeMAC(row.MAC); ok {
			row.MAC = normalized
		} else if row.MAC != "" {
			row.Warnings = append(row.Warnings, "invalid Wi-Fi MAC address")
		}
	}

	if parsed, ok := parseFirstSeen(row.FirstSeenRaw); ok {
		row.FirstSeen = parsed
		row.TimeValid = true
	} else if row.FirstSeenRaw != "" {
		row.Warnings = append(row.Warnings, "invalid FirstSeen timestamp")
	}

	if value, ok := parseInt(get("channel")); ok {
		row.Channel = &value
	}
	if value, ok := parseInt(get("frequency")); ok {
		row.Frequency = &value
	}
	if value, ok := parseInt(get("rssi")); ok {
		row.RSSI = &value
		if value > 0 || value < -120 {
			row.Warnings = append(row.Warnings, "unusual RSSI value")
		}
	}
	if value, ok := parseFloat(get("lat")); ok {
		row.Latitude = &value
	}
	if value, ok := parseFloat(get("lon")); ok {
		row.Longitude = &value
	}
	if value, ok := parseFloat(get("altitude")); ok {
		row.Altitude = &value
	}
	if value, ok := parseFloat(get("accuracy")); ok {
		row.Accuracy = &value
	}

	if row.Type == "WIFI" {
		if row.Frequency == nil && row.Channel != nil {
			if freq := frequencyFromChannel(*row.Channel); freq > 0 {
				row.Frequency = &freq
			}
		}
		if row.Channel == nil && row.Frequency != nil {
			if channel := channelFromFrequency(*row.Frequency); channel > 0 {
				row.Channel = &channel
			}
		}
	}

	if row.Latitude != nil && row.Longitude != nil {
		if !validLatLon(*row.Latitude, *row.Longitude) {
			row.Warnings = append(row.Warnings, "latitude/longitude out of range")
			row.Latitude = nil
			row.Longitude = nil
		} else if *row.Latitude == 0 && *row.Longitude == 0 && (row.Accuracy == nil || *row.Accuracy == 0) {
			row.Warnings = append(row.Warnings, "zero coordinate without accuracy")
			row.Latitude = nil
			row.Longitude = nil
		}
	}

	if row.RCOIs != "" {
		row.Raw["rcois"] = row.RCOIs
	}
	if row.MfgrID != "" {
		row.Raw["mfgrid"] = row.MfgrID
	}
	if row.AuthMode != "" {
		row.Raw["auth_mode_raw"] = row.AuthMode
	}
	return row
}

func parseFirstSeen(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range firstSeenLayouts {
		if parsed, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

func parseInt(value string) (int, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	parsed, err := strconv.Atoi(value)
	return parsed, err == nil
}

func parseFloat(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	parsed, err := strconv.ParseFloat(value, 64)
	return parsed, err == nil
}

func normalizeMAC(value string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	if len(value) != 17 {
		return value, false
	}
	for i, c := range value {
		if i%3 == 2 {
			if c != ':' {
				return value, false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return value, false
		}
	}
	return value, true
}

func validLatLon(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func channelFromFrequency(freq int) int {
	switch {
	case freq == 2484:
		return 14
	case freq >= 2412 && freq <= 2472:
		return (freq - 2407) / 5
	case freq >= 5000 && freq < 5925:
		return (freq - 5000) / 5
	case freq >= 5955 && freq <= 7115:
		return (freq - 5950) / 5
	default:
		return 0
	}
}

func frequencyFromChannel(channel int) int {
	switch {
	case channel == 14:
		return 2484
	case channel >= 1 && channel <= 13:
		return 2407 + 5*channel
	case channel >= 32 && channel <= 177:
		return 5000 + 5*channel
	default:
		return 0
	}
}

func isEmpty(record []string) bool {
	for _, field := range record {
		if strings.TrimSpace(field) != "" {
			return false
		}
	}
	return true
}

func isComment(record []string) bool {
	return len(record) == 1 && strings.HasPrefix(strings.TrimSpace(record[0]), "#")
}
