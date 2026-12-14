//go:build shumate

// Command wifimap is the GTK4 Wi-Fi mapping application.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"wifimap/aggregate"
	"wifimap/assets"
	"wifimap/atlas"
	"wifimap/bindings/gtk4"
	"wifimap/bindings/shumate"
	"wifimap/cache"
	"wifimap/cellmatch"
	appconfig "wifimap/config"
	"wifimap/geo"
	"wifimap/importer"
	"wifimap/kismetlaunch"
	"wifimap/location"
	"wifimap/model"
	"wifimap/osmtowers"
	"wifimap/positioning"
	"wifimap/scanner"
	"wifimap/store"
	"wifimap/systemd"
	"wifimap/towerfetch"
	"wifimap/wigleapi"
)

const (
	atlasFetchMinZoom = 6
	atlasFetchMaxZoom = 14
)

type appState struct {
	app        *gtk4.Application
	dataRoot   string
	cache      *cache.Cache
	cacheState *cache.State
	ctlPath    string

	backend         string
	gps             string
	gpsAddress      string
	duration        time.Duration
	kismetAddr      string
	kismetKey       string
	kismetUser      string
	kismetPass      string
	configPath      string
	config          *appconfig.Config
	protomapsInput  string
	lat             float64
	lon             float64
	initialZoom     float64
	scanOnStart     bool
	initialCity     string
	downloadOnStart bool
	initialAtlas    string
	initialPoints   string
	initialName     string
	pendingPoints   string

	mapWidget       *shumate.Map
	overlay         *shumate.Overlay
	pointsOverlay   *shumate.Overlay
	cellsOverlay    *shumate.Overlay
	mapHost         *gtk4.Box
	mapPlaceholder  *gtk4.Label
	mapAttached     bool
	atlasServer     *atlas.Server
	atlasPath       string
	activeAtlas     string
	activePoints    string
	activeArea      string
	atlasLabel      *gtk4.Label
	atlasCancel     context.CancelFunc
	atlasCombo      *gtk4.ComboBoxText
	atlasFiles      []string
	atlasInfos      []*atlas.Atlas
	atlasRefreshing bool

	cachedPoints      []cache.Point
	accessPoints      []cache.Point
	cellPoints        []cache.Point
	sessionCells      []cache.Point
	atlasTowers       []osmtowers.Tower
	cellLinks         []cellmatch.Link
	cellTowerRanges   map[string]float64
	cellLinksInView   int
	towerFetchMu      sync.Mutex
	towerFetching     map[string]bool
	towerFetchTried   map[string]bool
	pointsLabel       *gtk4.Label
	apCountLabel      *gtk4.Label
	signalRadiiSwitch *gtk4.Switch
	showCellsSwitch   *gtk4.Switch
	pointsInView      int
	cellsInView       int
	rangeCombo        *gtk4.ComboBoxText
	pointsTimer       uint
	lastViewport      geo.Bounds
	lastViewportValid bool
	origin            geo.Point
	hasOrigin         bool

	window       *gtk4.Window
	stack        *gtk4.Stack
	page         string
	status       *gtk4.Label
	scanButton   *gtk4.Button
	sessionCombo *gtk4.ComboBoxText
	modeLabel    *gtk4.Label
	apList       *gtk4.ListBox
	apRows       []*gtk4.ListBoxRow
	listAPs      []cache.Point

	cityEntry      *gtk4.Entry
	cityList       *gtk4.ListBox
	cityRows       []*gtk4.ListBoxRow
	cityResults    []assets.City
	selectedCity   *assets.City
	radiusCombo    *gtk4.ComboBoxText
	downloadButton *gtk4.Button
	importButton   *gtk4.Button
	wigleButton    *gtk4.Button
	selectedLabel  *gtk4.Label

	sessions       []store.SessionInfo
	currentSession string
	knownSessions  map[string]bool
	estimates      []aggregate.APSummary

	scanCmd        *exec.Cmd
	scanOutput     bytes.Buffer
	scanError      bytes.Buffer
	scanning       bool
	scanStarted    time.Time
	watch          uint
	refreshing     bool
	kismetOnline   bool
	kismetAuth     bool
	kismetChecking bool
	kismetTimer    uint
	kismetService  *systemd.Manager
	gpsService     *systemd.Manager
	kismetFallback *kismetlaunch.Runtime
	mu             sync.Mutex
}

func main() {
	dataRoot := flag.String("data", "", "data directory")
	cacheRoot := flag.String("cache", "", "cache directory (default: $XDG_CACHE_HOME/wifimap)")
	atlasPath := flag.String("atlas", "", "atlas path or cached .pmtiles basename")
	pointsPath := flag.String("points", "", "points file path or cached basename (default: atlas basename)")
	sessionName := flag.String("name", "", "scan session name (default: start time)")
	protomapsInput := flag.String("protomaps", "", "Protomaps PMTiles source URL (default: latest daily build)")
	backend := flag.String("backend", "kismet", "scanner backend: kismet, nmcli, iw")
	gps := flag.String("gps", "gpsd", "GPS provider: gpsd, auto, geoclue, none")
	gpsAddr := flag.String("gps-addr", "127.0.0.1:2947", "gpsd address")
	duration := flag.Duration("duration", 60*time.Second, "scan duration")
	configPath := flag.String("config", "", "settings file (default: $XDG_CONFIG_HOME/wifimap/settings.json)")
	kismetAddr := flag.String("kismet", "http://127.0.0.1:2501", "Kismet API address")
	kismetKey := flag.String("kismet-key", "", "Kismet API key")
	kismetUser := flag.String("kismet-user", "", "Kismet username")
	kismetPass := flag.String("kismet-pass", "", "Kismet password")
	lat := flag.Float64("lat", 52.52, "initial latitude")
	lon := flag.Float64("lon", 13.405, "initial longitude")
	zoom := flag.Float64("zoom", 12, "initial zoom")
	wifiPath := flag.String("wifi", "", "initial aggregate wifi.json")
	scanOnStart := flag.Bool("scan-on-start", false, "start a scan when the window opens")
	page := flag.String("page", "scan", "initial sidebar page: scan or atlas")
	initialCity := flag.String("city", "", "preselect a city in the Atlas tab")
	downloadOnStart := flag.Bool("download-on-start", false, "download the selected city atlas on startup")
	flag.Parse()

	cfg, cfgErr := appconfig.Load(*configPath)
	if cfgErr != nil {
		fmt.Fprintf(os.Stderr, "wifimap: settings: %v\n", cfgErr)
		defaults := appconfig.Default()
		cfg = &defaults
	}
	if *configPath == "" {
		*configPath = appconfig.Path()
	}
	if *kismetAddr == "http://127.0.0.1:2501" && cfg.Kismet.Address != "" {
		*kismetAddr = cfg.Kismet.Address
	}
	if *kismetKey == "" {
		*kismetKey = cfg.Kismet.APIKey
	}
	if *kismetUser == "" {
		*kismetUser = cfg.Kismet.User
	}
	if *kismetPass == "" {
		*kismetPass = cfg.Kismet.Password
	}
	if *protomapsInput == "" {
		*protomapsInput = cfg.Protomaps.Source
	}
	if *backend == "kismet" && cfg.Scan.Backend != "" && cfg.Scan.Backend != "mock" {
		*backend = cfg.Scan.Backend
	}
	if *gps == "gpsd" && cfg.Scan.GPS != "" {
		if cfg.Scan.GPS == "mock" {
			*gps = "gpsd"
		} else {
			*gps = cfg.Scan.GPS
		}
	}
	if *gpsAddr == "127.0.0.1:2947" && cfg.Scan.GPSAddress != "" {
		*gpsAddr = cfg.Scan.GPSAddress
	}

	cacheStore := cache.New(*cacheRoot)
	_ = cacheStore.EnsureDirs()
	if moved, err := cacheStore.MigrateAtlases(store.New(*dataRoot).Root); err != nil {
		fmt.Fprintf(os.Stderr, "wifimap: cache migration: %v\n", err)
	} else if moved > 0 {
		fmt.Fprintf(os.Stderr, "wifimap: moved %d atlas file(s) into %s\n", moved, cacheStore.AtlasesDir())
	}

	state := &appState{
		dataRoot:        store.New(*dataRoot).Root,
		cache:           cacheStore,
		cacheState:      cacheStore.LoadState(),
		backend:         *backend,
		gps:             *gps,
		gpsAddress:      *gpsAddr,
		duration:        *duration,
		kismetAddr:      *kismetAddr,
		kismetKey:       *kismetKey,
		kismetUser:      *kismetUser,
		kismetPass:      *kismetPass,
		configPath:      *configPath,
		config:          cfg,
		protomapsInput:  *protomapsInput,
		lat:             *lat,
		lon:             *lon,
		initialZoom:     *zoom,
		scanOnStart:     *scanOnStart,
		page:            *page,
		initialCity:     *initialCity,
		downloadOnStart: *downloadOnStart,
		initialAtlas:    *atlasPath,
		initialPoints:   *pointsPath,
		initialName:     *sessionName,
		pendingPoints:   *pointsPath,
		kismetService:   systemd.New("kismet.service"),
		gpsService:      systemd.New("gpsd.service"),
		knownSessions:   map[string]bool{},
		cellTowerRanges: map[string]float64{},
		towerFetching:   map[string]bool{},
		towerFetchTried: map[string]bool{},
	}
	if runtime, err := kismetlaunch.LoadRuntime(""); err == nil && runtime != nil {
		if state.kismetUser == "" {
			state.kismetUser = runtime.Username
		}
		if state.kismetPass == "" {
			state.kismetPass = runtime.Password
		}
		if state.kismetAddr == "http://127.0.0.1:2501" && runtime.Address != "" {
			state.kismetAddr = runtime.Address
		}
		state.kismetFallback = runtime
	}
	state.ctlPath = findCtl()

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
				state.loadSession(state.currentSession, false)
			}
		})
	})
	code := state.app.Run([]string{os.Args[0]})
	if state.atlasServer != nil {
		_ = state.atlasServer.Close()
	}
	os.Exit(code)
}

func (a *appState) buildWindow() {
	header := gtk4.HeaderBarNew()
	title := gtk4.LabelNew("Wi-Fi Map")
	title.AddCSSClass("title")
	header.SetTitleWidget(&title.Widget)

	a.scanButton = gtk4.ButtonNewWithLabel("Scan Wi-Fi")
	a.scanButton.OnClicked(a.toggleScan)
	importButton := gtk4.ButtonNewWithLabel("Import")
	importButton.SetTooltip("Import Android JSONL, WiGLE CSV, or zip archives")
	importButton.OnClicked(a.showImportScans)
	settingsButton := gtk4.ButtonNewWithLabel("Settings")
	settingsButton.OnClicked(a.showSettings)
	header.PackEnd(&importButton.Widget)
	header.PackEnd(&a.scanButton.Widget)
	header.PackEnd(&settingsButton.Widget)

	content := gtk4.PanedNew(gtk4.OrientationHorizontal)
	sidebar := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	sidebar.SetSizeRequest(390, -1)
	sidebar.SetHExpand(false)
	sidebar.SetVExpand(true)
	sidebar.SetMarginTop(8)
	sidebar.SetMarginBottom(8)
	sidebar.SetMarginStart(8)
	sidebar.SetMarginEnd(8)

	stack := gtk4.StackNew()
	stack.SetVExpand(true)
	stack.SetVHomogeneous(false)
	a.stack = stack
	switcher := gtk4.StackSwitcherNew()
	switcher.SetStack(stack)
	sidebar.Append(&switcher.Widget)
	sidebar.Append(&stack.Widget)

	statusBox := gtk4.BoxNew(gtk4.OrientationVertical, 0)
	statusBox.SetSizeRequest(-1, 64)
	statusBox.SetVExpand(false)
	statusBox.SetMarginTop(4)
	a.status = gtk4.LabelNew("ready")
	a.status.SetXAlign(0)
	a.status.SetVAlign(gtk4.AlignStart)
	a.status.SetWrap(true)
	a.status.SetMaxWidthChars(42)
	a.status.AddCSSClass("dim-label")
	statusBox.Append(&a.status.Widget)
	sidebar.Append(&statusBox.Widget)

	scanPage := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	sessionLabel := gtk4.LabelNew("Session")
	sessionLabel.SetXAlign(0)
	scanPage.Append(&sessionLabel.Widget)
	a.sessionCombo = gtk4.ComboBoxTextNew()
	a.sessionCombo.OnChanged(a.onSessionChanged)
	scanPage.Append(&a.sessionCombo.Widget)

	a.modeLabel = gtk4.LabelNew("")
	a.modeLabel.SetXAlign(0)
	a.modeLabel.SetWrap(true)
	a.modeLabel.SetMaxWidthChars(42)
	a.modeLabel.AddCSSClass("dim-label")
	scanPage.Append(&a.modeLabel.Widget)

	listRow := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	listLabel := gtk4.LabelNew("Distance to Access Points")
	listLabel.SetXAlign(0)
	listLabel.SetHExpand(true)
	a.rangeCombo = gtk4.ComboBoxTextNew()
	for _, option := range []struct {
		id    string
		label string
	}{
		{"100", "100 m"},
		{"250", "250 m"},
		{"500", "500 m"},
		{"1000", "1 km"},
		{"2500", "2.5 km"},
		{"5000", "5 km"},
		{"10000", "10 km"},
	} {
		a.rangeCombo.Append(option.id, option.label)
	}
	a.rangeCombo.SetActive(2)
	a.rangeCombo.OnChanged(a.onRangeChanged)
	listRow.Append(&listLabel.Widget)
	listRow.Append(&a.rangeCombo.Widget)
	scanPage.Append(&listRow.Widget)

	a.apCountLabel = gtk4.LabelNew("No access points")
	a.apCountLabel.SetXAlign(0)
	a.apCountLabel.SetWrap(true)
	a.apCountLabel.SetMaxWidthChars(42)
	a.apCountLabel.AddCSSClass("dim-label")
	scanPage.Append(&a.apCountLabel.Widget)

	cellsRow := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	cellsLabel := gtk4.LabelNew("Show GSM/LTE towers")
	cellsLabel.SetXAlign(0)
	cellsLabel.SetHExpand(true)
	a.showCellsSwitch = gtk4.SwitchNew()
	a.showCellsSwitch.SetActive(true)
	a.showCellsSwitch.OnActivate(func() {
		a.lastViewportValid = false
		a.updatePointsOverlay()
	})
	cellsRow.Append(&cellsLabel.Widget)
	cellsRow.Append(&a.showCellsSwitch.Widget)
	scanPage.Append(&cellsRow.Widget)

	scrolled := gtk4.ScrolledWindowNew()
	scrolled.SetVExpand(true)
	scrolled.SetPolicy(gtk4.PolicyNever, gtk4.PolicyAutomatic)
	a.apList = gtk4.ListBoxNew()
	a.apList.SetSelectionMode(gtk4.SelectionSingle)
	a.apList.OnRowActivated(a.onAPSelected)
	scrolled.SetChild(&a.apList.Widget)
	scanPage.Append(&scrolled.Widget)
	stack.AddTitled(&scanPage.Widget, "scan", "Scan")
	a.updateModeLabel()

	atlasPage := a.buildAtlasPage()
	stack.AddTitled(&atlasPage.Widget, "atlas", "Atlas")
	if a.page == "atlas" {
		stack.SetVisibleChildName("atlas")
	}

	content.SetStartChild(&sidebar.Widget)
	content.SetPosition(390)
	content.SetResizeStartChild(false)
	content.SetResizeEndChild(true)
	content.SetShrinkStartChild(false)
	content.SetShrinkEndChild(true)
	a.mapHost = gtk4.BoxNew(gtk4.OrientationVertical, 0)
	a.mapHost.SetHExpand(true)
	a.mapHost.SetVExpand(true)
	a.mapPlaceholder = gtk4.LabelNew("Select a European city in the Atlas tab, or import a .pmtiles file.")
	a.mapPlaceholder.SetWrap(true)
	a.mapPlaceholder.SetHExpand(true)
	a.mapPlaceholder.SetVExpand(true)
	a.mapHost.Append(&a.mapPlaceholder.Widget)
	a.refreshAtlases("")
	if path, err := a.initialAtlasPath(); err != nil {
		a.setStatus("atlas: " + err.Error())
	} else if path != "" {
		if err := a.loadAtlas(path, a.initialPoints, true); err != nil {
			a.setStatus("atlas: " + err.Error())
		}
	}
	if a.mapWidget != nil {
		a.attachMap()
	}
	content.SetEndChild(&a.mapHost.Widget)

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
		if a.atlasCancel != nil {
			a.atlasCancel()
		}
		if a.kismetTimer != 0 {
			gtk4.TimeoutRemove(a.kismetTimer)
			a.kismetTimer = 0
		}
		if a.pointsTimer != 0 {
			gtk4.TimeoutRemove(a.pointsTimer)
			a.pointsTimer = 0
		}
		a.saveCacheState()
		if a.kismetFallback != nil {
			runtime := a.kismetFallback
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = kismetlaunch.Stop(ctx, "", runtime)
			}()
		}
		return false
	})
	a.refreshSessions()
	a.window.Present()
	a.updateScanButton()
	a.pollKismet()
	a.kismetTimer = gtk4.TimeoutAdd(3000, a.pollKismet)
	a.pointsTimer = gtk4.TimeoutAdd(400, a.onViewportTick)
	if a.initialCity != "" {
		a.cityEntry.SetText(a.initialCity)
		a.onCitySearch()
		a.selectFirstCity()
	}
	if a.scanOnStart {
		gtk4.IdleAdd(a.toggleScan)
	}
	if a.downloadOnStart {
		gtk4.IdleAdd(a.downloadAtlas)
	}
}

func (a *appState) selectFirstCity() {
	if len(a.cityResults) == 0 {
		return
	}
	city := a.cityResults[0]
	a.selectedCity = &city
	a.selectedLabel.SetText(fmt.Sprintf("%s, %s · %.5f, %.5f", city.Name, city.Country, city.Latitude, city.Longitude))
	a.updateAtlasButton()
	a.setStatus(fmt.Sprintf("selected %s, %s", city.Name, city.Country))
	a.maybeLoadCachedAtlas()
}

func (a *appState) buildAtlasPage() *gtk4.Box {
	page := gtk4.BoxNew(gtk4.OrientationVertical, 8)

	installedLabel := gtk4.LabelNew("Installed atlases")
	installedLabel.SetXAlign(0)
	page.Append(&installedLabel.Widget)
	a.atlasCombo = gtk4.ComboBoxTextNew()
	a.atlasCombo.OnChanged(a.onAtlasChanged)
	page.Append(&a.atlasCombo.Widget)

	searchLabel := gtk4.LabelNew("European city")
	searchLabel.SetXAlign(0)
	page.Append(&searchLabel.Widget)
	a.cityEntry = gtk4.EntryNew()
	a.cityEntry.SetPlaceholder("Search Amsterdam, Berlin, …")
	a.cityEntry.OnChanged(a.onCitySearch)
	page.Append(&a.cityEntry.Widget)

	scrolled := gtk4.ScrolledWindowNew()
	scrolled.SetSizeRequest(-1, 240)
	scrolled.SetPolicy(gtk4.PolicyNever, gtk4.PolicyAutomatic)
	a.cityList = gtk4.ListBoxNew()
	a.cityList.SetSelectionMode(gtk4.SelectionSingle)
	a.cityList.OnRowActivated(a.onCitySelected)
	scrolled.SetChild(&a.cityList.Widget)
	page.Append(&scrolled.Widget)

	a.selectedLabel = gtk4.LabelNew("No city selected")
	a.selectedLabel.SetXAlign(0)
	a.selectedLabel.SetWrap(true)
	a.selectedLabel.SetMaxWidthChars(42)
	page.Append(&a.selectedLabel.Widget)

	radiusLabel := gtk4.LabelNew("Download radius")
	radiusLabel.SetXAlign(0)
	page.Append(&radiusLabel.Widget)
	a.radiusCombo = gtk4.ComboBoxTextNew()
	for _, km := range []int{5, 10, 15, 25, 50} {
		a.radiusCombo.Append(fmt.Sprint(km), fmt.Sprintf("%d km", km))
	}
	a.radiusCombo.SetActive(2)
	a.radiusCombo.OnChanged(a.onRadiusChanged)
	page.Append(&a.radiusCombo.Widget)

	radiiRow := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	radiiLabel := gtk4.LabelNew("Signal-strength radii (zoom in)")
	radiiLabel.SetXAlign(0)
	radiiLabel.SetHExpand(true)
	a.signalRadiiSwitch = gtk4.SwitchNew()
	a.signalRadiiSwitch.SetActive(true)
	a.signalRadiiSwitch.OnActivate(func() {
		a.lastViewportValid = false
		a.updatePointsOverlay()
	})
	radiiRow.Append(&radiiLabel.Widget)
	radiiRow.Append(&a.signalRadiiSwitch.Widget)
	page.Append(&radiiRow.Widget)

	buttons := gtk4.BoxNew(gtk4.OrientationHorizontal, 6)
	a.downloadButton = gtk4.ButtonNewWithLabel("Download atlas")
	a.downloadButton.OnClicked(a.downloadAtlas)
	buttons.Append(&a.downloadButton.Widget)
	a.importButton = gtk4.ButtonNewWithLabel("Import .pmtiles")
	a.importButton.OnClicked(a.importAtlas)
	buttons.Append(&a.importButton.Widget)
	page.Append(&buttons.Widget)

	wigleRow := gtk4.BoxNew(gtk4.OrientationHorizontal, 6)
	a.wigleButton = gtk4.ButtonNewWithLabel("Download WiGLE data")
	a.wigleButton.OnClicked(a.downloadWigleData)
	wigleRow.Append(&a.wigleButton.Widget)
	refreshPointsButton := gtk4.ButtonNewWithLabel("Refresh Wi-Fi points")
	refreshPointsButton.OnClicked(a.refreshPointsCache)
	wigleRow.Append(&refreshPointsButton.Widget)
	page.Append(&wigleRow.Widget)

	a.atlasLabel = gtk4.LabelNew("No atlas loaded")
	a.atlasLabel.SetXAlign(0)
	a.atlasLabel.SetWrap(true)
	a.atlasLabel.SetMaxWidthChars(42)
	page.Append(&a.atlasLabel.Widget)

	a.pointsLabel = gtk4.LabelNew("Wi-Fi points: none cached")
	a.pointsLabel.SetXAlign(0)
	a.pointsLabel.SetWrap(true)
	a.pointsLabel.SetMaxWidthChars(42)
	a.pointsLabel.AddCSSClass("dim-label")
	page.Append(&a.pointsLabel.Widget)

	attribution := gtk4.LabelNew(assets.CityAttribution)
	attribution.SetXAlign(0)
	attribution.SetWrap(true)
	attribution.AddCSSClass("dim-label")
	page.Append(&attribution.Widget)

	a.onCitySearch()
	return page
}

func (a *appState) onCitySearch() {
	if a.cityList == nil {
		return
	}
	a.cityResults = assets.SearchCities(a.cityEntry.GetText(), 40)
	for _, row := range a.cityRows {
		a.cityList.Remove(row)
	}
	a.cityRows = nil
	for _, city := range a.cityResults {
		text := a.cityRowText(city)
		label := gtk4.LabelNew(text)
		label.SetXAlign(0)
		label.SetWrap(true)
		label.SetMaxWidthChars(42)
		label.SetMarginTop(3)
		label.SetMarginBottom(3)
		label.SetMarginStart(6)
		label.SetMarginEnd(6)
		row := gtk4.ListBoxRowNew()
		row.SetChild(&label.Widget)
		a.cityList.Append(row)
		a.cityRows = append(a.cityRows, row)
	}
}

func (a *appState) onCitySelected(row *gtk4.ListBoxRow) {
	if row == nil || row.Ptr() == nil {
		return
	}
	index := row.GetIndex()
	if index < 0 || index >= len(a.cityResults) {
		return
	}
	city := a.cityResults[index]
	a.selectedCity = &city
	a.selectedLabel.SetText(fmt.Sprintf("%s, %s · %.5f, %.5f", city.Name, city.Country, city.Latitude, city.Longitude))
	a.updateAtlasButton()
	a.setStatus(fmt.Sprintf("selected %s, %s", city.Name, city.Country))
	a.maybeLoadCachedAtlas()
}

func (a *appState) onRadiusChanged() {
	a.onCitySearch()
	a.updateAtlasButton()
	a.maybeLoadCachedAtlas()
}

func (a *appState) selectedBounds() (geo.Bounds, bool) {
	if a.selectedCity == nil {
		return geo.Bounds{}, false
	}
	return geo.BoundsAround(geo.Point{Lat: a.selectedCity.Latitude, Lon: a.selectedCity.Longitude}, a.selectedRadiusMeters()), true
}

func (a *appState) cachedAtlasForSelection() *atlas.Atlas {
	bounds, ok := a.selectedBounds()
	if !ok {
		return nil
	}
	return smallestCoveringAtlas(a.atlasInfos, bounds)
}

func smallestCoveringAtlas(atlases []*atlas.Atlas, bounds geo.Bounds) *atlas.Atlas {
	var best *atlas.Atlas
	for _, candidate := range atlases {
		if candidate == nil || !atlas.Covers(candidate, bounds) {
			continue
		}
		if best == nil || atlasBoundsArea(candidate.BBox) < atlasBoundsArea(best.BBox) {
			best = candidate
		}
	}
	return best
}

func atlasBoundsArea(bounds geo.Bounds) float64 {
	return (bounds.Max.Lat - bounds.Min.Lat) * (bounds.Max.Lon - bounds.Min.Lon)
}

func (a *appState) cityRowText(city assets.City) string {
	bounds := geo.BoundsAround(geo.Point{Lat: city.Latitude, Lon: city.Longitude}, a.selectedRadiusMeters())
	title := fmt.Sprintf("%s, %s", city.Name, city.Country)
	if cached := smallestCoveringAtlas(a.atlasInfos, bounds); cached != nil {
		return fmt.Sprintf("%s\nDownloaded · %.2f MB", title, float64(cached.SizeBytes)/1e6)
	}
	plan := atlas.MakePlan(bounds, atlasFetchMinZoom, atlasFetchMaxZoom)
	return fmt.Sprintf("%s\n~%.2f MB", title, float64(plan.EstimatedBytes)/1e6)
}

func (a *appState) updateAtlasButton() {
	if a.downloadButton == nil {
		return
	}
	if a.selectedCity == nil {
		a.downloadButton.SetLabel("Download atlas")
		return
	}
	if cached := a.cachedAtlasForSelection(); cached != nil {
		a.downloadButton.SetLabel("Show cached atlas")
	} else {
		a.downloadButton.SetLabel("Download atlas")
	}
}

func (a *appState) maybeLoadCachedAtlas() {
	cached := a.cachedAtlasForSelection()
	if cached == nil {
		return
	}
	if filepath.Clean(cached.Path) != filepath.Clean(a.activeAtlas) {
		if err := a.loadAtlas(cached.Path, "", false); err != nil {
			a.setStatus("atlas: " + err.Error())
			return
		}
		a.setStatus("using cached atlas: " + filepath.Base(cached.Path))
	}
	a.focusSelectedCity()
}

func (a *appState) focusSelectedCity() {
	bounds, ok := a.selectedBounds()
	if !ok {
		return
	}
	a.fitAtlasBounds(bounds)
	a.lastViewportValid = false
}

func (a *appState) updateModeLabel() {
	if a.modeLabel == nil {
		return
	}
	a.modeLabel.SetText(scannerDisplayName(a.backend) + " · " + gpsDisplayName(a.gps))
}

func scannerDisplayName(value string) string {
	switch value {
	case "kismet":
		return "Kismet"
	case "nmcli":
		return "NetworkManager"
	case "iw":
		return "iw"
	case "mock":
		return "Mock"
	default:
		return value
	}
}

func gpsDisplayName(value string) string {
	switch value {
	case "gpsd":
		return "gpsd"
	case "auto":
		return "Auto GPS"
	case "geoclue", "geoclue2":
		return "GeoClue2"
	case "none":
		return "No GPS"
	default:
		return value
	}
}

func (a *appState) selectedRangeMeters() float64 {
	if a.rangeCombo == nil {
		return 500
	}
	switch a.rangeCombo.GetActiveID() {
	case "100":
		return 100
	case "250":
		return 250
	case "500":
		return 500
	case "1000":
		return 1000
	case "2500":
		return 2500
	case "5000":
		return 5000
	case "10000":
		return 10000
	default:
		return 500
	}
}

func (a *appState) onRangeChanged() {
	a.updateAPList()
}

func (a *appState) selectedRadiusMeters() float64 {
	kilometres := []int{5, 10, 15, 25, 50}
	index := a.radiusCombo.GetActive()
	if index < 0 || index >= len(kilometres) {
		index = 2
	}
	return float64(kilometres[index] * 1000)
}

func (a *appState) downloadAtlas() {
	if a.selectedCity == nil {
		a.setStatus("select a city first")
		return
	}
	city := *a.selectedCity
	bounds := geo.BoundsAround(geo.Point{Lat: city.Latitude, Lon: city.Longitude}, a.selectedRadiusMeters())
	if cached := a.cachedAtlasForSelection(); cached != nil {
		a.pendingPoints = ""
		if filepath.Clean(cached.Path) != filepath.Clean(a.activeAtlas) {
			if err := a.loadAtlas(cached.Path, "", false); err != nil {
				a.setStatus("atlas: " + err.Error())
				return
			}
		}
		a.focusSelectedCity()
		a.setStatus("using cached atlas: " + filepath.Base(cached.Path))
		return
	}
	bbox := fmt.Sprintf("%.6f,%.6f,%.6f,%.6f", bounds.Min.Lon, bounds.Min.Lat, bounds.Max.Lon, bounds.Max.Lat)
	area := slug(city.Name + "-" + city.CountryCC)
	radiusKM := int(a.selectedRadiusMeters() / 1000)
	output := a.cache.AtlasPathForArea(fmt.Sprintf("%s-%dkm", area, radiusKM))
	a.pendingPoints = ""
	a.downloadButton.SetSensitive(false)
	a.importButton.SetSensitive(false)
	a.atlasLabel.SetText(fmt.Sprintf("downloading %s (%s)", city.Name, bbox))
	a.setStatus("downloading atlas for " + city.Name + "...")

	ctx, cancel := context.WithCancel(context.Background())
	a.atlasCancel = cancel
	go func() {
		source := a.protomapsInput
		var err error
		if source == "" {
			source, err = latestProtomapsURL(ctx)
			if err != nil {
				gtk4.IdleAdd(func() { a.finishAtlasFetch(nil, err) })
				return
			}
		}
		result, err := atlas.Fetch(ctx, atlas.FetchOptions{
			Input:     source,
			Output:    output,
			BBox:      bbox,
			MinZoom:   atlasFetchMinZoom,
			MaxZoom:   atlasFetchMaxZoom,
			Threads:   4,
			Overfetch: 0.05,
			DryRun:    false,
			Logger:    nil,
		})
		gtk4.IdleAdd(func() { a.finishAtlasFetch(result, err) })
	}()
}

func (a *appState) finishAtlasFetch(result *atlas.Atlas, err error) {
	a.downloadButton.SetSensitive(true)
	a.importButton.SetSensitive(true)
	a.atlasCancel = nil
	if err != nil {
		a.setStatus("atlas download failed: " + err.Error())
		a.atlasLabel.SetText("download failed")
		return
	}
	if result == nil {
		a.setStatus("atlas download returned no atlas")
		return
	}
	a.refreshAtlases(result.Path)
	if err := a.loadAtlas(result.Path, "", false); err != nil {
		a.setStatus("atlas loaded but map failed: " + err.Error())
		return
	}
	a.focusSelectedCity()
	a.refreshPointsCache()
	a.setStatus("atlas ready: " + result.Name)
	a.ensureAtlasTowers(cache.AreaName(result.Path), result.BBox, result.Path, true)
}

func (a *appState) downloadWigleData() {
	if a.selectedCity == nil {
		a.setStatus("select a city first")
		return
	}
	if a.config.Wigle.APIName == "" || a.config.Wigle.APIToken == "" {
		a.setStatus("configure the WiGLE account in Settings first")
		return
	}
	city := *a.selectedCity
	bounds := geo.BoundsAround(geo.Point{Lat: city.Latitude, Lon: city.Longitude}, a.selectedRadiusMeters())
	output := filepath.Join(a.dataRoot, "wigle", "raw", slug(city.Name+"-"+city.CountryCC)+".json")
	a.wigleButton.SetSensitive(false)
	a.setStatus("downloading WiGLE data for " + city.Name + "...")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		client := wigleapi.New(a.config.Wigle.APIName, a.config.Wigle.APIToken)
		dataset, err := wigleapi.Pull(ctx, client, wigleapi.PullOptions{
			BBox:        bounds,
			OnlyMine:    true,
			MaxNetworks: 3000,
			MaxDetails:  100,
			DetailDelay: 300 * time.Millisecond,
			RetryDelay:  10 * time.Second,
			MaxRetries:  2,
		})
		if err == nil {
			err = dataset.Save(output)
		}
		gtk4.IdleAdd(func() { a.finishWigleDownload(dataset, err) })
	}()
}

func (a *appState) finishWigleDownload(dataset *wigleapi.Dataset, err error) {
	a.wigleButton.SetSensitive(true)
	if err != nil {
		a.setStatus("WiGLE download failed: " + err.Error())
		return
	}
	db, loadErr := positioning.LoadDataDir(a.dataRoot)
	if loadErr != nil {
		db = positioning.NewDB()
	}
	incoming := dataset.PositioningDB()
	for _, network := range incoming.APs {
		db.AddNetworks([]positioning.NetworkRecord{network})
	}
	for _, fingerprint := range incoming.Fingerprints {
		db.AddFingerprint(fingerprint)
	}
	if err := positioning.WriteDataDir(a.dataRoot, db); err != nil {
		a.setStatus("WiGLE seed: " + err.Error())
		return
	}
	if a.activeAtlas != "" {
		a.refreshPointsCache()
	}
	a.setStatus(fmt.Sprintf("WiGLE seeded: %d APs, %d fingerprints", len(db.APs), len(db.Fingerprints)))
}

func (a *appState) importAtlas() {
	dialog := gtk4.FileDialogNew()
	dialog.SetTitle("Import PMTiles atlas")
	dialog.SetAcceptLabel("Import")
	dialog.Open(a.window, func(path string, errMessage string) {
		if errMessage != "" {
			a.setStatus("import: " + errMessage)
			return
		}
		if path == "" {
			return
		}
		dest := filepath.Join(a.cache.AtlasesDir(), filepath.Base(path))
		if filepath.Clean(path) != filepath.Clean(dest) {
			if err := copyFile(path, dest); err != nil {
				a.setStatus("import: " + err.Error())
				return
			}
		}
		a.refreshAtlases(dest)
		if err := a.loadAtlas(dest, "", false); err != nil {
			a.setStatus("import: " + err.Error())
			return
		}
		a.refreshPointsCache()
		a.setStatus("imported " + filepath.Base(path))
	})
}

type importFileRow struct {
	path   string
	status *gtk4.Label
	done   bool
	failed bool
}

type importDialog struct {
	app          *appState
	window       *gtk4.Window
	list         *gtk4.ListBox
	rows         []*importFileRow
	selectButton *gtk4.Button
	startButton  *gtk4.Button
	cancelButton *gtk4.Button
	progress     *gtk4.ProgressBar
	summary      *gtk4.Label
	running      bool
	done         bool
	cancel       context.CancelFunc
	lastSession  string
}

func (a *appState) showImportScans() {
	dialog := &importDialog{app: a, window: gtk4.WindowNew()}
	dialog.build()
	dialog.window.Present()
}

func (d *importDialog) build() {
	d.window.SetTitle("Import scan data")
	d.window.SetModal(true)
	d.window.SetTransientFor(d.app.window)
	d.window.SetDefaultSize(700, 640)
	d.window.OnCloseRequest(func() bool {
		if d.running {
			d.cancelImport()
			return true
		}
		return false
	})

	root := gtk4.BoxNew(gtk4.OrientationVertical, 12)
	root.SetMarginStart(16)
	root.SetMarginEnd(16)
	root.SetMarginTop(16)
	root.SetMarginBottom(16)

	title := gtk4.LabelNew("Import scan data")
	title.SetXAlign(0)
	title.AddCSSClass("title")
	root.Append(&title.Widget)

	description := gtk4.LabelNew("Select .zip archives, Android .jsonl sessions, or WiGLE .csv exports. You can add multiple files in one selection.")
	description.SetXAlign(0)
	description.SetWrap(true)
	description.AddCSSClass("dim-label")
	root.Append(&description.Widget)

	selectRow := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	d.selectButton = gtk4.ButtonNewWithLabel("Select files…")
	d.selectButton.OnClicked(d.selectFiles)
	selectRow.Append(&d.selectButton.Widget)
	root.Append(&selectRow.Widget)

	scrolled := gtk4.ScrolledWindowNew()
	scrolled.SetSizeRequest(-1, 220)
	scrolled.SetPolicy(gtk4.PolicyNever, gtk4.PolicyAutomatic)
	d.list = gtk4.ListBoxNew()
	d.list.SetSelectionMode(gtk4.SelectionNone)
	scrolled.SetChild(&d.list.Widget)
	root.Append(&scrolled.Widget)

	d.progress = gtk4.ProgressBarNew()
	d.progress.SetShowText(true)
	d.progress.SetText("")
	d.progress.SetFraction(0)
	d.progress.Hide()
	root.Append(&d.progress.Widget)

	d.summary = gtk4.LabelNew("No files selected.")
	d.summary.SetXAlign(0)
	d.summary.SetWrap(true)
	d.summary.AddCSSClass("dim-label")
	root.Append(&d.summary.Widget)

	actions := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	actions.SetHAlign(gtk4.AlignEnd)
	d.cancelButton = gtk4.ButtonNewWithLabel("Cancel")
	d.cancelButton.OnClicked(d.cancelImport)
	actions.Append(&d.cancelButton.Widget)
	d.startButton = gtk4.ButtonNewWithLabel("Start")
	d.startButton.SetSensitive(false)
	d.startButton.OnClicked(d.start)
	actions.Append(&d.startButton.Widget)
	root.Append(&actions.Widget)

	d.window.SetChild(&root.Widget)
}

func (d *importDialog) selectFiles() {
	dialog := gtk4.FileDialogNew()
	dialog.SetTitle("Select scan exports")
	dialog.SetAcceptLabel("Add files")
	filter := gtk4.FileFilterNew()
	filter.SetName("Scan exports (*.zip, *.jsonl, *.csv)")
	for _, pattern := range []string{"*.zip", "*.ZIP", "*.jsonl", "*.JSONL", "*.csv", "*.CSV"} {
		filter.AddPattern(pattern)
	}
	for _, mime := range []string{"application/zip", "application/json", "text/csv", "text/plain"} {
		filter.AddMimeType(mime)
	}
	dialog.SetDefaultFilter(filter)
	dialog.OpenMultiple(d.window, func(paths []string, errMessage string) {
		if errMessage != "" {
			d.summary.SetText("select files: " + errMessage)
			return
		}
		d.addFiles(paths)
	})
}

func (d *importDialog) addFiles(paths []string) {
	added := 0
	for _, path := range paths {
		clean, err := filepath.Abs(path)
		if err != nil {
			clean = path
		}
		duplicate := false
		for _, row := range d.rows {
			if filepath.Clean(row.path) == filepath.Clean(clean) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		name := gtk4.LabelNew(filepath.Base(clean))
		name.SetXAlign(0)
		name.SetHExpand(true)
		name.SetWrap(true)
		status := gtk4.LabelNew("queued")
		status.SetXAlign(1)
		status.SetWrap(true)
		status.SetMaxWidthChars(34)
		status.AddCSSClass("dim-label")

		rowBox := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
		rowBox.Append(&name.Widget)
		rowBox.Append(&status.Widget)
		row := gtk4.ListBoxRowNew()
		row.SetChild(&rowBox.Widget)
		d.list.Append(row)
		d.rows = append(d.rows, &importFileRow{path: clean, status: status})
		added++
	}
	if added > 0 {
		d.done = false
		d.startButton.SetLabel("Start")
		d.startButton.SetSensitive(true)
		d.summary.SetText(fmt.Sprintf("%d file(s) selected.", len(d.rows)))
	}
}

func (d *importDialog) start() {
	if d.done {
		d.window.Close()
		return
	}
	if d.running {
		return
	}
	var pending []*importFileRow
	for _, row := range d.rows {
		if !row.done {
			pending = append(pending, row)
		}
	}
	if len(pending) == 0 {
		d.done = true
		d.startButton.SetLabel("Close")
		return
	}
	d.running = true
	d.startButton.SetSensitive(false)
	d.selectButton.SetSensitive(false)
	d.cancelButton.SetSensitive(true)
	d.progress.Show()
	d.progress.SetFraction(0)
	d.progress.SetText(fmt.Sprintf("0 / %d files", len(pending)))
	d.summary.SetText("Importing...")
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	total := len(pending)

	go func() {
		failures := 0
		for index, row := range pending {
			if ctx.Err() != nil {
				break
			}
			path := row.path
			gtk4.IdleAdd(func() { row.status.SetText("importing…") })
			results, err := importer.Import(ctx, path, importer.Options{DataRoot: d.app.dataRoot})
			success := err == nil
			status := ""
			sessionID := ""
			if err != nil {
				failures++
				status = "error: " + err.Error()
			} else {
				imported := 0
				skipped := 0
				var parts []string
				lastErr := ""
				for _, result := range results {
					if result.SessionID != "" {
						sessionID = result.SessionID
					}
					if result.SkippedReason != "" {
						skipped++
						entry := result.Entry
						if entry == "" {
							entry = filepath.Base(result.File)
						}
						parts = append(parts, "skipped "+filepath.Base(entry)+" ("+result.SkippedReason+")")
						continue
					}
					if result.Error != "" {
						lastErr = result.Error
						continue
					}
					imported++
					parts = append(parts, fmt.Sprintf("%d wifi, %d cells, %d gps", result.WiFiObservations, result.CellObservations, result.GPSRecords))
				}
				switch {
				case lastErr != "":
					failures++
					success = false
					status = "error: " + lastErr
				case imported == 0:
					failures++
					success = false
					status = "no supported entries imported"
				default:
					status = "imported: " + strings.Join(parts, " · ")
				}
			}
			current := index + 1
			gtk4.IdleAdd(func() {
				if success {
					row.done = true
				} else {
					row.failed = true
				}
				row.status.SetText(status)
				d.progress.SetFraction(float64(current) / float64(total))
				d.progress.SetText(fmt.Sprintf("%d / %d files", current, total))
				if sessionID != "" {
					d.lastSession = sessionID
				}
			})
		}
		canceled := ctx.Err() != nil
		gtk4.IdleAdd(func() { d.finish(failures, canceled) })
	}()
}

func (d *importDialog) cancelImport() {
	if d.running {
		if d.cancel != nil {
			d.cancel()
		}
		d.cancelButton.SetSensitive(false)
		d.summary.SetText("Canceling...")
		return
	}
	d.window.Close()
}

func (d *importDialog) finish(failures int, canceled bool) {
	d.running = false
	d.cancel = nil
	d.cancelButton.SetSensitive(true)
	d.startButton.SetSensitive(true)
	d.selectButton.SetSensitive(true)
	if canceled {
		d.startButton.SetLabel("Start")
		d.progress.SetText("canceled")
		d.summary.SetText("Import canceled.")
		for _, row := range d.rows {
			if !row.done && !row.failed {
				row.status.SetText("canceled")
			}
		}
		d.app.afterImport(d.lastSession)
		return
	}
	if failures == 0 {
		d.done = true
		d.startButton.SetLabel("Close")
		d.cancelButton.Hide()
		d.selectButton.SetSensitive(false)
		d.progress.SetFraction(1)
		d.progress.SetText(fmt.Sprintf("%d / %d files", len(d.rows), len(d.rows)))
		d.summary.SetText("All selected files imported.")
		d.app.afterImport(d.lastSession)
		return
	}
	d.startButton.SetLabel("Retry failed")
	d.summary.SetText(fmt.Sprintf("%d file(s) failed. Check the list and retry.", failures))
	d.app.afterImport(d.lastSession)
}

func (a *appState) afterImport(sessionID string) {
	a.refreshSessions()
	if sessionID != "" {
		for index, session := range a.sessions {
			if session.ID == sessionID {
				a.sessionCombo.SetActive(index)
				a.loadSession(sessionID, true)
				break
			}
		}
	}
	if a.activeAtlas != "" {
		a.refreshPointsCache()
	}
	if sessionID != "" {
		a.setStatus("imported session " + sessionID)
	}
}

func (a *appState) refreshAtlases(selectPath string) {
	if a.atlasCombo == nil {
		return
	}
	files, _ := a.cache.AtlasFiles()
	sort.Strings(files)
	infos := make([]*atlas.Atlas, 0, len(files))
	for _, path := range files {
		info, err := atlas.Load(path)
		if err != nil {
			continue
		}
		infos = append(infos, info)
	}
	a.atlasRefreshing = true
	defer func() { a.atlasRefreshing = false }()
	a.atlasFiles = files
	a.atlasInfos = infos
	a.atlasCombo.RemoveAll()
	for _, path := range files {
		a.atlasCombo.Append(path, filepath.Base(path))
	}
	selected := selectPath
	if selected == "" && a.cacheState != nil {
		selected = a.cacheState.LastAtlas
	}
	matched := false
	for index, path := range files {
		if filepath.Clean(path) == filepath.Clean(selected) {
			a.atlasCombo.SetActive(index)
			matched = true
			break
		}
	}
	if !matched && len(files) > 0 {
		a.atlasCombo.SetActive(0)
	}
	a.onCitySearch()
}

func (a *appState) onAtlasChanged() {
	if a.atlasRefreshing {
		return
	}
	index := a.atlasCombo.GetActive()
	if index < 0 || index >= len(a.atlasFiles) {
		return
	}
	if err := a.loadAtlas(a.atlasFiles[index], "", false); err != nil {
		a.setStatus("atlas: " + err.Error())
	}
}

func (a *appState) initialAtlasPath() (string, error) {
	if a.initialAtlas != "" {
		return a.cache.ResolveAtlas(a.initialAtlas)
	}
	if a.cacheState != nil && a.cacheState.LastAtlas != "" {
		if _, err := os.Stat(a.cacheState.LastAtlas); err == nil {
			return a.cacheState.LastAtlas, nil
		}
	}
	if len(a.atlasFiles) > 0 {
		return a.atlasFiles[0], nil
	}
	return "", nil
}

func (a *appState) loadAtlas(path, pointsOverride string, restoreView bool) error {
	resolved, err := a.cache.ResolveAtlas(path)
	if err != nil {
		return err
	}
	if resolved == "" {
		return fmt.Errorf("empty atlas path")
	}
	server, err := atlas.Serve(resolved, "127.0.0.1:0")
	if err != nil {
		return err
	}
	style, err := assets.ProtomapsStyle(server.TileURL, server.Atlas.MinZoom, server.Atlas.MaxZoom)
	if err != nil {
		_ = server.Close()
		return err
	}
	if a.mapWidget == nil {
		mapWidget, err := shumate.NewMapWithStyle("protomaps", string(style))
		if err != nil {
			_ = server.Close()
			return err
		}
		a.mapWidget = mapWidget
		a.overlay = shumate.NewOverlay(mapWidget)
		a.overlay.SetCenterMarker(true)
		a.pointsOverlay = shumate.NewOverlay(mapWidget)
		a.attachMap()
	} else if err := a.mapWidget.SetStyle("protomaps", string(style)); err != nil {
		_ = server.Close()
		return err
	}
	old := a.atlasServer
	a.atlasServer = server
	a.atlasPath = resolved
	if old != nil {
		_ = old.Close()
	}
	minZoom, maxZoom := a.mapWidget.ZoomLimits()
	cache.Debugf("zoom limits before atlas fit: %.1f..%.1f", minZoom, maxZoom)
	a.mapWidget.SetZoomLimits(float64(server.Atlas.MinZoom), 18)
	minZoom, maxZoom = a.mapWidget.ZoomLimits()
	cache.Debugf("zoom limits after atlas fit: %.1f..%.1f", minZoom, maxZoom)

	area := cache.AreaName(resolved)
	areaChanged := a.activeArea != area
	pointsValue := pointsOverride
	if pointsValue == "" {
		pointsValue = a.pendingPoints
	}
	if pointsValue != "" {
		a.pendingPoints = ""
	}
	pointsPath := ""
	if pointsValue != "" {
		pointsPath = a.cache.ResolvePoints(pointsValue)
	} else {
		pointsPath = a.cache.PointsPathForArea(area)
	}
	a.activeAtlas = resolved
	a.activeArea = area
	a.activePoints = pointsPath
	if areaChanged {
		a.cellLinks = nil
		a.cellTowerRanges = map[string]float64{}
	}

	document, pointsErr := a.cache.EnsureAreaPoints(a.dataRoot, resolved, area, pointsPath, false)
	if pointsErr != nil {
		a.cachedPoints = nil
		a.setStatus("points cache: " + pointsErr.Error())
	} else {
		a.cachedPoints = document.Points
		a.pointsInView = 0
	}
	a.rebuildAccessPoints()
	a.updateAPList()
	a.lastViewportValid = false
	if a.atlasLabel != nil {
		a.atlasLabel.SetText(fmt.Sprintf("%s · %s · %.1f MiB", server.Atlas.Name, formatBounds(server.Atlas.BBox), float64(server.Atlas.SizeBytes)/(1024*1024)))
	}
	if a.pointsLabel != nil {
		a.updatePointsLabel()
	}
	restoredView := false
	if restoreView && a.cacheState != nil && a.cacheState.View != nil &&
		filepath.Clean(a.cacheState.LastAtlas) == filepath.Clean(resolved) &&
		server.Atlas.BBox.Contains(geo.Point{Lat: a.cacheState.View.Lat, Lon: a.cacheState.View.Lon}) {
		a.mapWidget.SetView(a.cacheState.View.Lat, a.cacheState.View.Lon, a.cacheState.View.Zoom)
		restoredView = true
	}
	if !restoredView {
		a.fitAtlasBounds(server.Atlas.BBox)
	}
	a.saveCacheState()
	a.updateAtlasButton()
	if pointsErr == nil {
		a.setStatus(fmt.Sprintf("atlas ready: %s · %d points", filepath.Base(resolved), len(a.cachedPoints)))
	}
	if areaChanged && a.currentSession != "" {
		a.loadSession(a.currentSession, false)
	}
	a.ensureAtlasTowers(area, server.Atlas.BBox, resolved, false)
	return nil
}

func (a *appState) fitAtlasBounds(bounds geo.Bounds) {
	if a.mapWidget == nil {
		return
	}
	width, height := a.mapWidget.Width(), a.mapWidget.Height()
	fit := func() {
		zoom := geo.ZoomForBounds(bounds, float64(a.mapWidget.Width()), float64(a.mapWidget.Height()), 24)
		if zoom <= 0 {
			zoom = a.initialZoom
		}
		if zoom <= 0 {
			zoom = 11
		}
		if a.atlasServer != nil {
			if zoom < float64(a.atlasServer.Atlas.MinZoom) {
				zoom = float64(a.atlasServer.Atlas.MinZoom)
			}
			if a.atlasServer.Atlas.MaxZoom > 0 && zoom > float64(a.atlasServer.Atlas.MaxZoom) {
				zoom = float64(a.atlasServer.Atlas.MaxZoom)
			}
		}
		if zoom < 2 {
			zoom = 2
		}
		center := bounds.Center()
		a.mapWidget.SetView(center.Lat, center.Lon, zoom)
	}
	fit()
	if width <= 0 || height <= 0 {
		expectedZoom := a.mapWidget.Zoom()
		gtk4.TimeoutAdd(150, func() {
			// Do not snap back if the user already started zooming.
			if math.Abs(a.mapWidget.Zoom()-expectedZoom) > 0.01 {
				return
			}
			fit()
		})
	}
}

func (a *appState) saveCacheState() {
	if a.cache == nil {
		return
	}
	state := a.cacheState
	if state == nil {
		state = &cache.State{Schema: cache.StateSchema}
	}
	state.LastAtlas = a.activeAtlas
	state.LastPoints = a.activePoints
	state.LastArea = a.activeArea
	if a.mapWidget != nil && a.mapWidget.Width() > 0 && a.mapWidget.Height() > 0 {
		if bounds, ok := a.mapWidget.Bounds(a.mapWidget.Widget); ok {
			center := bounds.Center()
			state.View = &cache.View{Lat: center.Lat, Lon: center.Lon, Zoom: a.mapWidget.Zoom()}
		}
	}
	if err := a.cache.SaveState(state); err == nil {
		a.cacheState = state
	}
}

func (a *appState) attachMap() {
	if a.mapAttached || a.mapWidget == nil || a.overlay == nil || a.mapHost == nil {
		return
	}
	if a.pointsOverlay == nil {
		a.pointsOverlay = shumate.NewOverlay(a.mapWidget)
	}
	if a.cellsOverlay == nil {
		a.cellsOverlay = shumate.NewOverlay(a.mapWidget)
	}
	if a.mapPlaceholder != nil {
		a.mapHost.Remove(&a.mapPlaceholder.Widget)
		a.mapPlaceholder = nil
	}
	container := gtk4.OverlayNew()
	container.SetChild(a.mapWidget.Widget)
	container.AddOverlay(a.cellsOverlay.Widget)
	container.AddOverlay(a.pointsOverlay.Widget)
	container.AddOverlay(a.overlay.Widget)
	recenter := gtk4.ButtonNewWithLabel("Recenter to GPS")
	recenter.SetHAlign(gtk4.AlignStart)
	recenter.SetVAlign(gtk4.AlignEnd)
	recenter.SetMarginStart(12)
	recenter.SetMarginBottom(12)
	recenter.AddCSSClass("osd")
	recenter.OnClicked(a.recenterToGPS)
	container.AddOverlay(&recenter.Widget)
	container.SetHExpand(true)
	container.SetVExpand(true)
	a.mapHost.Append(&container.Widget)
	a.mapAttached = true
}

func (a *appState) onViewportTick() {
	a.updatePointsOverlay()
}

func (a *appState) updatePointsOverlay() {
	if a.mapWidget == nil || a.pointsOverlay == nil {
		return
	}
	bounds, ok := a.mapWidget.Bounds(a.mapWidget.Widget)
	if !ok {
		return
	}
	if a.lastViewportValid && boundsClose(a.lastViewport, bounds) {
		return
	}
	a.lastViewport = bounds
	a.lastViewportValid = true
	origin := bounds.Center()
	if !a.hasOrigin || geo.DistanceMeters(a.origin, origin) > 1 {
		a.origin = origin
		a.hasOrigin = true
		a.updateAPList()
	}
	points := cache.Filter(a.accessPoints, bounds, 0)
	a.pointsOverlay.Clear()
	zoom := a.mapWidget.Zoom()
	radiiCount := 0
	if zoom >= 12.5 && (a.signalRadiiSwitch == nil || a.signalRadiiSwitch.GetActive()) {
		type circleGroup struct {
			points []geo.Point
			radii  []float64
		}
		circleGroups := map[string]*circleGroup{}
		for _, point := range points {
			radius := cache.SignalRadiusMeters(point.SignalDBM)
			if radius <= 0 {
				continue
			}
			group := circleGroups[point.Source]
			if group == nil {
				group = &circleGroup{}
				circleGroups[point.Source] = group
			}
			group.points = append(group.points, geo.Point{Lat: point.Lat, Lon: point.Lon})
			group.radii = append(group.radii, radius)
			radiiCount++
		}
		circleSources := make([]string, 0, len(circleGroups))
		for source := range circleGroups {
			circleSources = append(circleSources, source)
		}
		sort.Strings(circleSources)
		for _, source := range circleSources {
			group := circleGroups[source]
			color := pointColor(source)
			color.A = 0.22
			a.pointsOverlay.AddCircles(group.points, group.radii, color, 0.8)
		}
	}
	groups := map[string][]geo.Point{}
	for _, point := range points {
		groups[point.Source] = append(groups[point.Source], geo.Point{Lat: point.Lat, Lon: point.Lon})
	}
	sources := make([]string, 0, len(groups))
	for source := range groups {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	for _, source := range sources {
		a.pointsOverlay.AddDots(groups[source], pointColor(source), 4.5)
	}
	a.pointsInView = len(points)
	if a.cellsOverlay != nil {
		a.cellsOverlay.Clear()
	}
	a.cellsInView = 0
	a.cellLinksInView = 0
	if a.showCellsSwitch == nil || a.showCellsSwitch.GetActive() {
		linkColor := cellTowerColor()
		linkColor.A = 0.55
		for _, link := range a.cellLinks {
			from := geo.Point{Lat: link.Lat, Lon: link.Lon}
			to := geo.Point{Lat: link.TowerLat, Lon: link.TowerLon}
			if !bounds.Contains(from) && !bounds.Contains(to) {
				continue
			}
			if a.cellsOverlay != nil {
				a.cellsOverlay.AddLine([]geo.Point{from, to}, linkColor, 1.25)
			}
			a.cellLinksInView++
		}
		towerBounds := bounds.Expand(0.02)
		towers := make([]geo.Point, 0)
		plainTowers := make([]geo.Point, 0)
		rangeTowers := make([]geo.Point, 0)
		circlePoints := make([]geo.Point, 0)
		circleRadii := make([]float64, 0)
		for _, tower := range a.atlasTowers {
			point := geo.Point{Lat: tower.Lat, Lon: tower.Lon}
			if !towerBounds.Contains(point) {
				continue
			}
			towers = append(towers, point)
			rangeM := a.cellTowerRanges[osmtowers.TowerKey(tower)]
			if rangeM > 0 {
				rangeTowers = append(rangeTowers, point)
				circlePoints = append(circlePoints, point)
				circleRadii = append(circleRadii, rangeM)
			} else {
				plainTowers = append(plainTowers, point)
			}
		}
		if a.cellsOverlay != nil {
			if len(circlePoints) > 0 {
				a.cellsOverlay.AddCircles(circlePoints, circleRadii, cellTowerColor(), 1.0)
			}
			a.cellsOverlay.AddDots(plainTowers, cellTowerColor(), 6.0)
			// Keep the actual tower position visible inside a large range
			// circle. AddPoint draws a filled dot with a white outline.
			for _, point := range rangeTowers {
				a.cellsOverlay.AddPoint(point.Lat, point.Lon, cellTowerColor(), 10.0)
			}
		}
		a.cellsInView = len(towers)
	}
	cache.Debugf("viewport %.5f,%.5f..%.5f,%.5f zoom=%.2f: %d of %d access points, %d signal radii, %d towers, %d links",
		bounds.Min.Lat, bounds.Min.Lon, bounds.Max.Lat, bounds.Max.Lon, zoom, len(points), len(a.accessPoints), radiiCount, a.cellsInView, a.cellLinksInView)
	a.updatePointsLabel()
}

func (a *appState) updatePointsLabel() {
	if a.pointsLabel == nil {
		return
	}
	total := len(a.accessPoints)
	cellsTotal := len(a.atlasTowers)
	signals := 0
	for _, point := range a.accessPoints {
		if point.SignalDBM < 0 {
			signals++
		}
	}
	switch {
	case total == 0 && cellsTotal == 0:
		a.pointsLabel.SetText("Wi-Fi/cell points: none available")
	case a.pointsInView == 0 && a.cellsInView == 0:
		a.pointsLabel.SetText(fmt.Sprintf("Wi-Fi: %d total · %d with signal · Towers: %d total · none in view", total, signals, cellsTotal))
	default:
		a.pointsLabel.SetText(fmt.Sprintf("Wi-Fi: %d in view · %d total · Towers: %d in view · %d links · %d total", a.pointsInView, total, a.cellsInView, a.cellLinksInView, cellsTotal))
	}
}

func (a *appState) refreshPointsCache() {
	if a.activeAtlas == "" || a.activePoints == "" || a.cache == nil {
		a.setStatus("select or load an atlas first")
		return
	}
	document, err := a.cache.WriteAreaPoints(a.dataRoot, a.activeAtlas, a.activeArea, a.activePoints)
	if err != nil {
		a.setStatus("points cache: " + err.Error())
		return
	}
	a.cachedPoints = document.Points
	a.rebuildAccessPoints()
	a.updateAPList()
	a.lastViewportValid = false
	a.updatePointsOverlay()
	a.setStatus(fmt.Sprintf("refreshed %s: %d points", filepath.Base(a.activePoints), len(document.Points)))
}

func cellTowerColor() shumate.Color {
	return shumate.Color{R: 0.1, G: 0.85, B: 0.35, A: 0.9}
}

func cellColor(cellType string) shumate.Color {
	switch strings.ToUpper(cellType) {
	case "GSM":
		return shumate.Color{R: 0.95, G: 0.55, B: 0.15, A: 0.9}
	case "WCDMA":
		return shumate.Color{R: 0.95, G: 0.75, B: 0.15, A: 0.9}
	case "LTE":
		return shumate.Color{R: 0.55, G: 0.35, B: 0.85, A: 0.9}
	case "CDMA":
		return shumate.Color{R: 0.65, G: 0.45, B: 0.25, A: 0.9}
	case "NR":
		return shumate.Color{R: 0.15, G: 0.55, B: 0.95, A: 0.9}
	default:
		return shumate.Color{R: 0.55, G: 0.55, B: 0.55, A: 0.9}
	}
}

func pointColor(source string) shumate.Color {
	switch source {
	case "own":
		return shumate.Color{R: 0.15, G: 0.55, B: 0.95, A: 0.9}
	case "wigle-kml":
		return shumate.Color{R: 0.05, G: 0.7, B: 0.95, A: 0.8}
	case "wigle":
		return shumate.Color{R: 0.2, G: 0.45, B: 1.0, A: 0.7}
	default:
		return shumate.Color{R: 0.35, G: 0.55, B: 0.85, A: 0.75}
	}
}

func boundsClose(left, right geo.Bounds) bool {
	const epsilon = 1e-7
	return math.Abs(left.Min.Lat-right.Min.Lat) < epsilon &&
		math.Abs(left.Min.Lon-right.Min.Lon) < epsilon &&
		math.Abs(left.Max.Lat-right.Max.Lat) < epsilon &&
		math.Abs(left.Max.Lon-right.Max.Lon) < epsilon
}

func latestProtomapsURL(ctx context.Context) (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	for offset := 0; offset < 8; offset++ {
		date := time.Now().UTC().AddDate(0, 0, -offset).Format("20060102")
		url := "https://build.protomaps.com/" + date + ".pmtiles"
		request, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
		if err != nil {
			return "", err
		}
		response, err := client.Do(request)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return url, nil
			}
		}
	}
	return "", fmt.Errorf("no recent Protomaps daily build found")
}

func copyFile(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(destination)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(destination)
		return err
	}
	return out.Close()
}

func slug(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	result := strings.Trim(b.String(), "-")
	if result == "" {
		return "atlas"
	}
	return result
}

func formatBounds(bounds geo.Bounds) string {
	return fmt.Sprintf("%.3f,%.3f … %.3f,%.3f", bounds.Min.Lat, bounds.Min.Lon, bounds.Max.Lat, bounds.Max.Lon)
}

func (a *appState) showSettings() {
	dialog := gtk4.WindowNew()
	dialog.SetTitle("Settings")
	dialog.SetModal(true)
	dialog.SetTransientFor(a.window)
	dialog.SetDefaultSize(620, 720)

	root := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	root.SetMarginTop(12)
	root.SetMarginBottom(12)
	root.SetMarginStart(12)
	root.SetMarginEnd(12)

	stack := gtk4.StackNew()
	stack.SetVExpand(true)
	switcher := gtk4.StackSwitcherNew()
	switcher.SetStack(stack)
	root.Append(&switcher.Widget)
	root.Append(&stack.Widget)

	newPage := func() (*gtk4.ScrolledWindow, *gtk4.Box) {
		box := gtk4.BoxNew(gtk4.OrientationVertical, 8)
		box.SetMarginTop(8)
		box.SetMarginBottom(8)
		box.SetMarginStart(8)
		box.SetMarginEnd(8)
		scrolled := gtk4.ScrolledWindowNew()
		scrolled.SetPolicy(gtk4.PolicyNever, gtk4.PolicyAutomatic)
		scrolled.SetVExpand(true)
		scrolled.SetChild(&box.Widget)
		return scrolled, box
	}
	addLabel := func(box *gtk4.Box, text string) {
		label := gtk4.LabelNew(text)
		label.SetXAlign(0)
		label.SetMarginTop(8)
		label.AddCSSClass("heading")
		box.Append(&label.Widget)
	}
	addEntry := func(box *gtk4.Box, labelText, placeholder, value string, secret bool) *gtk4.Entry {
		label := gtk4.LabelNew(labelText)
		label.SetXAlign(0)
		box.Append(&label.Widget)
		entry := gtk4.EntryNew()
		entry.SetPlaceholder(placeholder)
		entry.SetText(value)
		entry.SetVisibility(!secret)
		box.Append(&entry.Widget)
		return entry
	}
	addSwitch := func(box *gtk4.Box, labelText string, value bool) *gtk4.Switch {
		row := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
		label := gtk4.LabelNew(labelText)
		label.SetXAlign(0)
		label.SetHExpand(true)
		sw := gtk4.SwitchNew()
		sw.SetActive(value)
		row.Append(&label.Widget)
		row.Append(&sw.Widget)
		box.Append(&row.Widget)
		return sw
	}
	addNote := func(box *gtk4.Box, text string) *gtk4.Label {
		label := gtk4.LabelNew(text)
		label.SetXAlign(0)
		label.SetWrap(true)
		label.AddCSSClass("dim-label")
		box.Append(&label.Widget)
		return label
	}

	wiglePage, wigleBox := newPage()
	addLabel(wigleBox, "WiGLE account")
	wigleName := addEntry(wigleBox, "API name", "AID...", a.config.Wigle.APIName, false)
	wigleToken := addEntry(wigleBox, "API token", "token", a.config.Wigle.APIToken, true)
	testRow := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	testButton := gtk4.ButtonNewWithLabel("Test WiGLE")
	testResult := gtk4.LabelNew("")
	testResult.SetXAlign(0)
	testResult.SetWrap(true)
	testRow.Append(&testButton.Widget)
	testRow.Append(&testResult.Widget)
	wigleBox.Append(&testRow.Widget)
	addNote(wigleBox, "Credentials are stored in your private wifimap settings file.")
	addLabel(wigleBox, "AP lookup")
	wigleSwitch := addSwitch(wigleBox, "Use WiGLE for AP lookup", a.config.Positioning.Wigle)
	addNote(wigleBox, "Also requires Allow online lookup in the GPS tab.")
	testButton.OnClicked(func() {
		name := strings.TrimSpace(wigleName.GetText())
		token := strings.TrimSpace(wigleToken.GetText())
		if name == "" || token == "" {
			testResult.SetText("API name and token are required")
			return
		}
		testButton.SetSensitive(false)
		testResult.SetText("testing...")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			profile, err := wigleapi.New(name, token).Profile(ctx)
			gtk4.IdleAdd(func() {
				testButton.SetSensitive(true)
				if err != nil {
					testResult.SetText(err.Error())
					return
				}
				testResult.SetText(fmt.Sprintf("connected: %v", profile.UserID))
			})
		}()
	})
	stack.AddTitled(&wiglePage.Widget, "wigle", "WiGLE")

	scannerPage, scannerBox := newPage()
	addLabel(scannerBox, "Wi-Fi scanner")
	scannerCombo := gtk4.ComboBoxTextNew()
	scannerCombo.Append("kismet", "Kismet")
	scannerCombo.Append("nmcli", "NetworkManager")
	scannerCombo.Append("iw", "iw (root)")
	setComboActive(scannerCombo, []string{"kismet", "nmcli", "iw"}, a.backend)
	scannerBox.Append(&scannerCombo.Widget)
	scannerNote := addNote(scannerBox, "")
	kismetBox := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	kismetAddress := addEntry(kismetBox, "Kismet address", "http://127.0.0.1:2501", a.config.Kismet.Address, false)
	kismetKey := addEntry(kismetBox, "Kismet API key", "optional if using username/password", a.config.Kismet.APIKey, true)
	kismetUser := addEntry(kismetBox, "Kismet username", "optional", a.config.Kismet.User, false)
	kismetPass := addEntry(kismetBox, "Kismet password", "optional", a.config.Kismet.Password, true)
	scannerBox.Append(&kismetBox.Widget)
	updateScanner := func() {
		switch scannerCombo.GetActiveID() {
		case "kismet":
			kismetBox.Show()
			scannerNote.Hide()
		case "nmcli":
			kismetBox.Hide()
			scannerNote.SetText("NetworkManager scans through nmcli and requires no extra settings.")
			scannerNote.Show()
		case "iw":
			kismetBox.Hide()
			scannerNote.SetText("iw requires root privileges for active Wi-Fi scanning.")
			scannerNote.Show()
		}
	}
	scannerCombo.OnChanged(updateScanner)
	updateScanner()
	stack.AddTitled(&scannerPage.Widget, "scanner", "Wi-Fi Scanner")

	gpsPage, gpsBox := newPage()
	addLabel(gpsBox, "GPS source")
	gpsCombo := gtk4.ComboBoxTextNew()
	gpsCombo.Append("gpsd", "gpsd")
	gpsCombo.Append("auto", "Auto (gpsd → GeoClue2)")
	gpsCombo.Append("geoclue", "GeoClue2")
	gpsCombo.Append("none", "none")
	setComboActive(gpsCombo, []string{"gpsd", "auto", "geoclue", "none"}, a.gps)
	gpsBox.Append(&gpsCombo.Widget)
	gpsdBox := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	gpsdAddress := addEntry(gpsdBox, "gpsd address", "127.0.0.1:2947", a.gpsAddress, false)
	gpsBox.Append(&gpsdBox.Widget)
	geoClueNote := addNote(gpsBox, "GeoClue2 uses the system location service. No address or credentials are needed.")

	addLabel(gpsBox, "Positioning providers")
	localSwitch := addSwitch(gpsBox, "Local fingerprints (always first)", a.config.Positioning.Local)
	geoClueSwitch := addSwitch(gpsBox, "GeoClue2 fallback", a.config.Positioning.GeoClue)
	beaconSwitch := addSwitch(gpsBox, "beaconDB", a.config.Positioning.BeaconDB)
	beaconBox := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	beaconURL := addEntry(beaconBox, "beaconDB endpoint", "https://api.beacondb.net/v1/geolocate", a.config.Positioning.BeaconDBURL, false)
	gpsBox.Append(&beaconBox.Widget)
	onlineSwitch := addSwitch(gpsBox, "Allow online lookup", a.config.Positioning.AllowOnline)
	submitSwitch := addSwitch(gpsBox, "Allow data submission", a.config.Positioning.AllowSubmission)
	addNote(gpsBox, "Online lookup sends nearby BSSIDs to the selected service. Submission is off by default. Local fingerprints are preferred.")

	updateGPS := func() {
		source := gpsCombo.GetActiveID()
		if source == "gpsd" || source == "auto" {
			gpsdBox.Show()
		} else {
			gpsdBox.Hide()
		}
		if source == "geoclue" || source == "auto" || geoClueSwitch.GetActive() {
			geoClueNote.Show()
		} else {
			geoClueNote.Hide()
		}
		if beaconSwitch.GetActive() {
			beaconBox.Show()
		} else {
			beaconBox.Hide()
		}
	}
	gpsCombo.OnChanged(updateGPS)
	geoClueSwitch.OnActivate(updateGPS)
	beaconSwitch.OnActivate(updateGPS)
	updateGPS()
	stack.AddTitled(&gpsPage.Widget, "gps", "GPS")

	buttons := gtk4.BoxNew(gtk4.OrientationHorizontal, 8)
	cancelButton := gtk4.ButtonNewWithLabel("Cancel")
	cancelButton.OnClicked(dialog.Close)
	buttons.Append(&cancelButton.Widget)
	saveButton := gtk4.ButtonNewWithLabel("Save")
	buttons.Append(&saveButton.Widget)
	root.Append(&buttons.Widget)
	dialog.SetChild(&root.Widget)

	saveButton.OnClicked(func() {
		cfg := *a.config
		cfg.Wigle.APIName = strings.TrimSpace(wigleName.GetText())
		cfg.Wigle.APIToken = strings.TrimSpace(wigleToken.GetText())
		cfg.Kismet.Address = strings.TrimSpace(kismetAddress.GetText())
		cfg.Kismet.APIKey = strings.TrimSpace(kismetKey.GetText())
		cfg.Kismet.User = strings.TrimSpace(kismetUser.GetText())
		cfg.Kismet.Password = strings.TrimSpace(kismetPass.GetText())
		cfg.Positioning.Local = localSwitch.GetActive()
		cfg.Positioning.GeoClue = geoClueSwitch.GetActive()
		cfg.Positioning.BeaconDB = beaconSwitch.GetActive()
		cfg.Positioning.Wigle = wigleSwitch.GetActive()
		cfg.Positioning.AllowOnline = onlineSwitch.GetActive()
		cfg.Positioning.AllowSubmission = submitSwitch.GetActive()
		cfg.Positioning.BeaconDBURL = strings.TrimSpace(beaconURL.GetText())
		cfg.Scan.Backend = scannerCombo.GetActiveID()
		cfg.Scan.GPS = gpsCombo.GetActiveID()
		cfg.Scan.GPSAddress = strings.TrimSpace(gpsdAddress.GetText())
		if cfg.Scan.GPSAddress == "" {
			cfg.Scan.GPSAddress = "127.0.0.1:2947"
		}
		if cfg.Scan.GPS == "mock" {
			cfg.Scan.GPS = "gpsd"
		}
		if err := appconfig.Save(a.configPath, &cfg); err != nil {
			a.setStatus("settings: " + err.Error())
			return
		}
		a.config = &cfg
		a.backend = cfg.Scan.Backend
		a.gps = cfg.Scan.GPS
		a.gpsAddress = cfg.Scan.GPSAddress
		a.kismetAddr = cfg.Kismet.Address
		a.kismetKey = cfg.Kismet.APIKey
		a.kismetUser = cfg.Kismet.User
		a.kismetPass = cfg.Kismet.Password
		a.updateModeLabel()
		a.updateScanButton()
		a.pollKismet()
		a.setStatus("settings saved")
		dialog.Close()
	})
	dialog.Present()
}

func setComboActive(combo *gtk4.ComboBoxText, ids []string, id string) {
	for index, value := range ids {
		if value == id {
			combo.SetActive(index)
			return
		}
	}
	combo.SetActive(0)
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
			label = session.Name
		}
		a.sessionCombo.Append(session.ID, label)
	}
	if len(sessions) > 0 {
		last := sessions[len(sessions)-1]
		a.currentSession = last.ID
		a.sessionCombo.SetActive(len(sessions) - 1)
	}
}

func (a *appState) sessionTowers(dir string) []osmtowers.Tower {
	if a.cache == nil {
		return nil
	}
	area := a.activeArea
	if area == "" && dir != "" {
		if session, err := store.LoadSession(dir); err == nil {
			area = session.Area
			if area == "" && session.Atlas != "" {
				area = cache.AreaName(session.Atlas)
			}
		}
	}
	if area == "" {
		return nil
	}
	towers, _, err := a.cache.LoadAreaTowers(area)
	if err != nil {
		return nil
	}
	return towers
}

func (a *appState) loadCachedAtlasTowers(area string) bool {
	if a.cache == nil || area == "" {
		a.atlasTowers = nil
		return false
	}
	towers, _, err := a.cache.LoadAreaTowers(area)
	if err != nil {
		a.atlasTowers = nil
		return false
	}
	a.atlasTowers = towers
	a.lastViewportValid = false
	return len(towers) > 0
}

func (a *appState) ensureAtlasTowers(area string, bounds geo.Bounds, atlasPath string, force bool) {
	if a.cache == nil || area == "" {
		return
	}
	if !force && a.loadCachedAtlasTowers(area) {
		return
	}
	a.startTowerFetch(area, bounds, atlasPath, force)
}

func (a *appState) startTowerFetch(area string, bounds geo.Bounds, atlasPath string, force bool) {
	a.towerFetchMu.Lock()
	if a.towerFetching == nil {
		a.towerFetching = map[string]bool{}
	}
	if a.towerFetching[area] {
		a.towerFetchMu.Unlock()
		return
	}
	if !force && a.towerFetchTried[area] {
		a.towerFetchMu.Unlock()
		return
	}
	a.towerFetching[area] = true
	a.towerFetchMu.Unlock()

	a.setStatus(fmt.Sprintf("atlas ready; fetching OSM communication towers for %s...", area))
	go func() {
		defer func() {
			a.towerFetchMu.Lock()
			delete(a.towerFetching, area)
			a.towerFetchMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		result, err := towerfetch.Run(ctx, towerfetch.Options{
			Cache:   a.cache,
			Area:    area,
			Bounds:  bounds,
			Atlas:   atlasPath,
			Refresh: force,
		})
		if err != nil {
			gtk4.IdleAdd(func() {
				a.towerFetchMu.Lock()
				a.towerFetchTried[area] = true
				a.towerFetchMu.Unlock()
				a.setStatus("atlas ready; OSM tower data unavailable: " + err.Error())
			})
			return
		}
		gtk4.IdleAdd(func() {
			a.towerFetchMu.Lock()
			a.towerFetchTried[area] = true
			a.towerFetchMu.Unlock()
			a.loadCachedAtlasTowers(area)
			if a.currentSession != "" && !a.scanning {
				a.loadSession(a.currentSession, false)
			}
			a.lastViewportValid = false
			a.updatePointsOverlay()
			if result.Count == 0 {
				a.setStatus("atlas ready; no OSM communication towers found for " + area)
			} else {
				a.setStatus(fmt.Sprintf("atlas ready; %d OSM communication towers cached", result.Count))
			}
		})
	}()
}

func cellTowerRangesFromSites(sites []cellmatch.Site) map[string]float64 {
	ranges := map[string]float64{}
	for _, site := range sites {
		if site.ObservedRangeM <= 0 || len(site.Candidates) == 0 {
			continue
		}
		assigned := false
		for _, candidate := range site.Candidates {
			if !candidate.InCluster {
				continue
			}
			key := osmtowers.TowerKey(candidate.Tower)
			if site.ObservedRangeM > ranges[key] {
				ranges[key] = site.ObservedRangeM
			}
			assigned = true
		}
		if !assigned {
			key := osmtowers.TowerKey(site.Candidates[0].Tower)
			if site.ObservedRangeM > ranges[key] {
				ranges[key] = site.ObservedRangeM
			}
		}
	}
	return ranges
}

func (a *appState) onSessionChanged() {
	id := a.sessionCombo.GetActiveID()
	if id == "" || a.refreshing {
		return
	}
	a.loadSession(id, true)
}

func (a *appState) loadSession(id string, center bool) {
	a.currentSession = id
	st := store.New(a.dataRoot)
	dir, err := st.FindSession(id)
	if err != nil {
		a.setStatus(err.Error())
		return
	}
	// Regenerate the aggregate for completed sessions. During a live scan the
	// file is still being written, so fall back to the previous wifi.json.
	if _, _, err := aggregate.WriteSessionWithTowers(dir, a.sessionTowers(dir)); err != nil {
		if _, statErr := os.Stat(filepath.Join(dir, store.WifiFile)); statErr != nil {
			a.setStatus("aggregate: " + err.Error())
			return
		}
	}
	if err := a.loadWiFiFile(filepath.Join(dir, store.WifiFile)); err != nil {
		a.setStatus(err.Error())
		return
	}
	if center {
		if fix, ok, err := store.LatestFix(dir); err == nil && ok {
			a.centerOn(fix.Lat, fix.Lon, 15)
		}
	}
	a.currentSession = id
}

func (a *appState) loadWiFiFile(path string) error {
	if filepath.Base(path) == store.WifiFile {
		a.currentSession = filepath.Base(filepath.Dir(path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var result aggregate.Result
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	a.estimates = result.APs
	a.sessionCells = cellPointsFromSummaries(result.Cells)
	a.cellLinks = append([]cellmatch.Link(nil), result.CellLinks...)
	a.cellTowerRanges = cellTowerRangesFromSites(result.CellSites)
	a.rebuildAccessPoints()
	a.lastViewportValid = false
	a.updateAPList()
	a.updateMap(&result)
	a.setStatus(fmt.Sprintf("%d session access points, %d clients", len(result.APs), len(result.Clients)))
	return nil
}

func (a *appState) rebuildAccessPoints() {
	wifiPoints := filterPointsKind(a.cachedPoints, "wifi")
	a.accessPoints = cache.MergeSessionPoints(wifiPoints, a.estimates)
	a.cellPoints = mergeCellPoints(filterPointsKind(a.cachedPoints, "cell"), a.sessionCells)
}

func filterPointsKind(points []cache.Point, kind string) []cache.Point {
	result := make([]cache.Point, 0, len(points))
	for _, point := range points {
		pointKind := point.Kind
		if pointKind == "" {
			pointKind = "wifi"
		}
		if pointKind == kind {
			result = append(result, point)
		}
	}
	return result
}

func mergeCellPoints(cached, session []cache.Point) []cache.Point {
	merged := make(map[string]cache.Point, len(cached)+len(session))
	for _, point := range cached {
		merged[strings.ToLower(point.BSSID)] = point
	}
	for _, point := range session {
		merged[strings.ToLower(point.BSSID)] = point
	}
	result := make([]cache.Point, 0, len(merged))
	for _, point := range merged {
		result = append(result, point)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].BSSID < result[j].BSSID })
	return result
}

func cellPointsFromSummaries(cells []aggregate.CellSummary) []cache.Point {
	result := make([]cache.Point, 0, len(cells))
	for _, cell := range cells {
		lat, lon, accuracy := 0.0, 0.0, 0.0
		positionMethod := ""
		if cell.Estimate != nil {
			lat, lon, accuracy = cell.Estimate.Lat, cell.Estimate.Lon, cell.Estimate.RadiusM
			positionMethod = cell.Estimate.Method
		} else if cell.Best != nil {
			lat, lon, accuracy = cell.Best.Lat, cell.Best.Lon, 30
		} else {
			continue
		}
		signal := 0.0
		if cell.Best != nil {
			signal = float64(cell.Best.RSSIDBM)
		}
		name := cell.NetworkName
		if name == "" {
			name = cell.Type
		}
		result = append(result, cache.Point{
			BSSID:          cell.CellKey,
			SSID:           name,
			Lat:            lat,
			Lon:            lon,
			AccuracyM:      accuracy,
			SignalDBM:      signal,
			Source:         "own",
			LastSeen:       cell.LastSeen,
			Kind:           "cell",
			CellType:       cell.Type,
			PositionMethod: positionMethod,
			SiteKey:        cell.SiteKey,
			NetworkName:    cell.NetworkName,
			MCC:            cell.MCC,
			MNC:            cell.MNC,
			LAC:            cell.LAC,
			CID:            cell.CID,
			TAC:            cell.TAC,
			PCI:            cell.PCI,
			ARFCN:          cell.ARFCN,
		})
	}
	return result
}

func (a *appState) updateMap(result *aggregate.Result) {
	if a.overlay == nil || result == nil {
		return
	}
	a.overlay.Clear()
	if a.currentSession == "" {
		return
	}
	dir, err := store.New(a.dataRoot).FindSession(a.currentSession)
	if err != nil {
		return
	}
	fixes, err := store.ReadFixes(dir)
	if err == nil && len(fixes) >= 2 {
		points := make([]geo.Point, 0, len(fixes))
		for _, fix := range fixes {
			point := geo.Point{Lat: fix.Lat, Lon: fix.Lon}
			if point.Valid() && !(fix.Lat == 0 && fix.Lon == 0) {
				points = append(points, point)
			}
		}
		a.overlay.AddLine(points, shumate.Color{R: 0.1, G: 0.75, B: 1.0, A: 0.85}, 2.5)
	}
	if fix, ok, err := store.LatestFix(dir); err == nil && ok {
		a.setPosition(fix)
	}
}

func (a *appState) updateAPList() {
	if a.apList == nil {
		return
	}
	origin := a.origin
	if !a.hasOrigin && a.mapWidget != nil {
		if bounds, ok := a.mapWidget.Bounds(a.mapWidget.Widget); ok {
			origin = bounds.Center()
		}
	}
	if !a.hasOrigin && !origin.Valid() {
		origin = geo.Point{Lat: a.lat, Lon: a.lon}
	}
	rangeMeters := a.selectedRangeMeters()
	matches := cache.FilterByDistance(a.accessPoints, origin, rangeMeters, 0)
	shown := matches
	if len(shown) > 100 {
		shown = shown[:100]
	}
	a.listAPs = shown

	for _, row := range a.apRows {
		a.apList.Remove(row)
	}
	a.apRows = nil
	for _, point := range shown {
		line := point.SSID
		if line == "" {
			line = "(hidden)"
		}
		distance := geo.DistanceMeters(origin, geo.Point{Lat: point.Lat, Lon: point.Lon})
		detail := point.BSSID + " · " + formatDistance(distance)
		if point.SignalDBM < 0 {
			detail += fmt.Sprintf(" · %.0f dBm", point.SignalDBM)
		}
		label := gtk4.LabelNew(line + "\n" + detail)
		label.SetXAlign(0)
		label.SetWrap(true)
		label.SetMaxWidthChars(42)
		label.SetMarginTop(4)
		label.SetMarginBottom(4)
		label.SetMarginStart(6)
		label.SetMarginEnd(6)
		row := gtk4.ListBoxRowNew()
		row.SetChild(&label.Widget)
		a.apList.Append(row)
		a.apRows = append(a.apRows, row)
	}
	if a.apCountLabel != nil {
		rangeText := formatDistance(rangeMeters)
		if len(matches) > len(shown) {
			a.apCountLabel.SetText(fmt.Sprintf("%d within %s · showing %d closest", len(matches), rangeText, len(shown)))
		} else {
			a.apCountLabel.SetText(fmt.Sprintf("%d within %s", len(matches), rangeText))
		}
	}
}

func (a *appState) onAPSelected(row *gtk4.ListBoxRow) {
	if row == nil || row.Ptr() == nil {
		return
	}
	index := row.GetIndex()
	if index < 0 || index >= len(a.listAPs) {
		return
	}
	point := a.listAPs[index]
	a.centerOn(point.Lat, point.Lon, 16)
	if point.SSID != "" {
		a.setStatus(point.SSID + " · " + point.BSSID)
	}
}

func formatDistance(meters float64) string {
	if meters < 1000 {
		return fmt.Sprintf("%.0f m", meters)
	}
	kilometres := meters / 1000
	if math.Abs(kilometres-math.Round(kilometres)) < 0.05 {
		return fmt.Sprintf("%.0f km", kilometres)
	}
	return fmt.Sprintf("%.1f km", kilometres)
}

func (a *appState) centerOn(lat, lon, zoom float64) {
	if a.mapWidget != nil {
		a.mapWidget.SetView(lat, lon, zoom)
	}
}

func (a *appState) recenterToGPS() {
	providerName := a.gps
	if providerName == "" || providerName == "none" {
		a.setStatus("GPS is disabled in Settings")
		return
	}
	if providerName == "mock" {
		providerName = "gpsd"
	}
	a.setStatus("reading GPS...")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		provider, err := location.New(providerName, location.Options{Address: a.gpsAddress})
		if err != nil {
			gtk4.IdleAdd(func() { a.setStatus("GPS: " + err.Error()) })
			return
		}
		defer provider.Close()
		fix, err := provider.Current(ctx)
		if err != nil {
			gtk4.IdleAdd(func() { a.setStatus("GPS: " + err.Error()) })
			return
		}
		gtk4.IdleAdd(func() {
			a.setPosition(fix)
			zoom := 16.0
			if a.mapWidget != nil && a.mapWidget.Zoom() > zoom {
				zoom = a.mapWidget.Zoom()
			}
			a.centerOn(fix.Lat, fix.Lon, zoom)
			a.setStatus(fmt.Sprintf("recentered to GPS %.5f, %.5f", fix.Lat, fix.Lon))
		})
	}()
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
	if a.backend == "kismet" && !a.kismetOnline {
		a.startKismetService()
		return
	}
	a.ensureGPSThenScan()
}

func (a *appState) updateScanButton() {
	if a.scanButton == nil {
		return
	}
	switch {
	case a.scanning:
		a.scanButton.SetLabel("Stop")
	case a.backend == "kismet" && !a.kismetOnline:
		a.scanButton.SetLabel("Start Kismet")
	default:
		a.scanButton.SetLabel("Scan Wi-Fi")
	}
}

func (a *appState) pollKismet() {
	if a.backend != "kismet" || a.kismetChecking || a.scanning {
		return
	}
	a.kismetChecking = true
	go func() {
		err := a.checkKismet()
		online := err == nil || errors.Is(err, errKismetAuth)
		auth := errors.Is(err, errKismetAuth)
		gtk4.IdleAdd(func() {
			a.kismetChecking = false
			changed := online != a.kismetOnline || auth != a.kismetAuth
			a.kismetOnline = online
			a.kismetAuth = auth
			a.updateScanButton()
			if changed && !a.scanning {
				switch {
				case auth:
					a.setStatus("Kismet API needs authentication — configure kismet.api_key in " + a.configPath)
				case online:
					a.setStatus("Kismet ready")
				default:
					a.setStatus("Kismet offline — start it or choose NetworkManager")
				}
			}
		})
	}()
}

func (a *appState) startKismetService() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	exists, err := a.kismetService.Exists(ctx)
	if err != nil {
		a.setStatus("Kismet service: " + err.Error())
		return
	}
	if !exists {
		a.startKismetFallback()
		return
	}
	a.ensureServiceStarted(a.kismetService, "Start Kismet", a.waitForKismet)
}

func (a *appState) startKismetFallback() {
	iface, err := scanner.FirstInterface()
	if err != nil {
		a.setStatus("Kismet fallback: " + err.Error())
		return
	}
	action := func(ctx context.Context, sudoPassword string) error {
		runtime, err := kismetlaunch.Start(ctx, sudoPassword, kismetlaunch.Options{
			Interface: iface,
			Address:   a.kismetAddr,
			Username:  a.kismetUser,
			Password:  a.kismetPass,
		})
		if err != nil {
			return err
		}
		a.kismetFallback = runtime
		a.kismetUser = runtime.Username
		a.kismetPass = runtime.Password
		a.kismetKey = ""
		a.kismetAddr = runtime.Address
		return nil
	}
	a.ensureActionStarted("Start Kismet (private instance)", action, a.waitForKismet)
}

func (a *appState) ensureServiceStarted(service *systemd.Manager, title string, onStarted func()) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	active, err := service.IsActive(ctx)
	cancel()
	if err == nil && active {
		onStarted()
		return
	}
	action := func(ctx context.Context, password string) error {
		if err := service.Start(ctx, password); err != nil {
			return err
		}
		return service.WaitActive(ctx, 15*time.Second)
	}
	a.ensureActionStarted(title, action, onStarted)
}

func (a *appState) ensureActionStarted(title string, action func(context.Context, string) error, onStarted func()) {
	a.setStatus("starting...")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		err := action(ctx, "")
		gtk4.IdleAdd(func() {
			if err == nil {
				onStarted()
				return
			}
			a.showActionPasswordDialog(title, action, onStarted)
		})
	}()
}

func (a *appState) waitForKismet() {
	a.setStatus("waiting for Kismet API...")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for {
			err := a.checkKismet()
			if err == nil {
				gtk4.IdleAdd(func() {
					a.kismetOnline = true
					a.kismetAuth = false
					a.updateScanButton()
					a.setStatus("Kismet ready")
					a.ensureGPSThenScan()
				})
				return
			}
			if errors.Is(err, errKismetAuth) {
				gtk4.IdleAdd(func() {
					a.kismetOnline = true
					a.kismetAuth = true
					a.updateScanButton()
					a.setStatus("Kismet started, but API authentication is required — configure kismet.api_key in " + a.configPath)
				})
				return
			}
			if ctx.Err() != nil {
				gtk4.IdleAdd(func() {
					a.setStatus("Kismet started, but the API did not become ready")
				})
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(400 * time.Millisecond):
			}
		}
	}()
}

func (a *appState) ensureGPSThenScan() {
	if a.gps != "gpsd" {
		a.startScan()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	active, err := a.gpsService.IsActive(ctx)
	if err == nil && active {
		a.startScan()
		return
	}
	exists, existsErr := a.gpsService.Exists(ctx)
	if existsErr != nil || !exists {
		a.setStatus("gpsd.service is not installed — continuing without GPS")
		a.startScan()
		return
	}
	a.ensureServiceStarted(a.gpsService, "Start gpsd", a.startScan)
}

func (a *appState) showActionPasswordDialog(title string, action func(context.Context, string) error, onStarted func()) {
	dialog := gtk4.WindowNew()
	dialog.SetTitle(title)
	dialog.SetModal(true)
	dialog.SetTransientFor(a.window)
	dialog.SetDefaultSize(420, 190)

	box := gtk4.BoxNew(gtk4.OrientationVertical, 8)
	box.SetMarginTop(12)
	box.SetMarginBottom(12)
	box.SetMarginStart(12)
	box.SetMarginEnd(12)
	label := gtk4.LabelNew(fmt.Sprintf("sudo password for %s", currentUser()))
	label.SetXAlign(0)
	box.Append(&label.Widget)
	password := gtk4.EntryNew()
	password.SetVisibility(false)
	password.SetPlaceholder("password")
	box.Append(&password.Widget)
	errorLabel := gtk4.LabelNew("")
	errorLabel.SetXAlign(0)
	errorLabel.SetWrap(true)
	errorLabel.AddCSSClass("error")
	box.Append(&errorLabel.Widget)

	buttons := gtk4.BoxNew(gtk4.OrientationHorizontal, 6)
	cancelButton := gtk4.ButtonNewWithLabel("Cancel")
	cancelButton.OnClicked(dialog.Close)
	buttons.Append(&cancelButton.Widget)
	startButton := gtk4.ButtonNewWithLabel("Start")
	buttons.Append(&startButton.Widget)
	box.Append(&buttons.Widget)
	dialog.SetChild(&box.Widget)

	start := func() {
		value := password.GetText()
		if value == "" {
			errorLabel.SetText("password is required")
			return
		}
		startButton.SetSensitive(false)
		startButton.SetLabel("Starting...")
		errorLabel.SetText("")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := action(ctx, value)
			gtk4.IdleAdd(func() {
				if err != nil {
					startButton.SetSensitive(true)
					startButton.SetLabel("Start")
					errorLabel.SetText(err.Error())
					return
				}
				dialog.Close()
				onStarted()
			})
		}()
	}
	startButton.OnClicked(start)
	password.OnActivate(start)
	password.GrabFocus()
	dialog.Present()
}

func currentUser() string {
	if user := os.Getenv("SUDO_USER"); user != "" {
		return user
	}
	if user := os.Getenv("USER"); user != "" {
		return user
	}
	return "current user"
}

func (a *appState) scanSessionName() string {
	if a.initialName != "" {
		return a.initialName
	}
	return time.Now().Format("2006-01-02 15:04:05")
}

func (a *appState) startScan() {
	if a.scanCmd != nil {
		return
	}
	if a.backend == "kismet" {
		if err := a.checkKismet(); err != nil {
			a.setStatus(err.Error())
			return
		}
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
		"--gps-addr", a.gpsAddress,
		"--duration", a.duration.String(),
		"--interval", "3s",
		"--data", a.dataRoot,
		"--name", a.scanSessionName(),
		"--json",
	}
	if a.activeAtlas != "" {
		args = append(args, "--atlas", a.activeAtlas)
	}
	if a.activePoints != "" {
		args = append(args, "--points", a.activePoints)
	}
	if a.backend == "kismet" {
		args = append(args,
			"--kismet", a.kismetAddr,
			"--kismet-key", a.kismetKey,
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
	if a.config.Positioning.BeaconDB && a.config.Positioning.AllowOnline && a.config.Positioning.BeaconDBURL != "" {
		args = append(args, "--beacondb-url", a.config.Positioning.BeaconDBURL)
	}
	if a.config.Positioning.Wigle && a.config.Positioning.AllowOnline && a.config.Wigle.APIName != "" && a.config.Wigle.APIToken != "" {
		args = append(args, "--wigle-live")
	}
	a.scanOutput.Reset()
	a.scanError.Reset()
	cmd := exec.Command(a.ctlPath, args...)
	cmd.Stdout = &a.scanOutput
	cmd.Stderr = &a.scanError
	if a.config.Wigle.APIName != "" || a.config.Wigle.APIToken != "" {
		cmd.Env = append(os.Environ(),
			"WIGLE_API_NAME="+a.config.Wigle.APIName,
			"WIGLE_API_TOKEN="+a.config.Wigle.APIToken,
		)
	}
	if err := cmd.Start(); err != nil {
		a.setStatus("scan: " + err.Error())
		return
	}
	a.scanCmd = cmd
	a.scanning = true
	a.scanStarted = time.Now()
	a.updateScanButton()
	a.setStatus("scanning with " + a.backend + "...")
	a.watch = gtk4.TimeoutAdd(500, a.watchScan)
	go func() {
		err := cmd.Wait()
		gtk4.IdleAdd(func() { a.finishScan(err) })
	}()
}

var errKismetAuth = errors.New("Kismet authentication failed")

func (a *appState) checkKismet() error {
	address := strings.TrimRight(a.kismetAddr, "/") + "/system/status.json"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("Kismet address is invalid")
	}
	if a.kismetKey != "" {
		request.Header.Set("KISMET", a.kismetKey)
	}
	if a.kismetUser != "" || a.kismetPass != "" {
		request.SetBasicAuth(a.kismetUser, a.kismetPass)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("Kismet offline — start it or choose NetworkManager")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errKismetAuth
	default:
		return fmt.Errorf("Kismet API returned HTTP %d", response.StatusCode)
	}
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
	result, err := aggregate.AggregateSessionWithTowers(dir, a.sessionTowers(dir))
	if err == nil {
		a.estimates = result.APs
		a.sessionCells = cellPointsFromSummaries(result.Cells)
		a.cellLinks = append([]cellmatch.Link(nil), result.CellLinks...)
		a.cellTowerRanges = cellTowerRangesFromSites(result.CellSites)
		a.rebuildAccessPoints()
		a.lastViewportValid = false
		a.updateAPList()
		a.updateMap(result)
	}
	if fix, ok, err := store.LatestFix(dir); err == nil && ok {
		a.setPosition(fix)
	}
}

func (a *appState) finishScan(waitErr error) {
	if a.watch != 0 {
		gtk4.TimeoutRemove(a.watch)
		a.watch = 0
	}
	a.scanning = false
	a.scanCmd = nil
	a.updateScanButton()
	a.pollKismet()
	if waitErr != nil {
		message := strings.TrimSpace(a.scanError.String())
		if message == "" {
			message = waitErr.Error()
		}
		a.setStatus("scan failed: " + lastLines(message, 1))
		return
	}
	var summary struct {
		SessionID  string `json:"session_id"`
		SessionDir string `json:"session_dir"`
		Stats      struct {
			Scans              int64 `json:"scans"`
			Observations       int64 `json:"observations"`
			ClientObservations int64 `json:"client_observations"`
		} `json:"stats"`
	}
	if err := json.Unmarshal([]byte(lastJSONLine(a.scanOutput.String())), &summary); err != nil {
		a.setStatus("scan finished, could not read summary")
		return
	}
	if summary.SessionID != "" {
		a.refreshSessions()
		a.loadSession(summary.SessionID, false)
		if a.activeAtlas != "" {
			a.refreshPointsCache()
		}
	}
	a.setStatus(fmt.Sprintf("scan finished: %d APs, %d clients in %d scans",
		summary.Stats.Observations, summary.Stats.ClientObservations, summary.Stats.Scans))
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
