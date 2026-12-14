// Package model contains the data structures persisted by wifimap.
package model

// Schema versions used in JSONL records.
const (
	Version = 1

	OriginIW      = "iw"
	OriginNMCli   = "nmcli"
	OriginKismet  = "kismet"
	OriginWigle   = "wigle-csv"
	OriginMock    = "mock"
	OriginAndroid = "android"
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

// CellObservation is one GSM/WCDMA/LTE/CDMA/NR cell sighting inside a scan
// batch. SignalDBM is the technology-specific getDbm() value reported by
// Android (RSRP for LTE, SS-RSRP for NR, RSSI for GSM); the other signal
// fields preserve the raw values used to produce it.
type CellObservation struct {
	Type         string   `json:"type"`
	CellKey      string   `json:"cell_key"`
	NetworkName  string   `json:"network_name,omitempty"`
	MCC          string   `json:"mcc,omitempty"`
	MNC          string   `json:"mnc,omitempty"`
	LAC          int64    `json:"lac,omitempty"`
	CID          int64    `json:"cid,omitempty"`
	TAC          int64    `json:"tac,omitempty"`
	PCI          int      `json:"pci,omitempty"`
	ARFCN        int      `json:"arfcn,omitempty"`
	SID          int      `json:"sid,omitempty"`
	NID          int      `json:"nid,omitempty"`
	BID          int      `json:"bid,omitempty"`
	SignalDBM    *int     `json:"signal_dbm,omitempty"`
	RSRPDBM      *int     `json:"rsrp_dbm,omitempty"`
	RSRQDB       *float64 `json:"rsrq_db,omitempty"`
	RSSNRDB      *float64 `json:"rssnr_db,omitempty"`
	ASULevel     *int     `json:"asu_level,omitempty"`
	Level        *int     `json:"level,omitempty"`
	Registered   bool     `json:"registered,omitempty"`
	Serving      bool     `json:"serving,omitempty"`
	SignalSource string   `json:"signal_source,omitempty"`
	SeenMS       int64    `json:"seen_ms,omitempty"`
}

// ClientObservation is one Wi-Fi station sighting inside a scan batch.
// Clients are discovered from monitor-mode frames; unlike APs they are
// transient and their location is only the receiver position at sighting time.
type ClientObservation struct {
	MAC          string            `json:"mac"`
	BSSID        string            `json:"bssid,omitempty"`
	SSID         string            `json:"ssid,omitempty"`
	ProbedSSIDs  []string          `json:"probed_ssids,omitempty"`
	Channel      int               `json:"channel,omitempty"`
	FrequencyMHz int               `json:"freq_mhz,omitempty"`
	RSSIDBM      *int              `json:"rssi_dbm,omitempty"`
	Randomized   bool              `json:"randomized,omitempty"`
	SeenMS       int64             `json:"seen_ms,omitempty"`
	Type         string            `json:"type,omitempty"`
	ImportMeta   map[string]string `json:"import_meta,omitempty"`
}

// ScanResult is a full poll result from a backend that can return Wi-Fi,
// cellular and client observations from the same scan cycle.
type ScanResult struct {
	APs     []Observation
	Cells   []CellObservation
	Clients []ClientObservation
}

// ScanBatch is one scan of one or more access points, cells and clients.
type ScanBatch struct {
	V          int                 `json:"v"`
	TS         string              `json:"ts,omitempty"`
	DurationMS int64               `json:"duration_ms,omitempty"`
	Origin     string              `json:"origin,omitempty"`
	Fix        *FixSummary         `json:"fix,omitempty"`
	APs        []Observation       `json:"aps"`
	Cells      []CellObservation   `json:"cells,omitempty"`
	Clients    []ClientObservation `json:"clients,omitempty"`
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
