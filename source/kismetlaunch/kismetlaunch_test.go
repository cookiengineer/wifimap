package kismetlaunch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeRoundTrip(t *testing.T) {
	dir := t.TempDir()
	runtime := &Runtime{
		Unit:       "wifimap-kismet.service",
		Username:   "wifimap",
		Password:   "secret",
		Address:    "http://127.0.0.1:2501",
		ConfigPath: filepath.Join(dir, "kismet.conf"),
		HomeDir:    filepath.Join(dir, "home"),
		Interface:  "wlan0",
	}
	if err := saveRuntime(dir, runtime); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadRuntime(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Username != runtime.Username || loaded.Password != runtime.Password || loaded.Unit != runtime.Unit {
		t.Fatalf("unexpected runtime: %+v", loaded)
	}
}

func TestWriteConfig(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.conf")
	if err := os.WriteFile(base, []byte("httpd_port=2501\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime := &Runtime{
		Username:   "wifimap",
		Password:   "secret",
		Address:    "http://127.0.0.1:2501",
		ConfigPath: filepath.Join(dir, "kismet.conf"),
	}
	if err := writeConfig(base, runtime); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(runtime.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"httpd_username=wifimap", "httpd_password=secret", "httpd_bind_address=127.0.0.1", "httpd_port=2501"} {
		if !strings.Contains(text, want) {
			t.Fatalf("config missing %q: %s", want, text)
		}
	}
	info, err := os.Stat(runtime.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o", info.Mode().Perm())
	}
}

func TestRandomPassword(t *testing.T) {
	first, err := randomPassword()
	if err != nil {
		t.Fatal(err)
	}
	second, err := randomPassword()
	if err != nil {
		t.Fatal(err)
	}
	if len(first) < 32 || first == second {
		t.Fatalf("unexpected passwords: %q %q", first, second)
	}
}
