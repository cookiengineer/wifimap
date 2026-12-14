// Package aggregate derives per-BSSID estimates from raw scan batches.
package aggregate

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wifimap/cellmatch"
	"wifimap/model"
	"wifimap/osmtowers"
	"wifimap/store"
)

// Estimate is the derived position of an access point.
type Estimate struct {
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	RadiusM    float64 `json:"radius_m"`
	Method     string  `json:"method"`
	Positioned int64   `json:"positioned_observations"`
}

// Best is the strongest single observation.
type Best struct {
	RSSIDBM int     `json:"rssi_dbm"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

// APSummary is the derived record for one BSSID.
type APSummary struct {
	BSSID        string    `json:"bssid"`
	SSID         string    `json:"ssid"`
	Security     string    `json:"security,omitempty"`
	Observations int64     `json:"observations"`
	FirstSeen    string    `json:"first_seen,omitempty"`
	LastSeen     string    `json:"last_seen,omitempty"`
	Estimate     *Estimate `json:"estimate,omitempty"`
	Best         *Best     `json:"best,omitempty"`
}

// ClientSummary is the derived record for one Wi-Fi station MAC.
//
// Clients move, so this deliberately keeps only sighting metadata and the
// strongest observed position. It does not calculate a fixed-device estimate
// the way APSummary does.
type ClientSummary struct {
	MAC          string   `json:"mac"`
	BSSID        string   `json:"bssid,omitempty"`
	SSID         string   `json:"ssid,omitempty"`
	ProbedSSIDs  []string `json:"probed_ssids,omitempty"`
	Randomized   bool     `json:"randomized,omitempty"`
	Observations int64    `json:"observations"`
	FirstSeen    string   `json:"first_seen,omitempty"`
	LastSeen     string   `json:"last_seen,omitempty"`
	Best         *Best    `json:"best,omitempty"`
}

// CellSummary is the derived record for one cell key.
type CellSummary struct {
	CellKey      string    `json:"cell_key"`
	Type         string    `json:"type"`
	NetworkName  string    `json:"network_name,omitempty"`
	MCC          string    `json:"mcc,omitempty"`
	MNC          string    `json:"mnc,omitempty"`
	LAC          int64     `json:"lac,omitempty"`
	CID          int64     `json:"cid,omitempty"`
	TAC          int64     `json:"tac,omitempty"`
	PCI          int       `json:"pci,omitempty"`
	ARFCN        int       `json:"arfcn,omitempty"`
	SiteKey      string    `json:"site_key,omitempty"`
	Observations int64     `json:"observations"`
	FirstSeen    string    `json:"first_seen,omitempty"`
	LastSeen     string    `json:"last_seen,omitempty"`
	Estimate     *Estimate `json:"estimate,omitempty"`
	Best         *Best     `json:"best,omitempty"`
}

// Result is the content of wifi.json.
type Result struct {
	V           int              `json:"v"`
	Session     string           `json:"session,omitempty"`
	GeneratedAt string           `json:"generated_at"`
	APs         []APSummary      `json:"aps"`
	Cells       []CellSummary    `json:"cells,omitempty"`
	Clients     []ClientSummary  `json:"clients,omitempty"`
	CellSites   []cellmatch.Site `json:"cell_sites,omitempty"`
	CellLinks   []cellmatch.Link `json:"cell_links,omitempty"`
}

type apState struct {
	summary APSummary

	observations int64
	positioned   int64
	sumW         float64
	sumLatW      float64
	sumLonW      float64
	sumLat2W     float64
	sumLon2W     float64
	sumEPH       float64
}

type cellState struct {
	summary CellSummary

	observations int64
	positioned   int64
	sumW         float64
	sumLatW      float64
	sumLonW      float64
	sumLat2W     float64
	sumLon2W     float64
	sumEPH       float64
}

type clientState struct {
	summary      ClientSummary
	observations int64
	probed       map[string]bool
}

// AggregateSession reads scans.jsonl from a session directory and writes
// wifi.json next to it.
func AggregateSession(sessionDir string) (*Result, error) {
	return AggregateSessionWithTowers(sessionDir, nil)
}

// AggregateSessionWithTowers is like AggregateSession but resolves cell sites
// against cached OpenStreetMap communication towers when available.
func AggregateSessionWithTowers(sessionDir string, towers []osmtowers.Tower) (*Result, error) {
	path := filepath.Join(sessionDir, store.ScansFile)
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	states := map[string]*apState{}
	cellStates := map[string]*cellState{}
	clientStates := map[string]*clientState{}
	cellSamples := make([]cellmatch.Observation, 0)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		raw := scanner.Bytes()
		if len(raw) == 0 {
			continue
		}
		var batch model.ScanBatch
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		for _, obs := range batch.APs {
			if obs.BSSID == "" {
				continue
			}
			state := states[obs.BSSID]
			if state == nil {
				state = &apState{
					summary: APSummary{
						BSSID:    obs.BSSID,
						SSID:     obs.SSID,
						Security: obs.Security,
					},
				}
				states[obs.BSSID] = state
			}
			if state.summary.SSID == "" && obs.SSID != "" {
				state.summary.SSID = obs.SSID
			}
			if state.summary.Security == "" && obs.Security != "" {
				state.summary.Security = obs.Security
			}
			state.observations++
			if batch.TS != "" {
				if state.summary.FirstSeen == "" || batch.TS < state.summary.FirstSeen {
					state.summary.FirstSeen = batch.TS
				}
				if state.summary.LastSeen == "" || batch.TS > state.summary.LastSeen {
					state.summary.LastSeen = batch.TS
				}
			}

			if batch.Fix == nil || obs.RSSIDBM == nil {
				continue
			}
			lat := batch.Fix.Lat
			lon := batch.Fix.Lon
			if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
				continue
			}
			eph := 20.0
			if batch.Fix.EPHM != nil && *batch.Fix.EPHM > 0 {
				eph = *batch.Fix.EPHM
			}
			weight := math.Pow(10, float64(*obs.RSSIDBM)/10)
			if weight <= 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
				continue
			}
			weight *= 1 / (eph*eph + 25)

			state.positioned++
			state.sumW += weight
			state.sumLatW += weight * lat
			state.sumLonW += weight * lon
			state.sumLat2W += weight * lat * lat
			state.sumLon2W += weight * lon * lon
			state.sumEPH += eph

			if state.summary.Best == nil || *obs.RSSIDBM > state.summary.Best.RSSIDBM {
				state.summary.Best = &Best{RSSIDBM: *obs.RSSIDBM, Lat: lat, Lon: lon}
			}
		}
		for _, obs := range batch.Cells {
			if obs.CellKey == "" {
				continue
			}
			state := cellStates[obs.CellKey]
			if state == nil {
				state = &cellState{
					summary: CellSummary{
						CellKey:     obs.CellKey,
						Type:        obs.Type,
						NetworkName: obs.NetworkName,
						MCC:         obs.MCC,
						MNC:         obs.MNC,
						LAC:         obs.LAC,
						CID:         obs.CID,
						TAC:         obs.TAC,
						PCI:         obs.PCI,
						ARFCN:       obs.ARFCN,
					},
				}
				cellStates[obs.CellKey] = state
			}
			if state.summary.NetworkName == "" && obs.NetworkName != "" {
				state.summary.NetworkName = obs.NetworkName
			}
			state.observations++
			if batch.TS != "" {
				if state.summary.FirstSeen == "" || batch.TS < state.summary.FirstSeen {
					state.summary.FirstSeen = batch.TS
				}
				if state.summary.LastSeen == "" || batch.TS > state.summary.LastSeen {
					state.summary.LastSeen = batch.TS
				}
			}
			if batch.Fix == nil || obs.SignalDBM == nil {
				continue
			}
			lat := batch.Fix.Lat
			lon := batch.Fix.Lon
			if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
				continue
			}
			eph := 20.0
			if batch.Fix.EPHM != nil && *batch.Fix.EPHM > 0 {
				eph = *batch.Fix.EPHM
			}
			signal := *obs.SignalDBM
			if signal >= 0 {
				continue
			}
			cellSamples = append(cellSamples, cellmatch.Observation{
				CellKey:   obs.CellKey,
				Type:      obs.Type,
				MCC:       obs.MCC,
				MNC:       obs.MNC,
				LAC:       obs.LAC,
				TAC:       obs.TAC,
				CID:       obs.CID,
				PCI:       obs.PCI,
				ARFCN:     obs.ARFCN,
				SignalDBM: signal,
				Lat:       lat,
				Lon:       lon,
				EPHM:      eph,
				TS:        batch.TS,
			})
			weight := math.Pow(10, float64(signal)/10)
			if weight <= 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
				continue
			}
			weight *= 1 / (eph*eph + 25)

			state.positioned++
			state.sumW += weight
			state.sumLatW += weight * lat
			state.sumLonW += weight * lon
			state.sumLat2W += weight * lat * lat
			state.sumLon2W += weight * lon * lon
			state.sumEPH += eph

			if state.summary.Best == nil || signal > state.summary.Best.RSSIDBM {
				state.summary.Best = &Best{RSSIDBM: signal, Lat: lat, Lon: lon}
			}
		}
		for _, obs := range batch.Clients {
			mac := strings.ToLower(strings.TrimSpace(obs.MAC))
			if mac == "" {
				continue
			}
			state := clientStates[mac]
			if state == nil {
				state = &clientState{
					summary: ClientSummary{
						MAC:        mac,
						BSSID:      strings.ToLower(obs.BSSID),
						SSID:       obs.SSID,
						Randomized: obs.Randomized,
					},
					probed: map[string]bool{},
				}
				clientStates[mac] = state
			}
			if obs.BSSID != "" {
				state.summary.BSSID = strings.ToLower(obs.BSSID)
			}
			if obs.SSID != "" {
				state.summary.SSID = obs.SSID
			}
			for _, ssid := range obs.ProbedSSIDs {
				if ssid != "" {
					state.probed[ssid] = true
				}
			}
			state.observations++
			if batch.TS != "" {
				if state.summary.FirstSeen == "" || batch.TS < state.summary.FirstSeen {
					state.summary.FirstSeen = batch.TS
				}
				if state.summary.LastSeen == "" || batch.TS > state.summary.LastSeen {
					state.summary.LastSeen = batch.TS
				}
			}
			if batch.Fix == nil || obs.RSSIDBM == nil {
				continue
			}
			lat := batch.Fix.Lat
			lon := batch.Fix.Lon
			if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
				continue
			}
			if state.summary.Best == nil || *obs.RSSIDBM > state.summary.Best.RSSIDBM {
				state.summary.Best = &Best{RSSIDBM: *obs.RSSIDBM, Lat: lat, Lon: lon}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	result := &Result{
		V:           model.Version,
		Session:     filepath.Base(sessionDir),
		GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	for _, state := range states {
		state.summary.Observations = state.observations
		if state.sumW > 0 {
			meanLat := state.sumLatW / state.sumW
			meanLon := state.sumLonW / state.sumW
			varLat := math.Max(0, state.sumLat2W/state.sumW-meanLat*meanLat)
			varLon := math.Max(0, state.sumLon2W/state.sumW-meanLon*meanLon)
			latM := math.Sqrt(varLat) * 111320
			lonM := math.Sqrt(varLon) * 111320 * math.Cos(meanLat*math.Pi/180)
			radius := math.Sqrt(latM*latM+lonM*lonM) + state.sumEPH/float64(state.positioned) + 15
			if radius < 15 {
				radius = 15
			}
			state.summary.Estimate = &Estimate{
				Lat:        meanLat,
				Lon:        meanLon,
				RadiusM:    radius,
				Method:     "weighted-centroid",
				Positioned: state.positioned,
			}
		}
		result.APs = append(result.APs, state.summary)
	}
	sort.Slice(result.APs, func(i, j int) bool { return result.APs[i].BSSID < result.APs[j].BSSID })
	for _, state := range clientStates {
		state.summary.Observations = state.observations
		for ssid := range state.probed {
			state.summary.ProbedSSIDs = append(state.summary.ProbedSSIDs, ssid)
		}
		sort.Strings(state.summary.ProbedSSIDs)
		result.Clients = append(result.Clients, state.summary)
	}
	sort.Slice(result.Clients, func(i, j int) bool { return result.Clients[i].MAC < result.Clients[j].MAC })
	for _, state := range cellStates {
		state.summary.Observations = state.observations
		state.summary.SiteKey = cellmatch.SiteKeyFromParts(
			state.summary.Type,
			state.summary.MCC,
			state.summary.MNC,
			state.summary.LAC,
			state.summary.TAC,
			state.summary.CID,
		)
		if state.sumW > 0 {
			meanLat := state.sumLatW / state.sumW
			meanLon := state.sumLonW / state.sumW
			varLat := math.Max(0, state.sumLat2W/state.sumW-meanLat*meanLat)
			varLon := math.Max(0, state.sumLon2W/state.sumW-meanLon*meanLon)
			latM := math.Sqrt(varLat) * 111320
			lonM := math.Sqrt(varLon) * 111320 * math.Cos(meanLat*math.Pi/180)
			radius := math.Sqrt(latM*latM+lonM*lonM) + state.sumEPH/float64(state.positioned) + 15
			if radius < 15 {
				radius = 15
			}
			state.summary.Estimate = &Estimate{
				Lat:        meanLat,
				Lon:        meanLon,
				RadiusM:    radius,
				Method:     "own-weighted-centroid",
				Positioned: state.positioned,
			}
		}
		result.Cells = append(result.Cells, state.summary)
	}
	sort.Slice(result.Cells, func(i, j int) bool { return result.Cells[i].CellKey < result.Cells[j].CellKey })

	sites := cellmatch.Match(cellSamples, towers, cellmatch.Options{})
	result.CellSites = sites
	result.CellLinks = cellmatch.Links(cellSamples, sites)
	siteByKey := make(map[string]cellmatch.Site, len(sites))
	for _, site := range sites {
		siteByKey[site.SiteKey] = site
	}
	for index := range result.Cells {
		site, ok := siteByKey[result.Cells[index].SiteKey]
		if !ok || site.Lat == 0 && site.Lon == 0 {
			continue
		}
		radius := site.RadiusM
		if radius <= 0 {
			radius = 30
		}
		result.Cells[index].Estimate = &Estimate{
			Lat:        site.Lat,
			Lon:        site.Lon,
			RadiusM:    radius,
			Method:     site.Method,
			Positioned: int64(site.Observations),
		}
	}
	return result, nil
}

// WriteSession aggregates a session and writes wifi.json atomically.
func WriteSession(sessionDir string) (*Result, string, error) {
	return WriteSessionWithTowers(sessionDir, nil)
}

// WriteSessionWithTowers aggregates a session with optional tower matching and
// writes wifi.json atomically.
func WriteSessionWithTowers(sessionDir string, towers []osmtowers.Tower) (*Result, string, error) {
	result, err := AggregateSessionWithTowers(sessionDir, towers)
	if err != nil {
		return nil, "", err
	}
	if len(result.APs) == 0 && len(result.Cells) == 0 && len(result.Clients) == 0 {
		return result, "", errors.New("session contains no observations")
	}
	data, err := json.MarshalIndent(result, "", "\t")
	if err != nil {
		return nil, "", err
	}
	data = append(data, '\n')
	path := filepath.Join(sessionDir, store.WifiFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return nil, "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, "", err
	}
	return result, path, nil
}
