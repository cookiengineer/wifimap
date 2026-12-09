// Package osmtowers fetches and stores OpenStreetMap communication towers.
//
// The Protomaps basemap used by wifimap keeps named POIs only, so many
// man_made=tower / tower:type=communication nodes are missing from the
// downloaded PMTiles archive. This package provides an optional, cacheable
// tower source for atlas areas that is used by cell-site detection.
package osmtowers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Schema is the JSONL schema of a tower cache file.
const Schema = "wifimap/towers/v1"

// DefaultOverpassURL is the public Overpass API endpoint.
const DefaultOverpassURL = "https://overpass-api.de/api/interpreter"

// License is the license of OpenStreetMap-derived tower data.
const License = "ODbL-1.0"

// Tower is one physical communication tower or mast.
type Tower struct {
	OSMType    string  `json:"osm_type,omitempty"`
	OSMID      int64   `json:"osm_id,omitempty"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Name       string  `json:"name,omitempty"`
	HeightM    float64 `json:"height_m,omitempty"`
	Technology string  `json:"technology,omitempty"`
	Operator   string  `json:"operator,omitempty"`
	ManMade    string  `json:"man_made,omitempty"`
	TowerType  string  `json:"tower_type,omitempty"`
	Mobile     string  `json:"communication_mobile_phone,omitempty"`
	Source     string  `json:"source,omitempty"`
}

// LoadFile reads a tower JSONL file.
func LoadFile(path string) ([]Tower, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	towers := make([]Tower, 0)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var tower Tower
		if err := json.Unmarshal([]byte(raw), &tower); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		if tower.Lat == 0 && tower.Lon == 0 {
			continue
		}
		towers = append(towers, tower)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	sortTowers(towers)
	return towers, nil
}

// WriteFile writes a tower JSONL file atomically.
func WriteFile(path string, towers []Tower) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	writer := bufio.NewWriter(file)
	sorted := append([]Tower(nil), towers...)
	sortTowers(sorted)
	for _, tower := range sorted {
		data, err := json.Marshal(tower)
		if err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return err
		}
		if _, err := writer.Write(append(data, '\n')); err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := writer.Flush(); err != nil {
		_ = file.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// TowerKey returns a stable identity for a cached tower.
func TowerKey(tower Tower) string {
	if tower.OSMType != "" || tower.OSMID != 0 {
		return fmt.Sprintf("%s/%d", tower.OSMType, tower.OSMID)
	}
	return fmt.Sprintf("%.7f,%.7f", tower.Lat, tower.Lon)
}

func sortTowers(towers []Tower) {
	sort.SliceStable(towers, func(i, j int) bool {
		if towers[i].Lat != towers[j].Lat {
			return towers[i].Lat < towers[j].Lat
		}
		if towers[i].Lon != towers[j].Lon {
			return towers[i].Lon < towers[j].Lon
		}
		if towers[i].OSMType != towers[j].OSMType {
			return towers[i].OSMType < towers[j].OSMType
		}
		return towers[i].OSMID < towers[j].OSMID
	})
}

func parseHeight(value string) float64 {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return 0
	}
	start := -1
	for index, char := range value {
		if (char >= '0' && char <= '9') || char == '.' || char == ',' {
			if start < 0 {
				start = index
			}
			continue
		}
		if start >= 0 {
			value = value[start:index]
			break
		}
	}
	if start < 0 {
		return 0
	}
	if start > 0 {
		value = value[start:]
	}
	value = strings.ReplaceAll(value, ",", ".")
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || parsed <= 0 {
		return 0
	}
	return parsed
}

func firstTag(tags map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(tags[key]); value != "" {
			return value
		}
	}
	return ""
}

func isCommunicationTower(tags map[string]string) bool {
	if strings.EqualFold(tags["tower:type"], "communication") {
		return true
	}
	if strings.EqualFold(tags["man_made"], "communications_tower") {
		return true
	}
	return strings.EqualFold(tags["communication:mobile_phone"], "yes")
}
