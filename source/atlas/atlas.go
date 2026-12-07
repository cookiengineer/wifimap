// Package atlas manages offline Protomaps PMTiles archives.
package atlas

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/protomaps/go-pmtiles/pmtiles"

	"wifimap/geo"
)

// Atlas describes an offline PMTiles archive.
type Atlas struct {
	Schema      string            `json:"schema"`
	Name        string            `json:"name"`
	Path        string            `json:"path"`
	Format      string            `json:"format"`
	TileType    string            `json:"tile_type"`
	MinZoom     int               `json:"min_zoom"`
	MaxZoom     int               `json:"max_zoom"`
	BBox        geo.Bounds        `json:"bbox"`
	Source      string            `json:"source,omitempty"`
	BuildDate   string            `json:"build_date,omitempty"`
	Attribution string            `json:"attribution,omitempty"`
	License     string            `json:"license,omitempty"`
	Tiles       uint64            `json:"tiles,omitempty"`
	SizeBytes   int64             `json:"size_bytes,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Covers reports whether the atlas bounds contain the requested bounds.
func Covers(atlas *Atlas, bounds geo.Bounds) bool {
	if atlas == nil {
		return false
	}
	// Tile extraction rounds the archive header to tile edges, so allow a
	// small edge tolerance instead of re-downloading for a few missing metres.
	const epsilon = 0.01
	return atlas.BBox.Min.Lat <= bounds.Min.Lat+epsilon &&
		atlas.BBox.Min.Lon <= bounds.Min.Lon+epsilon &&
		atlas.BBox.Max.Lat >= bounds.Max.Lat-epsilon &&
		atlas.BBox.Max.Lon >= bounds.Max.Lon-epsilon
}

// TileExtension returns the file extension used by the archive's tiles.
func (a *Atlas) TileExtension() string {
	switch a.TileType {
	case "mvt":
		return "mvt"
	case "png":
		return "png"
	case "jpeg", "jpg":
		return "jpg"
	case "webp":
		return "webp"
	case "avif":
		return "avif"
	case "mlt":
		return "mlt"
	default:
		return "mvt"
	}
}

// Load reads the PMTiles header and metadata from path.
func Load(path string) (*Atlas, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	headerBytes := make([]byte, pmtiles.HeaderV3LenBytes)
	if _, err := io.ReadFull(file, headerBytes); err != nil {
		return nil, fmt.Errorf("read PMTiles header: %w", err)
	}
	header, err := pmtiles.DeserializeHeader(headerBytes)
	if err != nil {
		return nil, fmt.Errorf("decode PMTiles header: %w", err)
	}

	metadata := map[string]any{}
	if header.MetadataLength > 0 {
		section := io.NewSectionReader(file, int64(header.MetadataOffset), int64(header.MetadataLength))
		metadata, err = pmtiles.DeserializeMetadata(section, header.InternalCompression)
		if err != nil {
			return nil, fmt.Errorf("decode PMTiles metadata: %w", err)
		}
	}

	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	atlas := &Atlas{
		Schema:   "wifimap/atlas/v1",
		Name:     name,
		Path:     path,
		Format:   "pmtiles",
		TileType: tileTypeName(header.TileType),
		MinZoom:  int(header.MinZoom),
		MaxZoom:  int(header.MaxZoom),
		BBox: geo.Bounds{
			Min: geo.Point{Lat: float64(header.MinLatE7) / 1e7, Lon: float64(header.MinLonE7) / 1e7},
			Max: geo.Point{Lat: float64(header.MaxLatE7) / 1e7, Lon: float64(header.MaxLonE7) / 1e7},
		},
		Tiles:     header.AddressedTilesCount,
		SizeBytes: info.Size(),
		Metadata:  stringMetadata(metadata),
	}
	if value := firstMetadata(metadata, "name", "title"); value != "" {
		atlas.Name = value
	}
	atlas.Source = firstMetadata(metadata, "source", "generator", "build_url")
	atlas.BuildDate = firstMetadata(metadata, "build_date", "build_time", "date")
	atlas.Attribution = firstMetadata(metadata, "attribution", "copyright")
	atlas.License = firstMetadata(metadata, "license")
	return atlas, nil
}

// SaveManifest writes atlas.json next to the archive.
func SaveManifest(atlas *Atlas, dir string) (string, error) {
	if dir == "" {
		dir = filepath.Dir(atlas.Path)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(atlas, "", "\t")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	path := filepath.Join(dir, "atlas.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// LoadManifest reads atlas.json from dir.
func LoadManifest(dir string) (*Atlas, error) {
	data, err := os.ReadFile(filepath.Join(dir, "atlas.json"))
	if err != nil {
		return nil, err
	}
	var atlas Atlas
	if err := json.Unmarshal(data, &atlas); err != nil {
		return nil, err
	}
	return &atlas, nil
}

func tileTypeName(value pmtiles.TileType) string {
	switch value {
	case pmtiles.Mvt:
		return "mvt"
	case pmtiles.Png:
		return "png"
	case pmtiles.Jpeg:
		return "jpeg"
	case pmtiles.Webp:
		return "webp"
	case pmtiles.Avif:
		return "avif"
	case pmtiles.Mlt:
		return "mlt"
	default:
		return "unknown"
	}
}

func stringMetadata(input map[string]any) map[string]string {
	if len(input) == 0 {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, value := range input {
		switch typed := value.(type) {
		case string:
			output[key] = typed
		case float64:
			output[key] = strconv.FormatFloat(typed, 'f', -1, 64)
		case bool:
			output[key] = strconv.FormatBool(typed)
		default:
			if data, err := json.Marshal(typed); err == nil {
				output[key] = string(data)
			}
		}
	}
	return output
}

func firstMetadata(input map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := input[key]; ok {
			if text, ok := value.(string); ok && text != "" {
				return text
			}
		}
	}
	return ""
}
