package atlas

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/protomaps/go-pmtiles/pmtiles"

	"wifimap/geo"
)

// FetchOptions configures a PMTiles extraction.
type FetchOptions struct {
	Input      string
	Output     string
	BBox       string
	RegionFile string
	MinZoom    int
	MaxZoom    int
	Threads    int
	Overfetch  float32
	DryRun     bool
	Logger     *log.Logger
}

// Plan estimates the size of an extraction.
type Plan struct {
	BBox           geo.Bounds     `json:"bbox"`
	MinZoom        int            `json:"min_zoom"`
	MaxZoom        int            `json:"max_zoom"`
	TilesByZoom    map[int]uint64 `json:"tiles_by_zoom"`
	TotalTiles     uint64         `json:"total_tiles"`
	EstimatedBytes uint64         `json:"estimated_bytes"`
	AverageTile    uint64         `json:"average_tile_bytes"`
}

// ParseBBox parses "minLon,minLat,maxLon,maxLat".
func ParseBBox(value string) (geo.Bounds, error) {
	parts := strings.Split(value, ",")
	if len(parts) != 4 {
		return geo.Bounds{}, fmt.Errorf("bbox must be minLon,minLat,maxLon,maxLat")
	}
	values := make([]float64, 4)
	for i, part := range parts {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil {
			return geo.Bounds{}, fmt.Errorf("bbox value %q: %w", part, err)
		}
		values[i] = parsed
	}
	bounds := geo.Bounds{
		Min: geo.Point{Lat: values[1], Lon: values[0]},
		Max: geo.Point{Lat: values[3], Lon: values[2]},
	}
	if !bounds.Min.Valid() || !bounds.Max.Valid() || bounds.Min.Lat >= bounds.Max.Lat || bounds.Min.Lon >= bounds.Max.Lon {
		return geo.Bounds{}, fmt.Errorf("invalid bbox %q", value)
	}
	return bounds, nil
}

// DefaultAverageTileBytes approximates a compressed Protomaps vector tile.
// Sampled regional atlases average roughly 30-37 KB per tile.
const DefaultAverageTileBytes uint64 = 32 << 10

// MakePlan counts tiles for a bounding box and zoom range.
func MakePlan(bounds geo.Bounds, minZoom, maxZoom int) Plan {
	plan := Plan{
		BBox:        bounds,
		MinZoom:     minZoom,
		MaxZoom:     maxZoom,
		TilesByZoom: map[int]uint64{},
		AverageTile: DefaultAverageTileBytes,
	}
	for zoom := minZoom; zoom <= maxZoom; zoom++ {
		minX, minY, maxX, maxY := geo.TileRange(bounds, zoom)
		if minX > maxX || minY > maxY {
			continue
		}
		count := uint64(maxX-minX+1) * uint64(maxY-minY+1)
		plan.TilesByZoom[zoom] = count
		plan.TotalTiles += count
	}
	plan.EstimatedBytes = plan.TotalTiles * plan.AverageTile
	return plan
}

// Fetch extracts a Protomaps PMTiles region. Input may be a local .pmtiles
// file or an HTTP(S) URL. The output is written atomically.
func Fetch(ctx context.Context, opts FetchOptions) (*Atlas, error) {
	if opts.Input == "" {
		return nil, fmt.Errorf("atlas fetch: input is required")
	}
	if opts.Output == "" {
		return nil, fmt.Errorf("atlas fetch: output is required")
	}
	if opts.BBox == "" && opts.RegionFile == "" {
		return nil, fmt.Errorf("atlas fetch: bbox or region is required")
	}
	if opts.MinZoom < 0 || opts.MaxZoom < opts.MinZoom || opts.MaxZoom > 22 {
		return nil, fmt.Errorf("atlas fetch: invalid zoom range %d-%d", opts.MinZoom, opts.MaxZoom)
	}
	if opts.Threads <= 0 {
		opts.Threads = 4
	}
	if opts.Overfetch <= 0 {
		opts.Overfetch = 0.05
	}
	if opts.Logger == nil {
		opts.Logger = log.New(io.Discard, "", 0)
	}

	if err := os.MkdirAll(filepath.Dir(opts.Output), 0o755); err != nil {
		return nil, err
	}
	tmp := opts.Output + ".part"
	_ = os.Remove(tmp)
	err := pmtiles.Extract(
		ctx,
		opts.Logger,
		"",
		opts.Input,
		int8(opts.MinZoom),
		int8(opts.MaxZoom),
		opts.RegionFile,
		opts.BBox,
		tmp,
		opts.Threads,
		opts.Overfetch,
		opts.DryRun,
	)
	if err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if opts.DryRun {
		return nil, nil
	}
	if err := os.Rename(tmp, opts.Output); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	result, err := Load(opts.Output)
	if err != nil {
		return nil, err
	}
	result.Source = opts.Input
	if _, err := SaveManifest(result, filepath.Dir(opts.Output)); err != nil {
		return nil, err
	}
	return result, nil
}
