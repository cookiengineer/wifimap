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
	"time"

	"wifimap/model"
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

// Result is the content of wifi.json.
type Result struct {
	V           int         `json:"v"`
	Session     string      `json:"session,omitempty"`
	GeneratedAt string      `json:"generated_at"`
	APs         []APSummary `json:"aps"`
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

// AggregateSession reads scans.jsonl from a session directory and writes
// wifi.json next to it.
func AggregateSession(sessionDir string) (*Result, error) {
	path := filepath.Join(sessionDir, store.ScansFile)
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	states := map[string]*apState{}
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
	return result, nil
}

// WriteSession aggregates a session and writes wifi.json atomically.
func WriteSession(sessionDir string) (*Result, string, error) {
	result, err := AggregateSession(sessionDir)
	if err != nil {
		return nil, "", err
	}
	if len(result.APs) == 0 {
		return result, "", errors.New("session contains no access point observations")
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
