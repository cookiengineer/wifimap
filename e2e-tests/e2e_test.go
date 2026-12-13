//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"wifimap/e2e/harness"
	"wifimap/model"
)

var (
	art      *harness.Artifacts
	env      *harness.Environment
	setupErr error
)

func TestMain(m *testing.M) {
	root := os.Getenv("WIFIMAP_E2E_ARTIFACTS")
	if root == "" {
		root = "../build/e2e-artifacts"
	}
	var err error
	art, err = harness.NewArtifacts(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e: create artifacts: %v\n", err)
		os.Exit(1)
	}

	if os.Geteuid() != 0 && os.Getenv("WIFIMAP_E2E_ALLOW_NONROOT") != "1" {
		fmt.Fprintln(os.Stderr, "e2e tests must run as root (use: make e2e)")
		_ = art.Close()
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	env, setupErr = harness.DetectEnvironment(ctx, art)
	cancel()
	if env != nil {
		_ = art.WriteJSON("environment.json", env)
		_ = art.Write("nm-before.txt", []byte(env.NMProfiles+"\n---\n"+env.NMStatus+"\n"))
		_ = art.Write("routes-before.txt", []byte(env.Routes))
	}
	if setupErr != nil {
		art.Logf("environment detection failed: %v", setupErr)
	}

	code := m.Run()
	_ = art.Close()
	os.Exit(code)
}

func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("requires root; run make e2e")
	}
}

func requireEnvironment(t *testing.T) *harness.Environment {
	t.Helper()
	requireRoot(t)
	if setupErr != nil {
		t.Fatalf("environment setup failed: %v", setupErr)
	}
	if env == nil || env.WifiIface == "" {
		t.Fatal("no Wi-Fi interface")
	}
	return env
}

func backendEnabled(name string) bool {
	value := os.Getenv("WIFIMAP_E2E_BACKENDS")
	if strings.TrimSpace(value) == "" {
		return true
	}
	for _, item := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(item), name) {
			return true
		}
	}
	return false
}

func commandPath(name string) string {
	if env != nil && env.Commands[name] != "" {
		return env.Commands[name]
	}
	path, _ := exec.LookPath(name)
	return path
}

func wifimapctlPath(t *testing.T) string {
	t.Helper()
	path := os.Getenv("WIFIMAPCTL")
	if path == "" {
		path = "../build/wifimapctl"
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("wifimapctl not found at %s (run make build)", abs)
	}
	return abs
}

func runCLI(ctx context.Context, t *testing.T, dir string, args ...string) harness.CommandResult {
	t.Helper()
	return art.Run(ctx, dir, wifimapctlPath(t), args...)
}

func TestPreflight(t *testing.T) {
	e := requireEnvironment(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if commandPath("iw") == "" || commandPath("nmcli") == "" || commandPath("rfkill") == "" {
		t.Fatal("iw, nmcli, and rfkill are required")
	}
	if commandPath("ip") == "" {
		t.Fatal("ip is required")
	}
	nm := harness.CommandText(ctx, art, "systemctl", "is-active", "NetworkManager")
	if strings.TrimSpace(nm) != "active" {
		t.Fatalf("NetworkManager is not active: %q", nm)
	}
	if !harness.LANConnected(ctx, art, e.LANIface) {
		t.Fatalf("LAN interface %s is not connected", e.LANIface)
	}
	if !harness.HasDefaultRoute(ctx, art) {
		t.Fatal("no default route")
	}
	if !contains(e.AdapterModes, "managed") {
		t.Fatalf("adapter %s does not support managed mode: %v", e.WifiIface, e.AdapterModes)
	}
	if !contains(e.AdapterModes, "monitor") {
		t.Logf("warning: adapter %s does not advertise monitor mode: %v", e.WifiIface, e.AdapterModes)
	}

	details := map[string]any{
		"wifi_interface": e.WifiIface,
		"lan_interface":  e.LANIface,
		"driver":         e.Driver,
		"adapter_modes":  e.AdapterModes,
		"commands":       e.Commands,
	}
	art.Result("TestPreflight", "pass", details)
	_ = art.WriteJSON("preflight.json", details)
}

func TestIWScan(t *testing.T) {
	if !backendEnabled("iw") {
		t.Skip("iw backend disabled by WIFIMAP_E2E_BACKENDS")
	}
	e := requireEnvironment(t)
	if commandPath("iw") == "" {
		t.Skip("iw not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	snapshot, err := harness.SnapshotState(ctx, art, e.WifiIface)
	if err != nil {
		t.Fatal(err)
	}
	defer restoreAndVerify(t, ctx, snapshot, e)
	if err := snapshot.PrepareIW(ctx, art); err != nil {
		t.Fatalf("prepare iw: %v", err)
	}

	dataDir := t.TempDir()
	result := runCLI(ctx, t, "", "scan",
		"--backend", "iw",
		"--iface", e.WifiIface,
		"--gps", "mock",
		"--lat", "52.52",
		"--lon", "13.405",
		"--once",
		"--data", dataDir,
		"--name", "e2e-iw",
		"--json",
	)
	_ = art.Write("iw-scan.stdout.json", []byte(result.Stdout))
	_ = art.Write("iw-scan.stderr.txt", []byte(result.Stderr))
	if result.ExitCode != 0 {
		t.Fatalf("wifimapctl iw scan failed (%d): %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	summary := parseScanSummary(t, result.Stdout)
	if summary.Stats.Scans < 1 || summary.Stats.Observations < 1 {
		if os.Getenv("WIFIMAP_E2E_ALLOW_EMPTY") == "1" {
			t.Skipf("no access points visible: %s", result.Stdout)
		}
		t.Fatalf("no access points observed: %s", result.Stdout)
	}
	if summary.Stats.Fixes < 1 {
		t.Fatalf("no mock GPS fixes recorded: %+v", summary.Stats)
	}

	scans := readScans(t, summary.SessionDir)
	if len(scans) == 0 {
		t.Fatal("no scan batches written")
	}
	withRSSI := 0
	for _, batch := range scans {
		if batch.Origin != model.OriginIW {
			t.Fatalf("batch origin = %q, want iw", batch.Origin)
		}
		for _, ap := range batch.APs {
			if ap.BSSID == "" {
				t.Fatal("empty BSSID")
			}
			if ap.RSSIDBM != nil {
				withRSSI++
			}
		}
	}
	if withRSSI == 0 {
		t.Fatal("iw scan produced no dBm RSSI values")
	}

	// Deterministic second pass: import the recorded scan as an artifact.
	art.Result("TestIWScan", "pass", map[string]any{
		"session_id":   summary.SessionID,
		"scans":        summary.Stats.Scans,
		"observations": summary.Stats.Observations,
		"with_rssi":    withRSSI,
		"interface":    e.WifiIface,
	})
}

func TestNMCliScan(t *testing.T) {
	if !backendEnabled("nmcli") {
		t.Skip("nmcli backend disabled by WIFIMAP_E2E_BACKENDS")
	}
	e := requireEnvironment(t)
	if commandPath("nmcli") == "" {
		t.Skip("nmcli not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	snapshot, err := harness.SnapshotState(ctx, art, e.WifiIface)
	if err != nil {
		t.Fatal(err)
	}
	defer restoreAndVerify(t, ctx, snapshot, e)
	if err := snapshot.PrepareNM(ctx, art); err != nil {
		t.Fatalf("prepare nmcli: %v", err)
	}

	dataDir := t.TempDir()
	result := runCLI(ctx, t, "", "scan",
		"--backend", "nmcli",
		"--iface", e.WifiIface,
		"--gps", "mock",
		"--lat", "52.52",
		"--lon", "13.405",
		"--once",
		"--data", dataDir,
		"--name", "e2e-nmcli",
		"--json",
	)
	_ = art.Write("nmcli-scan.stdout.json", []byte(result.Stdout))
	_ = art.Write("nmcli-scan.stderr.txt", []byte(result.Stderr))
	if result.ExitCode != 0 {
		t.Fatalf("wifimapctl nmcli scan failed (%d): %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	summary := parseScanSummary(t, result.Stdout)
	if summary.Stats.Scans < 1 || summary.Stats.Observations < 1 {
		if os.Getenv("WIFIMAP_E2E_ALLOW_EMPTY") == "1" {
			t.Skipf("no access points visible: %s", result.Stdout)
		}
		t.Fatalf("no access points observed: %s", result.Stdout)
	}

	scans := readScans(t, summary.SessionDir)
	withPercent := 0
	for _, batch := range scans {
		if batch.Origin != model.OriginNMCli {
			t.Fatalf("batch origin = %q, want nmcli", batch.Origin)
		}
		for _, ap := range batch.APs {
			if ap.SignalPercent != nil {
				withPercent++
			}
			if ap.RSSIDBM != nil {
				t.Fatalf("nmcli backend unexpectedly produced dBm RSSI: %+v", ap)
			}
		}
	}
	if withPercent == 0 {
		t.Fatal("nmcli scan produced no signal percentages")
	}
	art.Result("TestNMCliScan", "pass", map[string]any{
		"session_id":      summary.SessionID,
		"scans":           summary.Stats.Scans,
		"observations":    summary.Stats.Observations,
		"with_percentage": withPercent,
		"interface":       e.WifiIface,
	})
}

func TestKismetLive(t *testing.T) {
	if os.Getenv("WIFIMAP_E2E_KISMET") != "1" {
		t.Skip("set WIFIMAP_E2E_KISMET=1 or run make e2e-kismet")
	}
	e := requireEnvironment(t)
	kismet := commandPath("kismet")
	if kismet == "" {
		t.Skip("kismet not installed")
	}
	if !portAvailable("127.0.0.1:2501") {
		t.Skip("Kismet API port 2501 is already in use")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	snapshot, err := harness.SnapshotState(ctx, art, e.WifiIface)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ensureManagedMode(t, e.WifiIface)
		restoreAndVerify(t, ctx, snapshot, e)
	}()
	if err := snapshot.PrepareIW(ctx, art); err != nil {
		t.Fatalf("prepare iw for Kismet: %v", err)
	}

	home := t.TempDir()
	logPrefix := t.TempDir()
	const kismetUser = "wifimap-e2e"
	const kismetPass = "wifimap-e2e"

	baseConfig, err := os.ReadFile("/etc/kismet/kismet.conf")
	if err != nil {
		t.Fatalf("read Kismet base config: %v", err)
	}
	configPath := filepath.Join(home, "kismet.conf")
	config := string(baseConfig) +
		"\nhttpd_username=" + kismetUser +
		"\nhttpd_password=" + kismetPass +
		"\nhttpd_bind_address=127.0.0.1\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	var output strings.Builder
	cmd := exec.Command(kismet,
		"-c", e.WifiIface+":name=e2e",
		"-f", configPath,
		"--no-ncurses-wrapper",
		"--no-console-wrapper",
		"--homedir", home,
		"-n",
		"-p", logPrefix,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Kismet: %v", err)
	}
	defer func() {
		stopProcessGroup(cmd)
		_ = art.Write("kismet.log", []byte(output.String()))
	}()

	if err := waitHTTPAuth(ctx, "http://127.0.0.1:2501/system/status.json", kismetUser, kismetPass, 20*time.Second); err != nil {
		t.Fatalf("Kismet API did not become ready: %v\n%s", err, output.String())
	}

	dataDir := t.TempDir()
	result := runCLI(ctx, t, "", "scan",
		"--backend", "kismet",
		"--kismet", "http://127.0.0.1:2501",
		"--kismet-user", kismetUser,
		"--kismet-pass", kismetPass,
		"--gps", "mock",
		"--lat", "52.52",
		"--lon", "13.405",
		"--duration", "15s",
		"--interval", "3s",
		"--data", dataDir,
		"--name", "e2e-kismet",
		"--json",
	)
	_ = art.Write("kismet-scan.stdout.json", []byte(result.Stdout))
	_ = art.Write("kismet-scan.stderr.txt", []byte(result.Stderr))
	if result.ExitCode != 0 {
		t.Fatalf("wifimapctl kismet scan failed (%d): %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	summary := parseScanSummary(t, result.Stdout)
	if summary.Stats.Observations == 0 {
		if os.Getenv("WIFIMAP_E2E_ALLOW_EMPTY") == "1" {
			t.Skip("Kismet observed no access points")
		}
		t.Fatalf("Kismet observed no access points: %s", result.Stdout)
	}
	scans := readScans(t, summary.SessionDir)
	withRSSI := 0
	for _, batch := range scans {
		if batch.Origin != model.OriginKismet {
			t.Fatalf("batch origin = %q, want kismet", batch.Origin)
		}
		for _, ap := range batch.APs {
			if ap.RSSIDBM != nil {
				withRSSI++
			}
		}
	}
	art.Result("TestKismetLive", "pass", map[string]any{
		"session_id":   summary.SessionID,
		"scans":        summary.Stats.Scans,
		"observations": summary.Stats.Observations,
		"with_rssi":    withRSSI,
		"interface":    e.WifiIface,
	})
}

func TestWigleImport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fixture := fixturePath(t, "wigle-1.6.csv")
	dataDir := t.TempDir()
	result := runCLI(ctx, t, "", "import", "wigle", fixture, "--data", dataDir, "--json")
	_ = art.Write("wigle-import.stdout.json", []byte(result.Stdout))
	_ = art.Write("wigle-import.stderr.txt", []byte(result.Stderr))
	if result.ExitCode != 0 {
		t.Fatalf("wigle import failed (%d): %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	var imported struct {
		SessionID  string `json:"session_id"`
		SessionDir string `json:"session_dir"`
		Summary    any    `json:"summary"`
	}
	if err := json.Unmarshal([]byte(result.Stdout), &imported); err != nil {
		t.Fatalf("decode import summary: %v: %s", err, result.Stdout)
	}
	if imported.SessionID == "" || imported.SessionDir == "" {
		t.Fatalf("missing session in import result: %s", result.Stdout)
	}
	scans := readScans(t, imported.SessionDir)
	if len(scans) == 0 {
		t.Fatal("wigle import wrote no scan batches")
	}

	agg := runCLI(ctx, t, "", "aggregate", imported.SessionDir, "--data", dataDir, "--json")
	_ = art.Write("wigle-aggregate.stdout.json", []byte(agg.Stdout))
	if agg.ExitCode != 0 {
		t.Fatalf("aggregate failed (%d): %s", agg.ExitCode, strings.TrimSpace(agg.Stderr))
	}
	var aggregateResult struct {
		Path string `json:"path"`
		APs  int    `json:"aps"`
	}
	if err := json.Unmarshal([]byte(agg.Stdout), &aggregateResult); err != nil {
		t.Fatalf("decode aggregate summary: %v: %s", err, agg.Stdout)
	}
	if aggregateResult.APs == 0 || aggregateResult.Path == "" {
		t.Fatalf("unexpected aggregate result: %s", agg.Stdout)
	}
	art.Result("TestWigleImport", "pass", map[string]any{
		"session_id":     imported.SessionID,
		"batches":        len(scans),
		"aggregated_aps": aggregateResult.APs,
	})
}

func TestGPSD(t *testing.T) {
	if commandPath("gpsfake") == "" {
		t.Skip("gpsfake not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	fixture := fixturePath(t, "gps.nmea")
	gpsfake := commandPath("gpsfake")

	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	setup := func(cmd *exec.Cmd) {
		cmd.Dir = filepath.Dir(fixture)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Stdout = &output
		cmd.Stderr = &output
	}
	args := []string{"-t", "-P", fmt.Sprint(port), "-1", "-c", "0.05", fixture}
	cmd := exec.Command(gpsfake, args...)
	setup(cmd)
	if err := cmd.Start(); err != nil {
		// /usr/bin/gpsfake uses "#!/usr/bin/env python". If root's PATH does
		// not contain a "python" executable, run the script with python3.
		python := commandPath("python3")
		if python == "" {
			t.Fatalf("start gpsfake: %v", err)
		}
		cmd = exec.Command(python, append([]string{gpsfake}, args...)...)
		setup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start gpsfake via python3: %v", err)
		}
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		_, _ = cmd.Process.Wait()
		_ = art.Write("gpsfake.log", []byte(output.String()))
	}()

	if err := waitPort(ctx, fmt.Sprintf("127.0.0.1:%d", port), 10*time.Second); err != nil {
		t.Fatalf("gpsfake did not open port %d: %v\n%s", port, err, output.String())
	}

	dataDir := t.TempDir()
	result := runCLI(ctx, t, "", "scan",
		"--backend", "mock",
		"--gps", "gpsd",
		"--gps-addr", fmt.Sprintf("127.0.0.1:%d", port),
		"--once",
		"--data", dataDir,
		"--json",
	)
	_ = art.Write("gpsd-scan.stdout.json", []byte(result.Stdout))
	_ = art.Write("gpsd-scan.stderr.txt", []byte(result.Stderr))
	if result.ExitCode != 0 {
		t.Fatalf("gpsd scan failed (%d): %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	summary := parseScanSummary(t, result.Stdout)
	if summary.Stats.Fixes < 1 {
		t.Fatalf("no gpsd fixes recorded: %+v", summary.Stats)
	}
	fixes := readFixes(t, summary.SessionDir)
	if len(fixes) == 0 {
		t.Fatal("no gps.jsonl records")
	}
	fix := fixes[0]
	if fix.Source != "gpsd" {
		t.Fatalf("fix source = %q", fix.Source)
	}
	if fix.Mode < 2 || fix.Lat == 0 || fix.Lon == 0 {
		t.Fatalf("unexpected fix: %+v", fix)
	}
	art.Result("TestGPSD", "pass", map[string]any{
		"session_id": summary.SessionID,
		"fixes":      len(fixes),
		"lat":        fix.Lat,
		"lon":        fix.Lon,
		"mode":       fix.Mode,
	})
}

func restoreAndVerify(t *testing.T, parent context.Context, snapshot *harness.Snapshot, e *harness.Environment) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := snapshot.Restore(ctx, art); err != nil {
		t.Errorf("restore interface state: %v", err)
	}
	after := harness.CommandText(ctx, art, "nmcli", "-t", "-f", "NAME,UUID,TYPE", "connection", "show")
	_ = art.Write("nm-after.txt", []byte(after))
	if !harness.ProfilesUnchanged(snapshot.Profiles, after) {
		t.Errorf("NetworkManager connection profiles changed during test")
	}
	nm := harness.CommandText(ctx, art, "systemctl", "is-active", "NetworkManager")
	if strings.TrimSpace(nm) != "active" {
		t.Errorf("NetworkManager is no longer active: %q", nm)
	}
	if !harness.LANConnected(ctx, art, e.LANIface) {
		t.Errorf("LAN interface %s is no longer connected", e.LANIface)
	}
	if !harness.HasDefaultRoute(ctx, art) {
		t.Errorf("default route disappeared")
	}
}

type scanSummary struct {
	SessionID  string `json:"session_id"`
	SessionDir string `json:"session_dir"`
	Backend    string `json:"backend"`
	Stats      struct {
		Scans        int64 `json:"scans"`
		Observations int64 `json:"observations"`
		Fixes        int64 `json:"fixes"`
		Errors       int64 `json:"errors"`
	} `json:"stats"`
}

func parseScanSummary(t *testing.T, output string) scanSummary {
	t.Helper()
	var summary scanSummary
	if err := json.Unmarshal([]byte(output), &summary); err != nil {
		t.Fatalf("decode scan summary: %v: %s", err, output)
	}
	if summary.SessionDir == "" {
		t.Fatalf("scan summary has no session dir: %s", output)
	}
	return summary
}

func readScans(t *testing.T, sessionDir string) []model.ScanBatch {
	t.Helper()
	file, err := os.Open(filepath.Join(sessionDir, "scans.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var result []model.ScanBatch
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var batch model.ScanBatch
		if err := json.Unmarshal(scanner.Bytes(), &batch); err != nil {
			t.Fatalf("decode scans.jsonl: %v", err)
		}
		result = append(result, batch)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func readFixes(t *testing.T, sessionDir string) []model.GPSFix {
	t.Helper()
	file, err := os.Open(filepath.Join(sessionDir, "gps.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var result []model.GPSFix
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var fix model.GPSFix
		if err := json.Unmarshal(scanner.Bytes(), &fix); err != nil {
			t.Fatalf("decode gps.jsonl: %v", err)
		}
		result = append(result, fix)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	var candidates []string
	if dir := os.Getenv("WIFIMAP_E2E_DIR"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "fixtures", name))
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		candidates = append(candidates, filepath.Join(filepath.Dir(file), "fixtures", name))
	}
	candidates = append(candidates,
		filepath.Join("fixtures", name),
		filepath.Join("e2e-tests", "fixtures", name),
	)
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			abs, _ := filepath.Abs(candidate)
			return abs
		}
	}
	t.Fatalf("fixture %q not found; tried %v", name, candidates)
	return ""
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

func portAvailable(address string) bool {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

func waitHTTP(ctx context.Context, url string, timeout time.Duration) error {
	return waitHTTPAuth(ctx, url, "", "", timeout)
}

func waitHTTPAuth(ctx context.Context, url, user, password string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: time.Second}
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err == nil {
			if user != "" || password != "" {
				request.SetBasicAuth(user, password)
			}
			response, err := client.Do(request)
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return nil
				}
				if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
					return fmt.Errorf("Kismet API requires authentication (HTTP %d)", response.StatusCode)
				}
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return fmt.Errorf("timed out waiting for %s", url)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func ensureManagedMode(t *testing.T, iface string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	art.Run(ctx, "", "ip", "link", "set", iface, "down")
	art.Run(ctx, "", "iw", "dev", iface, "set", "type", "managed")
}

func stopProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func waitPort(ctx context.Context, address string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp", address, 300*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
