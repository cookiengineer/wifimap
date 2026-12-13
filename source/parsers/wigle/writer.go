package wigle

import (
	"encoding/csv"
	"io"
	"sort"
	"strconv"
	"strings"
)

// WriteCSV writes a WiGLE-compatible CSV document.
func WriteCSV(w io.Writer, version string, preheader map[string]string, rows []Row) error {
	if version == "" {
		version = "1.6"
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true

	pre := []string{"WigleWifi-" + version}
	values := make(map[string]string, len(preheader))
	for key, value := range preheader {
		values[key] = value
	}
	if _, ok := values["appRelease"]; !ok {
		values["appRelease"] = "wifimap"
	}
	if _, ok := values["model"]; !ok {
		values["model"] = "linux"
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		pre = append(pre, key+"="+values[key])
	}
	if err := cw.Write(pre); err != nil {
		return err
	}

	var header []string
	if version == "1.4" {
		header = []string{"MAC", "SSID", "AuthMode", "FirstSeen", "Channel", "RSSI",
			"CurrentLatitude", "CurrentLongitude", "AltitudeMeters", "AccuracyMeters", "Type"}
	} else {
		header = []string{"MAC", "SSID", "AuthMode", "FirstSeen", "Channel", "Frequency", "RSSI",
			"CurrentLatitude", "CurrentLongitude", "AltitudeMeters", "AccuracyMeters",
			"RCOIs", "MfgrId", "Type"}
	}
	if err := cw.Write(header); err != nil {
		return err
	}

	for _, row := range rows {
		record := []string{
			row.MAC,
			row.SSID,
			row.AuthMode,
			formatFirstSeen(row),
			intValue(row.Channel),
			intValue(row.Frequency),
			intValue(row.RSSI),
			floatValue(row.Latitude),
			floatValue(row.Longitude),
			floatValue(row.Altitude),
			floatValue(row.Accuracy),
			row.RCOIs,
			row.MfgrID,
			row.Type,
		}
		if version == "1.4" {
			record = []string{
				row.MAC,
				row.SSID,
				row.AuthMode,
				formatFirstSeen(row),
				intValue(row.Channel),
				intValue(row.RSSI),
				floatValue(row.Latitude),
				floatValue(row.Longitude),
				floatValue(row.Altitude),
				floatValue(row.Accuracy),
				row.Type,
			}
		}
		if err := cw.Write(record); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func formatFirstSeen(row Row) string {
	if row.TimeValid {
		return row.FirstSeen.UTC().Format("2006-01-02 15:04:05")
	}
	return row.FirstSeenRaw
}

func intValue(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}

func floatValue(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}

// ParseRows is a small helper used by tests and callers that already have a
// CSV payload in memory.
func ParseRows(input string) ([]Row, Format, error) {
	reader, err := NewReader(strings.NewReader(input))
	if err != nil {
		return nil, Format{}, err
	}
	var rows []Row
	for {
		row, err := reader.Read()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, reader.Format(), err
		}
		rows = append(rows, *row)
	}
	return rows, reader.Format(), nil
}
