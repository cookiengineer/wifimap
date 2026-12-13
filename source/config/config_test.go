package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissing(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || cfg.Kismet.Address != "http://127.0.0.1:2501" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !cfg.Positioning.Local {
		t.Fatalf("local positioning should default to true: %+v", cfg)
	}
	if cfg.Scan.GPSAddress != "127.0.0.1:2947" {
		t.Fatalf("unexpected GPS address: %+v", cfg.Scan)
	}
}

func TestPathUsesXDG(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	want := filepath.Join(root, "wifimap", FileName)
	if got := Path(); got != want {
		t.Fatalf("Path() = %q, want %q", got, want)
	}
}

func TestConfigJSONIsIgnored(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	dir := filepath.Join(root, "wifimap")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data := `{"wigle":{"api_name":"legacy","api_token":"legacy-token"}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Wigle.APIToken != "" {
		t.Fatalf("config.json should be ignored: %+v", cfg)
	}
}

func TestSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	cfg := Default()
	cfg.Wigle.APIName = "name"
	cfg.Wigle.APIToken = "token"
	cfg.Scan.GPSAddress = "192.0.2.1:2947"
	if err := Save(path, &cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Wigle.APIToken != "token" || !loaded.Positioning.Local || loaded.Scan.GPSAddress != "192.0.2.1:2947" {
		t.Fatalf("unexpected config: %+v", loaded)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o", info.Mode().Perm())
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	data := `{
		"kismet": {"address": "http://127.0.0.1:2501", "api_key": "secret"},
		"protomaps": {"source": "https://example.com/build.pmtiles"},
		"scan": {"backend": "kismet", "gps": "gpsd", "duration": "2m"},
		"atlas": {"radius_km": 15, "min_zoom": 6, "max_zoom": 14}
	}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Kismet.APIKey != "secret" || cfg.Protomaps.Source == "" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.Atlas.RadiusKM != 15 || cfg.Scan.Duration != "2m" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}
