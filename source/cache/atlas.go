package cache

import (
	"sort"

	"wifimap/atlas"
	"wifimap/geo"
)

// FindAtlas returns the smallest cached atlas that covers bounds.
func (c *Cache) FindAtlas(bounds geo.Bounds) (*atlas.Atlas, error) {
	files, err := c.AtlasFiles()
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var best *atlas.Atlas
	for _, path := range files {
		candidate, err := atlas.Load(path)
		if err != nil {
			continue
		}
		if !atlas.Covers(candidate, bounds) {
			continue
		}
		if best == nil || boundsArea(candidate.BBox) < boundsArea(best.BBox) {
			best = candidate
		}
	}
	return best, nil
}

// FindAtlasFile is like FindAtlas but returns the file path.
func (c *Cache) FindAtlasFile(bounds geo.Bounds) (string, error) {
	found, err := c.FindAtlas(bounds)
	if err != nil || found == nil {
		return "", err
	}
	return found.Path, nil
}

func boundsArea(bounds geo.Bounds) float64 {
	return (bounds.Max.Lat - bounds.Min.Lat) * (bounds.Max.Lon - bounds.Min.Lon)
}
