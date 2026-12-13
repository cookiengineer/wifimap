package wigle

import (
	"strings"
)

// Format describes the detected WiGLE CSV variant.
type Format struct {
	Version   string            `json:"version,omitempty"`
	Preheader map[string]string `json:"preheader,omitempty"`
	Header    []string          `json:"header,omitempty"`
	Columns   map[string]int    `json:"columns,omitempty"`
}

var headerAliases = map[string]string{
	"MAC":                 "mac",
	"BSSID":               "mac",
	"SSID":                "ssid",
	"NETWORKNAME":         "ssid",
	"AUTHMODE":            "authmode",
	"CAPABILITIES":        "authmode",
	"FIRSTSEEN":           "firstseen",
	"CHANNEL":             "channel",
	"FREQUENCY":           "frequency",
	"FREQ":                "frequency",
	"RSSI":                "rssi",
	"CURRENTLATITUDE":     "lat",
	"LATITUDE":            "lat",
	"LAT":                 "lat",
	"CURRENTLONGITUDE":    "lon",
	"LONGITUDE":           "lon",
	"LON":                 "lon",
	"LNG":                 "lon",
	"ALTITUDEMETERS":      "altitude",
	"ALTITUDE":            "altitude",
	"ALT":                 "altitude",
	"ACCURACYMETERS":      "accuracy",
	"ACCURACY":            "accuracy",
	"RCOIS":               "rcois",
	"MFGRID":              "mfgrid",
	"TYPE":                "type",
	"FIRSTTIMESTAMPMSEEN": "firstseen",
}

func normalizeHeader(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ToUpper(value)
	value = strings.ReplaceAll(value, " ", "")
	value = strings.ReplaceAll(value, "_", "")
	value = strings.ReplaceAll(value, "-", "")
	return value
}

func looksLikeHeader(record []string) bool {
	hasMAC := false
	hasSSID := false
	for _, field := range record {
		switch normalizeHeader(field) {
		case "MAC", "BSSID":
			hasMAC = true
		case "SSID", "NETWORKNAME":
			hasSSID = true
		}
	}
	return hasMAC && hasSSID
}

func isPreheader(record []string) bool {
	return len(record) > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(record[0])), "wiglewifi-")
}

func parsePreheader(record []string) (string, map[string]string) {
	preheader := map[string]string{}
	version := ""
	if len(record) > 0 {
		first := strings.TrimSpace(record[0])
		if idx := strings.Index(first, "-"); idx >= 0 {
			version = strings.TrimSpace(first[idx+1:])
		}
	}
	for _, field := range record[1:] {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		preheader[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return version, preheader
}

func buildColumns(header []string) map[string]int {
	columns := make(map[string]int, len(header))
	for index, field := range header {
		key := normalizeHeader(field)
		canonical, ok := headerAliases[key]
		if !ok {
			continue
		}
		if _, exists := columns[canonical]; !exists {
			columns[canonical] = index
		}
	}
	return columns
}
