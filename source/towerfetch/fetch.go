// Package towerfetch downloads and caches OSM communication towers for one
// atlas area.
package towerfetch

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"wifimap/cache"
	"wifimap/geo"
	"wifimap/osmtowers"
)

// Options configures an area tower fetch.
type Options struct {
	Cache    *cache.Cache
	Area     string
	Bounds   geo.Bounds
	Endpoint string
	Atlas    string
	Refresh  bool
}

// Result describes a completed or skipped tower fetch.
type Result struct {
	Area    string           `json:"area"`
	Path    string           `json:"path,omitempty"`
	Meta    *cache.TowerMeta `json:"meta,omitempty"`
	Count   int              `json:"count"`
	Skipped bool             `json:"skipped,omitempty"`
}

// Run fetches communication towers for one atlas area unless a cached file
// exists and Refresh is false.
func Run(ctx context.Context, opts Options) (*Result, error) {
	if opts.Cache == nil {
		opts.Cache = cache.New("")
	}
	if opts.Area == "" {
		return nil, fmt.Errorf("tower area is required")
	}
	if !opts.Refresh {
		if towers, meta, err := opts.Cache.LoadAreaTowers(opts.Area); err == nil && len(towers) > 0 {
			return &Result{
				Area:    opts.Area,
				Path:    opts.Cache.TowersPathForArea(opts.Area),
				Meta:    meta,
				Count:   len(towers),
				Skipped: true,
			}, nil
		}
	}
	towers, err := osmtowers.FetchOverpass(ctx, opts.Bounds, opts.Endpoint)
	if err != nil {
		return nil, err
	}
	meta := cache.TowerMeta{
		Schema:      osmtowers.Schema,
		Area:        opts.Area,
		BBox:        opts.Bounds,
		Source:      "openstreetmap",
		License:     osmtowers.License,
		Attribution: "© OpenStreetMap contributors",
		FetchedAt:   time.Now().UTC().Format(time.RFC3339),
		Count:       len(towers),
	}
	if opts.Atlas != "" {
		meta.Atlas = filepath.Base(opts.Atlas)
	}
	path, err := opts.Cache.WriteAreaTowers(opts.Area, meta, towers)
	if err != nil {
		return nil, err
	}
	return &Result{
		Area:  opts.Area,
		Path:  path,
		Meta:  &meta,
		Count: len(towers),
	}, nil
}
