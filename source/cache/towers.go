package cache

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"wifimap/geo"
	"wifimap/osmtowers"
)

// TowerMeta is the sidecar metadata for an area tower file.
type TowerMeta struct {
	Schema      string     `json:"schema"`
	Area        string     `json:"area,omitempty"`
	BBox        geo.Bounds `json:"bbox"`
	Source      string     `json:"source,omitempty"`
	License     string     `json:"license,omitempty"`
	Attribution string     `json:"attribution,omitempty"`
	FetchedAt   string     `json:"fetched_at,omitempty"`
	Count       int        `json:"count"`
	Atlas       string     `json:"atlas,omitempty"`
}

// TowersPathForArea returns the canonical cache path for an area tower file.
func (c *Cache) TowersPathForArea(area string) string {
	return filepath.Join(c.TowersDir(), area+".jsonl")
}

// TowerMetaPathForArea returns the sidecar metadata path for an area tower file.
func (c *Cache) TowerMetaPathForArea(area string) string {
	return filepath.Join(c.TowersDir(), area+".meta.json")
}

// TowerFiles returns all cached area tower files sorted by name.
func (c *Cache) TowerFiles() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(c.TowersDir(), "*.jsonl"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// WriteAreaTowers writes one area tower file and its metadata atomically.
func (c *Cache) WriteAreaTowers(area string, meta TowerMeta, towers []osmtowers.Tower) (string, error) {
	if area == "" {
		return "", errors.New("tower area is required")
	}
	if err := c.EnsureDirs(); err != nil {
		return "", err
	}
	path := c.TowersPathForArea(area)
	if meta.Schema == "" {
		meta.Schema = osmtowers.Schema
	}
	if meta.Area == "" {
		meta.Area = area
	}
	if meta.Source == "" {
		meta.Source = "openstreetmap"
	}
	if meta.License == "" {
		meta.License = osmtowers.License
	}
	if meta.Attribution == "" {
		meta.Attribution = "© OpenStreetMap contributors"
	}
	if meta.FetchedAt == "" {
		meta.FetchedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if meta.Count == 0 {
		meta.Count = len(towers)
	}
	if err := osmtowers.WriteFile(path, towers); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(meta, "", "\t")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	metaPath := c.TowerMetaPathForArea(area)
	tmp := metaPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, metaPath); err != nil {
		return "", err
	}
	return path, nil
}

// LoadAreaTowers loads one area tower file and its metadata.
func (c *Cache) LoadAreaTowers(area string) ([]osmtowers.Tower, *TowerMeta, error) {
	towers, err := osmtowers.LoadFile(c.TowersPathForArea(area))
	if err != nil {
		return nil, nil, err
	}
	meta := &TowerMeta{
		Schema: osmtowers.Schema,
		Area:   area,
		Count:  len(towers),
	}
	if data, err := os.ReadFile(c.TowerMetaPathForArea(area)); err == nil {
		_ = json.Unmarshal(data, meta)
		if meta.Count == 0 {
			meta.Count = len(towers)
		}
		if meta.Schema == "" {
			meta.Schema = osmtowers.Schema
		}
	}
	return towers, meta, nil
}

// TowerAreaFiles returns all cached tower documents with parsed metadata.
func (c *Cache) TowerAreaFiles() ([]TowerMeta, error) {
	files, err := c.TowerFiles()
	if err != nil {
		return nil, err
	}
	result := make([]TowerMeta, 0, len(files))
	for _, path := range files {
		area := AreaName(path)
		_, meta, err := c.LoadAreaTowers(area)
		if err != nil {
			continue
		}
		result = append(result, *meta)
	}
	return result, nil
}
