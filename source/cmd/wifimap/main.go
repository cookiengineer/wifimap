//go:build shumate

// Command wifimap is the GTK4 Wi-Fi mapping application.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wifimap/aggregate"
	"wifimap/assets"
	"wifimap/atlas"
	"wifimap/bindings/gtk4"
	"wifimap/bindings/shumate"
	"wifimap/model"
	"wifimap/store"
)

type appState struct {
	app      *gtk4.Application
	dataRoot string
	ctlPath  string

	backend     string
	gps         string
	duration    time.Duration
	kismetAddr  string
	kismetUser  string
	kismetPass  string
	lat         float64
	lon         float64
	scanOnStart bool

	mapWidget *shumate.Map
	overlay   *shumate.Overlay

	window       *gtk4.Window
	status       *gtk4.Label
	scanButton   *gtk4.Button
	sessionCombo *gtk4.ComboBoxText
	backendCombo *gtk4.ComboBoxText
	gpsCombo     *gtk4.ComboBoxText
	apList       *gtk4.ListBox
	apRows       []*gtk4.ListBoxRow

	sessions       []store.SessionInfo
	currentSession string
	knownSessions  map[string]bool
	estimates      []aggregate.APSummary

	scanCmd     *exec.Cmd
	scanOutput  bytes.Buffer
	scanError   bytes.Buffer
	scanning    bool
	scanStarted time.Time
	watch       uint
	refreshing  bool
	mu          sync.Mutex
}

func main() {
	dataRoot := flag.String("data", "", "data directory")
	atlasPath := flag.String("atlas", "", "local .pmtiles atlas")
	backend := flag.String("backend", "kismet", "scanner backend: kismet, nmcli, iw")
	gps := flag.String("gps", "gpsd", "GPS provider: gpsd, none")
	duration := flag.Duration("duration", 60*time.Second, "scan duration")
	kismetAddr := flag.String("kismet", "http://127.0.0.1:2501", "Kismet API address")
	kismetUser := flag.String("kismet-user", "", "Kismet username")
	kismetPass := flag.String("kismet-pass", "", "Kismet password")
	lat := flag.Float64("lat", 52.52, "initial latitude")
	lon := flag.Float64("lon", 13.405, "initial longitude")
	zoom := flag.Float64("zoom", 12, "initial zoom")
	wifiPath := flag.String("wifi", "", "initial aggregate wifi.json")
	scanOnStart := flag.Bool("scan-on-start", false, "start a scan when the window opens")
	flag.Parse()

	state := &appState{
		dataRoot:      store.New(*dataRoot).Root,
		backend:       *backend,
		gps:           *gps,
		duration:      *duration,
		kismetAddr:    *kismetAddr,
		kismetUser:    *kismetUser,
		kismetPass:    *kismetPass,
		lat:           *lat,
		lon:           *lon,
		scanOnStart:   *scanOnStart,
		knownSessions: map[string]bool{},
	}
	state.ctlPath = findCtl()

	var atlasServer *atlas.Server
	if *atlasPath != "" {
		server, err := atlas.Serve(*atlasPath, "127.0.0.1:0")
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap: atlas: %v\n", err)
			os.Exit(1)
		}
		atlasServer = server
		style, err := assets.ProtomapsStyle(server.TileURL, server.Atlas.MinZoom, server.Atlas.MaxZoom)
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap: style: %v\n", err)
			os.Exit(1)
		}
		state.mapWidget, err = shumate.NewMapWithStyle("protomaps", string(style))
		if err != nil {
			fmt.Fprintf(os.Stderr, "wifimap: %v\n", err)
			os.Exit(1)
		}
		state.overlay = shumate.NewOverlay(state.mapWidget)
		state.mapWidget.SetView(*lat, *lon, *zoom)
	}

	state.app = gtk4.ApplicationNew("de.cookiengineer.wifimap")
	var activated sync.Once
	state.app.OnActivate(func() {
		activated.Do(func() {
			state.buildWindow()
			if *wifiPath != "" {
				if err := state.loadWiFiFile(*wifiPath); err != nil {
					state.setStatus("error: " + err.Error())
				}
			} else if state.currentSession != "" {
				state.loadSession(state.currentSession)
			}
		})
	})
	code := state.app.Run([]string{os.Args[0]})
	if atlasServer != nil {
		_ = atlasServer.Close()
	}
	os.Exit(code)
}

func (a *appState) buildWindow() {
	header := gtk4.HeaderBarNew()
	title := gtk4.LabelNew("Wi-Fi Map")
	title.AddCSSClass("title")
	header.SetTitleWidget(&title.Widget)

	a.scanButton = gtk4.ButtonNewWithLabel("Scan")
	a.scanButton.OnClicked(a.toggleScan)
	header.PackEnd(&a.scanButton.Widget)

	a.status = gtk4.LabelNew("ready")
	a.status.SetXAlign(0)
	a.status.SetWrap(true)
	a.status.AddCSSClass("dim-label")
	header.PackEnd(&a.status.Widget)

	content := gtk4.BoxNew(gtk4.OrientationHorizontal, 0)
	sidebar := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	sidebar.SetSizeRequest(340, -1)
	sidebar.SetVExpand(true)
	sidebar.SetMarginTop(8)
	sidebar.SetMarginBottom(8)
	sidebar.SetMarginStart(8)
	sidebar.SetMarginEnd(8)

	sessionLabel := gtk4.LabelNew("Session")
	sessionLabel.SetXAlign(0)
	sidebar.Append(&sessionLabel.Widget)
	a.sessionCombo = gtk4.ComboBoxTextNew()
	a.sessionCombo.OnChanged(a.onSessionChanged)
	sidebar.Append(&a.sessionCombo.Widget)

	backendLabel := gtk4.LabelNew("Scanner")
	backendLabel.SetXAlign(0)
	sidebar.Append(&backendLabel.Widget)
	a.backendCombo = gtk4.ComboBoxTextNew()
	a.backendCombo.Append("kismet", "Kismet")
	a.backendCombo.Append("nmcli", "NetworkManager")
	a.backendCombo.Append("iw", "iw (root)")
	a.backendCombo.Append("mock", "Mock (development)")
	a.backendCombo.SetActive(indexOf([]string{"kismet", "nmcli", "iw", "mock"}, a.backend))
	a.backendCombo.OnChanged(func() { a.backend = a.backendCombo.GetActiveID() })
	sidebar.Append(&a.backendCombo.Widget)

	gpsLabel := gtk4.LabelNew("GPS")
	gpsLabel.SetXAlign(0)
	sidebar.Append(&gpsLabel.Widget)
	a.gpsCombo = gtk4.ComboBoxTextNew()
	a.gpsCombo.Append("gpsd", "gpsd")
	a.gpsCombo.Append("mock", "Mock (development)")
	a.gpsCombo.Append("none", "none")
	a.gpsCombo.SetActive(indexOf([]string{"gpsd", "mock", "none"}, a.gps))
	a.gpsCombo.OnChanged(func() { a.gps = a.gpsCombo.GetActiveID() })
	sidebar.Append(&a.gpsCombo.Widget)

	listLabel := gtk4.LabelNew("Access points")
	listLabel.SetXAlign(0)
	sidebar.Append(&listLabel.Widget)
	scrolled := gtk4.ScrolledWindowNew()
	scrolled.SetVExpand(true)
	scrolled.SetPolicy(gtk4.PolicyNever, gtk4.PolicyAutomatic)
	a.apList = gtk4.ListBoxNew()
	a.apList.SetSelectionMode(gtk4.SelectionSingle)
	a.apList.OnRowActivated(a.onAPSelected)
	scrolled.SetChild(&a.apList.Widget)
	sidebar.Append(&scrolled.Widget)

	content.Append(&sidebar.Widget)
	if a.mapWidget != nil {
		container := gtk4.OverlayNew()
		container.SetChild(a.mapWidget.Widget)
		container.AddOverlay(a.overlay.Widget)
		container.SetHExpand(true)
		container.SetVExpand(true)
		content.Append(&container.Widget)
	} else {
		missing := gtk4.LabelNew("No atlas selected.\nRun wifimap with --atlas <file.pmtiles>.")
		missing.SetWrap(true)
		missing.SetHExpand(true)
		missing.SetVExpand(true)
		content.Append(&missing.Widget)
	}

	a.window = gtk4.ApplicationWindowNew(a.app)
	a.window.SetTitle("Wi-Fi Map")
	a.window.SetDefaultSize(1200, 800)
	a.window.SetTitlebar(header)
	a.window.SetChild(&content.Widget)
	a.window.OnCloseRequest(func() bool {
		if a.watch != 0 {
			gtk4.TimeoutRemove(a.watch)
			a.watch = 0
		}
		if a.scanCmd != nil && a.scanCmd.Process != nil {
			_ = a.scanCmd.Process.Kill()
		}
		return false
	})
	a.refreshSessions()
	a.window.Present()
	if a.scanOnStart {
		gtk4.IdleAdd(a.startScan)
	}
}

func (a *appState) refreshSessions() {
	sessions, err := store.New(a.dataRoot).ListSessions()
	if err != nil {
		a.setStatus("sessions: " + err.Error())
		return
	}
	a.sessions = sessions
	a.knownSessions = map[string]bool{}
	for _, session := range sessions {
		a.knownSessions[session.ID] = true
	}
	a.refreshing = true
	defer func() { a.refreshing = false }()
	a.sessionCombo.RemoveAll()
	for _, session := range sessions {
		label := session.ID
		if session.Name != "" {
			label = session.Name + " · " + session.ID
		}
		a.sessionCombo.Append(session.ID, label)
	}
	if len(sessions) > 0 {
		last := sessions[len(sessions)-1]
		a.currentSession = last.ID
		a.sessionCombo.SetActive(len(sessions) - 1)
	}
}

func (a *appState) onSessionChanged() {
	id := a.sessionCombo.GetActiveID()
	if id == "" || a.refreshing {
		return
	}
	a.loadSession(id)
}

func (a *appState) loadSession(id string) {
	a.currentSession = id
	st := store.New(a.dataRoot)
	dir, err := st.FindSession(id)
	if err != nil {
		a.setStatus(err.Error())
		return
	}
	// Regenerate the aggregate for completed sessions. During a live scan the
	// file is still being written, so fall back to the previous wifi.json.
	if _, _, err := aggregate.WriteSession(dir); err != nil {
		if _, statErr := os.Stat(filepath.Join(dir, store.WifiFile)); statErr != nil {
			a.setStatus("aggregate: " + err.Error())
			return
		}
	}
	if err := a.loadWiFiFile(filepath.Join(dir, store.WifiFile)); err != nil {
		a.setStatus(err.Error())
		return
	}
	if fix, ok, err := store.LatestFix(dir); err == nil && ok {
		a.centerOn(fix.Lat, fix.Lon, 15)
	}
	a.currentSession = id
}

func (a *appState) loadWiFiFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var result aggregate.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	a.estimates = result.APs
	a.updateAPList(result.APs)
	if a.overlay != nil {
		a.overlay.Clear()
		for _, ap := range result.APs {
			if ap.Estimate == nil {
				continue
			}
			color := signalColor(ap)
			a.overlay.AddCircle(ap.Estimate.Lat, ap.Estimate.Lon, ap.Estimate.RadiusM, color, 2)
			a.overlay.AddPoint(ap.Estimate.Lat, ap.Estimate.Lon, color, 8)
		}
	}
	if a.currentSession != "" {
		if dir, err := store.New(a.dataRoot).FindSession(a.currentSession); err == nil {
			if fix, ok, err := store.LatestFix(dir); err == nil && ok {
				a.setPosition(fix)
			}
		}
	}
	a.setStatus(fmt.Sprintf("%d access points", len(result.APs)))
	return nil
}

func (a *appState) updateAPList(aps []aggregate.APSummary) {
	for _, row := range a.apRows {
		a.apList.Remove(row)
	}
	a.apRows = nil
	for _, ap := range aps {
		line := ap.SSID
		if line == "" {
			line = "(hidden)"
		}
		detail := ap.BSSID
		if ap.Best != nil {
			detail += fmt.Sprintf(" · %d dBm", ap.Best.RSSIDBM)
		}
		if ap.Estimate != nil {
			detail += fmt.Sprintf(" · ±%.0f m", ap.Estimate.RadiusM)
		}
		label := gtk4.LabelNew(line + "\n" + detail)
		label.SetXAlign(0)
		label.SetWrap(true)
		label.SetMarginTop(4)
		label.SetMarginBottom(4)
		label.SetMarginStart(6)
		label.SetMarginEnd(6)
		row := gtk4.ListBoxRowNew()
		row.SetChild(&label.Widget)
		a.apList.Append(row)
		a.apRows = append(a.apRows, row)
	}
}

func (a *appState) onAPSelected(row *gtk4.ListBoxRow) {
	if row == nil || row.Ptr() == nil {
		return
	}
	index := row.GetIndex()
	if index < 0 || index >= len(a.estimates) {
		return
	}
	ap := a.estimates[index]
	if ap.Estimate == nil {
		return
	}
	a.centerOn(ap.Estimate.Lat, ap.Estimate.Lon, 16)
	if ap.SSID != "" {
		a.setStatus(ap.SSID + " · " + ap.BSSID)
	}
}

func (a *appState) centerOn(lat, lon, zoom float64) {
	if a.mapWidget != nil {
		a.mapWidget.SetView(lat, lon, zoom)
	}
}

func (a *appState) setPosition(fix model.GPSFix) {
	if a.overlay == nil {
		return
	}
	radius := 25.0
	if fix.EPHM != nil && *fix.EPHM > 0 {
		radius = *fix.EPHM
	}
	a.overlay.SetPosition(true, fix.Lat, fix.Lon, radius)
}

func (a *appState) toggleScan() {
	if a.scanning {
		a.stopScan()
		return
	}
	a.startScan()
}

func (a *appState) startScan() {
	if a.scanCmd != nil {
		return
	}
	st := store.New(a.dataRoot)
	before, _ := st.ListSessions()
	a.knownSessions = map[string]bool{}
	for _, session := range before {
		a.knownSessions[session.ID] = true
	}

	args := []string{
		"scan",
		"--backend", a.backend,
		"--gps", a.gps,
		"--duration", a.duration.String(),
		"--interval", "3s",
		"--data", a.dataRoot,
		"--name", "GUI " + time.Now().Format("2006-01-02 15:04:05"),
		"--json",
	}
	if a.backend == "kismet" {
		args = append(args,
			"--kismet", a.kismetAddr,
			"--kismet-user", a.kismetUser,
			"--kismet-pass", a.kismetPass,
		)
	}
	if a.gps == "mock" {
		args = append(args,
			"--lat", fmt.Sprintf("%.7f", a.lat),
			"--lon", fmt.Sprintf("%.7f", a.lon),
		)
	}
	a.scanOutput.Reset()
	a.scanError.Reset()
	cmd := exec.Command(a.ctlPath, args...)
	cmd.Stdout = &a.scanOutput
	cmd.Stderr = &a.scanError
	if err := cmd.Start(); err != nil {
		a.setStatus("scan: " + err.Error())
		return
	}
	a.scanCmd = cmd
	a.scanning = true
	a.scanStarted = time.Now()
	a.scanButton.SetLabel("Stop")
	a.setStatus("scanning with " + a.backend + "...")
	a.watch = gtk4.TimeoutAdd(500, a.watchScan)
	go func() {
		err := cmd.Wait()
		gtk4.IdleAdd(func() { a.finishScan(err) })
	}()
}

func (a *appState) stopScan() {
	if a.scanCmd == nil || a.scanCmd.Process == nil {
		return
	}
	_ = a.scanCmd.Process.Signal(os.Interrupt)
	a.setStatus("stopping scan...")
}

func (a *appState) watchScan() {
	if !a.scanning {
		if a.watch != 0 {
			gtk4.TimeoutRemove(a.watch)
			a.watch = 0
		}
		return
	}
	st := store.New(a.dataRoot)
	sessions, err := st.ListSessions()
	if err != nil {
		return
	}
	for _, session := range sessions {
		if a.knownSessions[session.ID] {
			continue
		}
		a.knownSessions[session.ID] = true
		a.currentSession = session.ID
		a.setStatus("live: " + session.ID)
	}
	if a.currentSession == "" {
		return
	}
	dir, err := st.FindSession(a.currentSession)
	if err != nil {
		return
	}
	result, err := aggregate.AggregateSession(dir)
	if err == nil && len(result.APs) > 0 {
		a.estimates = result.APs
		a.updateAPList(result.APs)
		if a.overlay != nil {
			a.overlay.Clear()
			for _, ap := range result.APs {
				if ap.Estimate == nil {
					continue
				}
				color := signalColor(ap)
				a.overlay.AddCircle(ap.Estimate.Lat, ap.Estimate.Lon, ap.Estimate.RadiusM, color, 2)
				a.overlay.AddPoint(ap.Estimate.Lat, ap.Estimate.Lon, color, 8)
			}
		}
	}
	if fix, ok, err := store.LatestFix(dir); err == nil && ok {
		a.setPosition(fix)
		if a.mapWidget != nil {
			a.centerOn(fix.Lat, fix.Lon, 15)
		}
	}
}

func (a *appState) finishScan(waitErr error) {
	if a.watch != 0 {
		gtk4.TimeoutRemove(a.watch)
		a.watch = 0
	}
	a.scanning = false
	a.scanCmd = nil
	a.scanButton.SetLabel("Scan")
	if waitErr != nil {
		message := strings.TrimSpace(a.scanError.String())
		if message == "" {
			message = waitErr.Error()
		}
		a.setStatus("scan failed: " + lastLines(message, 3))
		return
	}
	var summary struct {
		SessionID  string `json:"session_id"`
		SessionDir string `json:"session_dir"`
		Stats      struct {
			Scans        int64 `json:"scans"`
			Observations int64 `json:"observations"`
		} `json:"stats"`
	}
	if err := json.Unmarshal([]byte(lastJSONLine(a.scanOutput.String())), &summary); err != nil {
		a.setStatus("scan finished, could not read summary")
		return
	}
	if summary.SessionID != "" {
		a.refreshSessions()
		a.loadSession(summary.SessionID)
	}
	a.setStatus(fmt.Sprintf("scan finished: %d APs in %d scans", summary.Stats.Observations, summary.Stats.Scans))
}

func (a *appState) setStatus(text string) {
	if a.status != nil {
		a.status.SetText(text)
	}
}

func findCtl() string {
	if value := os.Getenv("WIFIMAPCTL"); value != "" {
		return value
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "wifimapctl")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if path, err := exec.LookPath("wifimapctl"); err == nil {
		return path
	}
	return "wifimapctl"
}

func signalColor(ap aggregate.APSummary) shumate.Color {
	if ap.Best == nil {
		return shumate.Color{R: 0.2, G: 0.8, B: 0.4, A: 0.9}
	}
	switch {
	case ap.Best.RSSIDBM >= -55:
		return shumate.Color{R: 0.1, G: 0.9, B: 0.3, A: 0.95}
	case ap.Best.RSSIDBM >= -70:
		return shumate.Color{R: 0.95, G: 0.75, B: 0.1, A: 0.95}
	default:
		return shumate.Color{R: 0.9, G: 0.25, B: 0.2, A: 0.95}
	}
}

func indexOf(values []string, want string) int {
	for index, value := range values {
		if value == want {
			return index
		}
	}
	return 0
}

func lastJSONLine(value string) string {
	lines := strings.Split(strings.TrimSpace(value), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if strings.HasPrefix(line, "{") {
			return line
		}
	}
	return ""
}

func lastLines(value string, count int) string {
	lines := strings.Split(strings.TrimSpace(value), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, " | ")
}
