// Package config loads the optional wifimap user configuration.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Config is the user configuration document.
type Config struct {
	Kismet      Kismet      `json:"kismet"`
	Wigle       Wigle       `json:"wigle"`
	Positioning Positioning `json:"positioning"`
	Protomaps   Protomaps   `json:"protomaps"`
	Scan        Scan        `json:"scan"`
	Atlas       Atlas       `json:"atlas"`
}

// Wigle configures the WiGLE API account.
type Wigle struct {
	APIName  string `json:"api_name,omitempty"`
	APIToken string `json:"api_token,omitempty"`
}

// Positioning configures the local-first provider chain.
type Positioning struct {
	Local           bool   `json:"local"`
	GeoClue         bool   `json:"geoclue"`
	BeaconDB        bool   `json:"beacondb"`
	Wigle           bool   `json:"wigle"`
	BeaconDBURL     string `json:"beacondb_url,omitempty"`
	AllowOnline     bool   `json:"allow_online_lookup"`
	AllowSubmission bool   `json:"allow_submission"`
	MaxAccessPoints int    `json:"max_access_points,omitempty"`
}

// Kismet configures the Kismet REST API connection.
type Kismet struct {
	Address  string `json:"address,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

// Protomaps configures the default offline tileset source.
type Protomaps struct {
	Source string `json:"source,omitempty"`
}

// Scan configures default scan behaviour.
type Scan struct {
	Backend    string `json:"backend,omitempty"`
	GPS        string `json:"gps,omitempty"`
	GPSAddress string `json:"gps_address,omitempty"`
	Duration   string `json:"duration,omitempty"`
}

// Atlas configures atlas download defaults.
type Atlas struct {
	RadiusKM int `json:"radius_km,omitempty"`
	MinZoom  int `json:"min_zoom,omitempty"`
	MaxZoom  int `json:"max_zoom,omitempty"`
}

// FileName is the XDG settings filename.
const FileName = "settings.json"

// Path returns the default settings path, usually
// $XDG_CONFIG_HOME/wifimap/settings.json.
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "wifimap-settings.json"
	}
	return filepath.Join(dir, "wifimap", FileName)
}

// Load reads path. An empty path uses Path. A missing file returns the default
// configuration and no error.
func Load(path string) (*Config, error) {
	if path == "" {
		path = Path()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := Default()
			return &cfg, nil
		}
		return nil, err
	}
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		Kismet: Kismet{Address: "http://127.0.0.1:2501"},
		Positioning: Positioning{
			Local:           true,
			GeoClue:         true,
			BeaconDB:        true,
			BeaconDBURL:     "https://api.beacondb.net/v1/geolocate",
			Wigle:           true,
			MaxAccessPoints: 12,
		},
		Atlas: Atlas{RadiusKM: 15, MinZoom: 6, MaxZoom: 14},
		Scan:  Scan{Backend: "kismet", GPS: "gpsd", GPSAddress: "127.0.0.1:2947", Duration: "60s"},
	}
}

// Save writes the configuration atomically with restrictive permissions.
func Save(path string, cfg *Config) error {
	if path == "" {
		path = Path()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
