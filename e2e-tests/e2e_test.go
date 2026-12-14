//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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

func TestKismetFixture(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	fixture := fixturePath(t, "kismet-clients.json")
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	defer server.Close()

	dataDir := t.TempDir()
	result := runCLI(ctx, t, "", "scan",
		"--backend", "kismet",
		"--kismet", server.URL,
		"--gps", "mock",
		"--lat", "52.52",
		"--lon", "13.405",
		"--once",
		"--data", dataDir,
		"--name", "e2e-kismet-fixture",
		"--json",
	)
	_ = art.Write("kismet-fixture-scan.stdout.json", []byte(result.Stdout))
	_ = art.Write("kismet-fixture-scan.stderr.txt", []byte(result.Stderr))
	if result.ExitCode != 0 {
		t.Fatalf("wifimapctl kismet fixture scan failed (%d): %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	summary := parseScanSummary(t, result.Stdout)
	if summary.Stats.Observations != 1 {
		t.Fatalf("AP observations = %d, want 1: %+v", summary.Stats.Observations, summary.Stats)
	}
	if summary.Stats.ClientObservations != 2 || summary.Stats.Clients != 1 {
		t.Fatalf("client stats = %+v, want 2 observations in 1 batch", summary.Stats)
	}

	scans := readScans(t, summary.SessionDir)
	if len(scans) != 1 || scans[0].Origin != model.OriginKismet {
		t.Fatalf("unexpected scan batches: %+v", scans)
	}
	if len(scans[0].Clients) != 2 {
		t.Fatalf("scan batch has %d clients, want 2", len(scans[0].Clients))
	}

	agg := runCLI(ctx, t, "", "aggregate", summary.SessionDir, "--data", dataDir, "--json")
	_ = art.Write("kismet-fixture-aggregate.stdout.json", []byte(agg.Stdout))
	if agg.ExitCode != 0 {
		t.Fatalf("aggregate failed (%d): %s", agg.ExitCode, strings.TrimSpace(agg.Stderr))
	}
	var aggregateResult struct {
		Path    string `json:"path"`
		APs     int    `json:"aps"`
		Clients int    `json:"clients"`
	}
	if err := json.Unmarshal([]byte(agg.Stdout), &aggregateResult); err != nil {
		t.Fatalf("decode aggregate summary: %v: %s", err, agg.Stdout)
	}
	if aggregateResult.APs != 1 || aggregateResult.Clients != 2 || aggregateResult.Path == "" {
		t.Fatalf("unexpected aggregate result: %s", agg.Stdout)
	}
	art.Result("TestKismetFixture", "pass", map[string]any{
		"session_id":          summary.SessionID,
		"ap_observations":     summary.Stats.Observations,
		"client_observations": summary.Stats.ClientObservations,
		"aggregated_aps":      aggregateResult.APs,
		"aggregated_clients":  aggregateResult.Clients,
	})
}

func TestKismetMonitorCapture(t *testing.T) {
	if os.Getenv("WIFIMAP_E2E_KISMET") != "1" {
		t.Skip("set WIFIMAP_E2E_KISMET=1 or run make e2e-kismet")
	}
	e := requireEnvironment(t)
	kismet := commandPath("kismet")
	if kismet == "" {
		t.Skip("kismet not installed")
	}
	if commandPath("iw") == "" || commandPath("ip") == "" {
		t.Skip("iw and ip are required for monitor mode")
	}

	base, monitorName, err := resolveKismetInterfaces(e)
	if err != nil {
		t.Fatal(err)
	}
	if base == e.LANIface || monitorName == e.LANIface {
		t.Fatalf("refusing to use LAN interface %s for monitor mode", e.LANIface)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	if routeIface := harness.DefaultRouteInterface(ctx, art); routeIface == base || routeIface == monitorName {
		t.Fatalf("refusing to monitor the default-route interface %s", routeIface)
	}
	modeIface := base
	if strings.EqualFold(harness.InterfaceType(ctx, art, monitorName), "monitor") {
		modeIface = monitorName
	}
	if modes := harness.AdapterModesFor(ctx, art, modeIface); len(modes) > 0 && !contains(modes, "monitor") {
		t.Fatalf("adapter %s does not advertise monitor mode: %v", modeIface, modes)
	}

	if !portAvailable("127.0.0.1:2501") {
		t.Skip("Kismet API port 2501 is already in use")
	}
	baseline := captureNetworkBaseline(t, ctx, e)
	monitor, err := harness.EnsureMonitorInterface(ctx, art, base, monitorName)
	if err != nil {
		t.Fatalf("monitor setup: %v", err)
	}
	defer func() {
		if err := monitor.Remove(context.Background(), art); err != nil {
			t.Errorf("remove monitor interface: %v", err)
		}
	}()
	runtime := startKismet(t, kismet, monitor.Name)
	defer runtime.Stop(t)

	if err := waitHTTPAuth(ctx, runtime.URL()+"/system/status.json", runtime.User, runtime.Pass, 30*time.Second); err != nil {
		t.Fatalf("Kismet API did not become ready: %v\n%s", err, runtime.Output.String())
	}
	aps, clients, err := waitKismetDevices(ctx, runtime, 45*time.Second, os.Getenv("WIFIMAP_E2E_ALLOW_EMPTY") != "1")
	if err != nil {
		t.Fatalf("wait for Kismet devices: %v\n%s", err, runtime.Output.String())
	}
	art.Logf("Kismet sees %d APs and %d clients on %s", aps, clients, monitor.Name)

	networkWatch := watchNetwork(ctx, e)
	dataDir := t.TempDir()
	duration := os.Getenv("WIFIMAP_E2E_KISMET_DURATION")
	if strings.TrimSpace(duration) == "" {
		duration = "20s"
	}
	result := runCLI(ctx, t, "", "scan",
		"--backend", "kismet",
		"--kismet", runtime.URL(),
		"--kismet-user", runtime.User,
		"--kismet-pass", runtime.Pass,
		"--gps", "mock",
		"--lat", "52.52",
		"--lon", "13.405",
		"--duration", duration,
		"--interval", "3s",
		"--data", dataDir,
		"--name", "e2e-kismet",
		"--json",
	)
	_ = art.Write("kismet-scan.stdout.json", []byte(result.Stdout))
	_ = art.Write("kismet-scan.stderr.txt", []byte(result.Stderr))
	if err := networkWatch.Stop(); err != nil {
		t.Fatalf("network was disrupted during capture: %v", err)
	}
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
	withClients := 0
	for _, batch := range scans {
		if batch.Origin != model.OriginKismet {
			t.Fatalf("batch origin = %q, want kismet", batch.Origin)
		}
		seenAPs := map[string]bool{}
		for _, ap := range batch.APs {
			if ap.BSSID == "" {
				t.Fatal("empty AP BSSID")
			}
			if seenAPs[ap.BSSID] {
				t.Fatalf("duplicate AP %s in one batch", ap.BSSID)
			}
			seenAPs[ap.BSSID] = true
			if ap.RSSIDBM != nil {
				withRSSI++
			}
		}
		for _, client := range batch.Clients {
			if client.MAC == "" {
				t.Fatal("empty client MAC")
			}
			withClients++
		}
	}
	if withRSSI == 0 {
		t.Fatal("Kismet scan produced no dBm RSSI values")
	}
	if os.Getenv("WIFIMAP_E2E_KISMET_REQUIRE_CLIENTS") == "1" && withClients == 0 {
		t.Fatalf("Kismet scan produced no clients (summary: %+v)", summary.Stats)
	}

	agg := runCLI(ctx, t, "", "aggregate", summary.SessionDir, "--data", dataDir, "--json")
	_ = art.Write("kismet-aggregate.stdout.json", []byte(agg.Stdout))
	if agg.ExitCode != 0 {
		t.Fatalf("aggregate failed (%d): %s", agg.ExitCode, strings.TrimSpace(agg.Stderr))
	}
	var aggregateResult struct {
		Path    string `json:"path"`
		APs     int    `json:"aps"`
		Clients int    `json:"clients"`
	}
	if err := json.Unmarshal([]byte(agg.Stdout), &aggregateResult); err != nil {
		t.Fatalf("decode aggregate summary: %v: %s", err, agg.Stdout)
	}
	if aggregateResult.APs == 0 || aggregateResult.Path == "" {
		t.Fatalf("unexpected aggregate result: %s", agg.Stdout)
	}
	if os.Getenv("WIFIMAP_E2E_KISMET_REQUIRE_CLIENTS") == "1" && aggregateResult.Clients == 0 {
		t.Fatalf("aggregate contains no clients: %s", agg.Stdout)
	}

	runtime.Stop(t)
	if err := monitor.Remove(context.Background(), art); err != nil {
		t.Fatalf("remove monitor interface: %v", err)
	}
	logFiles := kismetCaptureFiles(t, runtime.LogDir, runtime.Home)
	if len(logFiles) == 0 {
		t.Fatalf("Kismet produced no capture log in %s or %s", runtime.LogDir, runtime.Home)
	}
	var captureInfo []map[string]any
	var captureNames []string
	for _, path := range logFiles {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		captureNames = append(captureNames, filepath.Base(path))
		captureInfo = append(captureInfo, map[string]any{
			"name": filepath.Base(path),
			"size": info.Size(),
		})
	}
	_ = art.WriteJSON("kismet-capture.json", captureInfo)
	verifyNetworkBaseline(t, ctx, e, baseline)

	art.Result("TestKismetMonitorCapture", "pass", map[string]any{
		"session_id":          summary.SessionID,
		"scans":               summary.Stats.Scans,
		"observations":        summary.Stats.Observations,
		"client_observations": summary.Stats.ClientObservations,
		"with_rssi":           withRSSI,
		"with_clients":        withClients,
		"aggregated_aps":      aggregateResult.APs,
		"aggregated_clients":  aggregateResult.Clients,
		"base_interface":      base,
		"monitor_interface":   monitor.Name,
		"monitor_created":     monitor.Created,
		"monitor_was_up":      monitor.WasUp,
		"kismet_logs":         captureNames,
	})
}

func resolveKismetInterfaces(e *harness.Environment) (string, string, error) {
	base := strings.TrimSpace(os.Getenv("WIFIMAP_E2E_KISMET_BASE_IFACE"))
	monitor := strings.TrimSpace(os.Getenv("WIFIMAP_E2E_KISMET_IFACE"))
	if base == "" {
		base = strings.TrimSpace(os.Getenv("WIFIMAP_E2E_WIFI_IFACE"))
	}
	if base == "" && e != nil {
		base = e.WifiIface
	}
	if base == "" {
		return "", "", fmt.Errorf("no Kismet base interface; set WIFIMAP_E2E_KISMET_BASE_IFACE")
	}
	if monitor == "" && strings.HasSuffix(base, "mon") {
		base = strings.TrimSuffix(base, "mon")
	}
	return harness.ResolveMonitorInterface(base, monitor)
}

type kismetRuntime struct {
	cmd    *exec.Cmd
	port   int
	User   string
	Pass   string
	Home   string
	LogDir string
	Output *strings.Builder
}

func startKismet(t *testing.T, kismet, monitor string) *kismetRuntime {
	t.Helper()
	// Kismet reads its HTTP port from the global kismet_httpd.conf include and
	// does not reliably honour a later httpd_port override. Use the standard
	// port and skip earlier if another instance owns it.
	const port = 2501
	home := t.TempDir()
	logDir := t.TempDir()
	const user = "wifimap-e2e"
	const pass = "wifimap-e2e"

	baseConfig, err := os.ReadFile("/etc/kismet/kismet.conf")
	if err != nil {
		t.Fatalf("read Kismet base config: %v", err)
	}
	configPath := filepath.Join(home, "kismet.conf")
	config := string(baseConfig) +
		"\nhttpd_username=" + user +
		"\nhttpd_password=" + pass +
		"\nhttpd_bind_address=127.0.0.1" +
		"\nhttpd_port=" + fmt.Sprint(port) + "\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	var output strings.Builder
	cmd := exec.Command(kismet,
		"-c", monitor+":name=e2e",
		"-f", configPath,
		"--no-ncurses-wrapper",
		"--no-console-wrapper",
		"--homedir", home,
		"-T", "kismet,pcapng",
		"-p", logDir,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Kismet: %v", err)
	}
	return &kismetRuntime{
		cmd:    cmd,
		port:   port,
		User:   user,
		Pass:   pass,
		Home:   home,
		LogDir: logDir,
		Output: &output,
	}
}

func (k *kismetRuntime) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", k.port)
}

func (k *kismetRuntime) Stop(t *testing.T) {
	t.Helper()
	if k == nil || k.cmd == nil {
		return
	}
	stopProcessGroup(k.cmd)
	_ = art.Write("kismet.log", []byte(k.Output.String()))
	k.cmd = nil
}

func waitKismetDevices(ctx context.Context, runtime *kismetRuntime, timeout time.Duration, requireAPs bool) (int, int, error) {
	deadline := time.Now().Add(timeout)
	var lastAPs, lastClients int
	for {
		aps, clients, err := kismetDeviceCounts(ctx, runtime)
		if err == nil {
			lastAPs, lastClients = aps, clients
			if aps > 0 || !requireAPs {
				return aps, clients, nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return lastAPs, lastClients, err
			}
			if !requireAPs {
				return lastAPs, lastClients, nil
			}
			return lastAPs, lastClients, fmt.Errorf("no APs visible within %s", timeout)
		}
		select {
		case <-ctx.Done():
			return lastAPs, lastClients, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func kismetDeviceCounts(ctx context.Context, runtime *kismetRuntime) (int, int, error) {
	// Kismet's generic device dump is /devices/views/all/devices.json. The
	// /devices/all/... namespace belongs to wifimap's own REST subset, not real
	// Kismet.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, runtime.URL()+"/devices/views/all/devices.json", nil)
	if err != nil {
		return 0, 0, err
	}
	request.SetBasicAuth(runtime.User, runtime.Pass)
	response, err := (&http.Client{Timeout: 5 * time.Second}).Do(request)
	if err != nil {
		return 0, 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("Kismet devices HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 16*1024*1024))
	if err != nil {
		return 0, 0, err
	}
	var devices []map[string]any
	if len(strings.TrimSpace(string(data))) == 0 {
		return 0, 0, nil
	}
	if err := json.Unmarshal(data, &devices); err != nil {
		var wrapper struct {
			Devices []map[string]any `json:"devices"`
		}
		if wrapperErr := json.Unmarshal(data, &wrapper); wrapperErr != nil {
			return 0, 0, err
		}
		devices = wrapper.Devices
	}
	aps, clients := 0, 0
	for _, device := range devices {
		kind := strings.ToLower(fmt.Sprint(device["kismet.device.base.type"]))
		if strings.Contains(kind, "client") {
			clients++
			continue
		}
		if strings.Contains(kind, "ap") || strings.Contains(kind, "access point") {
			aps++
		}
	}
	return aps, clients, nil
}

func kismetCaptureFiles(t *testing.T, dirs ...string) []string {
	t.Helper()
	var result []string
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry == nil || entry.IsDir() {
				return nil
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".kismet") && !strings.HasSuffix(name, ".pcapng") {
				return nil
			}
			info, err := entry.Info()
			if err == nil && info.Size() > 0 {
				result = append(result, path)
			}
			return nil
		})
	}
	return result
}

type networkBaseline struct {
	Profiles string
	Status   string
	Routes   string
}

func captureNetworkBaseline(t *testing.T, ctx context.Context, e *harness.Environment) networkBaseline {
	t.Helper()
	return networkBaseline{
		Profiles: harness.CommandText(ctx, art, "nmcli", "-t", "-f", "NAME,UUID,TYPE", "connection", "show"),
		Status:   harness.CommandText(ctx, art, "nmcli", "-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device", "status"),
		Routes:   harness.CommandText(ctx, art, "ip", "route"),
	}
}

func verifyNetworkBaseline(t *testing.T, ctx context.Context, e *harness.Environment, before networkBaseline) {
	t.Helper()
	after := captureNetworkBaseline(t, ctx, e)
	_ = art.Write("nm-after.txt", []byte(after.Profiles+"\n---\n"+after.Status+"\n"))
	if !harness.ProfilesUnchanged(before.Profiles, after.Profiles) {
		t.Errorf("NetworkManager connection profiles changed during Kismet capture")
	}
	if nm := harness.CommandText(ctx, art, "systemctl", "is-active", "NetworkManager"); strings.TrimSpace(nm) != "active" {
		t.Errorf("NetworkManager is no longer active: %q", nm)
	}
	if !harness.LANConnected(ctx, art, e.LANIface) {
		t.Errorf("LAN interface %s is no longer connected", e.LANIface)
	}
	if !harness.HasDefaultRoute(ctx, art) {
		t.Errorf("default route disappeared during Kismet capture")
	}
}

type networkWatch struct {
	cancel context.CancelFunc
	err    chan error
	done   chan struct{}
}

func watchNetwork(parent context.Context, e *harness.Environment) *networkWatch {
	ctx, cancel := context.WithCancel(parent)
	watch := &networkWatch{
		cancel: cancel,
		err:    make(chan error, 1),
		done:   make(chan struct{}),
	}
	go func() {
		defer close(watch.done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				nm := harness.CommandText(ctx, art, "systemctl", "is-active", "NetworkManager")
				if ctx.Err() != nil {
					return
				}
				if strings.TrimSpace(nm) != "active" {
					watch.err <- fmt.Errorf("NetworkManager became %q", nm)
					return
				}
				connected := harness.LANConnected(ctx, art, e.LANIface)
				if ctx.Err() != nil {
					return
				}
				if !connected {
					watch.err <- fmt.Errorf("LAN interface %s disconnected", e.LANIface)
					return
				}
				hasRoute := harness.HasDefaultRoute(ctx, art)
				if ctx.Err() != nil {
					return
				}
				if !hasRoute {
					watch.err <- fmt.Errorf("default route disappeared")
					return
				}
			}
		}
	}()
	return watch
}

func (w *networkWatch) Stop() error {
	w.cancel()
	<-w.done
	select {
	case err := <-w.err:
		return err
	default:
		return nil
	}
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
		Scans              int64 `json:"scans"`
		Observations       int64 `json:"observations"`
		Clients            int64 `json:"clients"`
		ClientObservations int64 `json:"client_observations"`
		Fixes              int64 `json:"fixes"`
		Errors             int64 `json:"errors"`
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
