// Package cache manages disposable wifimap data below the XDG cache
// directory: offline atlases, per-area Wi-Fi point exports, and the last
// viewed atlas/view.
package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// StateSchema is the schema of state.json.
	StateSchema = "wifimap/cache-state/v1"
	// PointsSchema is the schema of a points document or sidecar.
	PointsSchema = "wifimap/points/v1"
	// PointsGeneration is bumped when the derived point fields change and
	// existing points files must be regenerated.
	PointsGeneration = 5
)

// Cache is a wifimap cache root.
type Cache struct {
	Root string
}

// Debugf prints cache diagnostics when WIFIMAP_DEBUG_CACHE is set.
func Debugf(format string, args ...any) {
	if os.Getenv("WIFIMAP_DEBUG_CACHE") == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "cache: "+format+"\n", args...)
}

// DefaultRoot returns $XDG_CACHE_HOME/wifimap or ~/.cache/wifimap.
func DefaultRoot() string {
	if root := os.Getenv("XDG_CACHE_HOME"); root != "" {
		return filepath.Join(root, "wifimap")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "wifimap-cache"
	}
	return filepath.Join(home, ".cache", "wifimap")
}

// New returns a cache rooted at root. An empty root uses DefaultRoot.
func New(root string) *Cache {
	if root == "" {
		root = DefaultRoot()
	}
	return &Cache{Root: root}
}

// AtlasesDir returns the directory containing PMTiles archives.
func (c *Cache) AtlasesDir() string {
	return filepath.Join(c.Root, "atlases")
}

// TowersDir returns the directory containing cached OSM communication towers.
func (c *Cache) TowersDir() string {
	return filepath.Join(c.Root, "towers")
}

// PointsDir returns the directory containing per-area Wi-Fi point files.
func (c *Cache) PointsDir() string {
	return filepath.Join(c.Root, "points")
}

// StatePath returns the path of the cache state file.
func (c *Cache) StatePath() string {
	return filepath.Join(c.Root, "state.json")
}

// EnsureDirs creates the cache directories with private permissions.
func (c *Cache) EnsureDirs() error {
	for _, dir := range []string{c.Root, c.AtlasesDir(), c.TowersDir(), c.PointsDir()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// AreaName returns the basename of path without its extension. For example,
// berlin-de.pmtiles becomes berlin-de.
func AreaName(path string) string {
	base := filepath.Base(strings.TrimSpace(path))
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// AtlasPathForArea returns the canonical cache path for an area atlas.
func (c *Cache) AtlasPathForArea(area string) string {
	return filepath.Join(c.AtlasesDir(), area+".pmtiles")
}

// PointsPathForArea returns the canonical cache path for an area points file.
func (c *Cache) PointsPathForArea(area string) string {
	return filepath.Join(c.PointsDir(), area+".jsonl")
}

// ResolveAtlas resolves an absolute path, a relative path, or a cache basename.
func (c *Cache) ResolveAtlas(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if filepath.IsAbs(value) {
		return value, nil
	}
	if _, err := os.Stat(value); err == nil {
		return filepath.Abs(value)
	}
	base := filepath.Base(value)
	names := []string{base}
	if filepath.Ext(base) == "" {
		names = append(names, base+".pmtiles")
	}
	for _, name := range names {
		candidate := filepath.Join(c.AtlasesDir(), name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("atlas %q not found", value)
}

// ResolvePoints resolves a path or basename to a points file. A bare basename
// is resolved below the cache points directory. If the name has no extension,
// .jsonl is appended.
func (c *Cache) ResolvePoints(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if filepath.IsAbs(value) {
		return value
	}
	if strings.ContainsRune(value, os.PathSeparator) {
		absolute, err := filepath.Abs(value)
		if err == nil {
			return absolute
		}
		return value
	}
	extension := strings.ToLower(filepath.Ext(value))
	if extension != ".jsonl" && extension != ".json" {
		value += ".jsonl"
	}
	return filepath.Join(c.PointsDir(), value)
}

// MetaPath returns the sidecar metadata path for a JSONL points file.
func MetaPath(pointsPath string) string {
	extension := filepath.Ext(pointsPath)
	if strings.EqualFold(extension, ".jsonl") {
		return strings.TrimSuffix(pointsPath, extension) + ".meta.json"
	}
	return ""
}

// MigrateAtlases moves PMTiles files from the old data-root atlas directory
// into the cache. Existing cache files are kept.
func (c *Cache) MigrateAtlases(dataRoot string) (int, error) {
	if dataRoot == "" {
		return 0, nil
	}
	if err := c.EnsureDirs(); err != nil {
		return 0, err
	}
	sourceDir := filepath.Join(dataRoot, "atlases")
	files, err := filepath.Glob(filepath.Join(sourceDir, "*.pmtiles"))
	if err != nil {
		return 0, err
	}
	moved := 0
	for _, source := range files {
		destination := filepath.Join(c.AtlasesDir(), filepath.Base(source))
		if _, err := os.Stat(destination); err == nil {
			continue
		}
		if err := os.Rename(source, destination); err != nil {
			if err := copyFile(source, destination); err != nil {
				return moved, err
			}
			_ = os.Remove(source)
		}
		moved++
	}
	return moved, nil
}

// AtlasFiles returns all cached PMTiles files sorted by name.
func (c *Cache) AtlasFiles() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(c.AtlasesDir(), "*.pmtiles"))
	if err != nil {
		return nil, err
	}
	return files, nil
}

func copyFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	out, err := os.Create(destination)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		_ = out.Close()
		_ = os.Remove(destination)
		return err
	}
	return out.Close()
}
