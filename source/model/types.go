// Package model contains the data structures persisted by wifimap.
package model

// Schema versions used in JSONL records.
const (
	Version = 1

	OriginIW     = "iw"
	OriginNMCli  = "nmcli"
	OriginKismet = "kismet"
	OriginWigle  = "wigle-csv"
	OriginMock   = "mock"
)

// Observation is a single Wi-Fi access point sighting inside a scan batch.
type Observation struct {
	BSSID         string            `json:"bssid"`
	SSID          string            `json:"ssid"`
	AuthModeRaw   string            `json:"auth_mode_raw,omitempty"`
	Security      string            `json:"security,omitempty"`
	FrequencyMHz  int               `json:"freq_mhz,omitempty"`
	Channel       int               `json:"channel,omitempty"`
	RSSIDBM       *int              `json:"rssi_dbm,omitempty"`
	SignalPercent *int              `json:"signal_percent,omitempty"`
	Type          string            `json:"type,omitempty"`
	SeenMS        int64             `json:"seen_ms,omitempty"`
	ImportMeta    map[string]string `json:"import_meta,omitempty"`
}

// FixSummary is the position attached to a scan batch. It intentionally
// contains only the values needed to position the observations; the complete
// GPS track lives in gps.jsonl.
type FixSummary struct {
	Lat    float64  `json:"lat"`
	Lon    float64  `json:"lon"`
	EPHM   *float64 `json:"eph_m,omitempty"`
	AgeMS  int64    `json:"age_ms,omitempty"`
	Mode   int      `json:"mode,omitempty"`
	Source string   `json:"source,omitempty"`
}

// ScanBatch is one scan of one or more access points.
type ScanBatch struct {
	V          int           `json:"v"`
	TS         string        `json:"ts,omitempty"`
	DurationMS int64         `json:"duration_ms,omitempty"`
	Origin     string        `json:"origin,omitempty"`
	Fix        *FixSummary   `json:"fix,omitempty"`
	APs        []Observation `json:"aps"`
}

// GPSFix is one position sample written to gps.jsonl.
type GPSFix struct {
	V         int      `json:"v"`
	TS        string   `json:"ts,omitempty"`
	MonoMS    int64    `json:"mono_ms,omitempty"`
	Lat       float64  `json:"lat"`
	Lon       float64  `json:"lon"`
	AltM      *float64 `json:"alt_m,omitempty"`
	EPHM      *float64 `json:"eph_m,omitempty"`
	EPVM      *float64 `json:"epv_m,omitempty"`
	Mode      int      `json:"mode,omitempty"`
	Sats      int      `json:"sats,omitempty"`
	SpeedMPS  *float64 `json:"speed_mps,omitempty"`
	TrackDeg  *float64 `json:"track_deg,omitempty"`
	Source    string   `json:"source,omitempty"`
	ValidTime bool     `json:"valid_time,omitempty"`
}

// WigleProvenance records where an imported session came from.
type WigleProvenance struct {
	Format       string            `json:"format,omitempty"`
	Preheader    map[string]string `json:"preheader,omitempty"`
	File         string            `json:"file,omitempty"`
	ImportedRows int64             `json:"imported_rows,omitempty"`
	SkippedRows  int64             `json:"skipped_rows,omitempty"`
}

// Session is the metadata document stored in sessions/<id>/session.json.
type Session struct {
	Schema    string            `json:"schema"`
	ID        string            `json:"id"`
	Name      string            `json:"name,omitempty"`
	StartedAt string            `json:"started_at"`
	EndedAt   string            `json:"ended_at,omitempty"`
	Status    string            `json:"status"`
	Source    string            `json:"source,omitempty"`
	Device    map[string]string `json:"device,omitempty"`
	Notes     string            `json:"notes,omitempty"`
	Wigle     *WigleProvenance  `json:"wigle,omitempty"`
	Area      string            `json:"area,omitempty"`
	Atlas     string            `json:"atlas,omitempty"`
	Points    string            `json:"points,omitempty"`
}
