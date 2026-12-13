// Package store persists scan sessions as append-only JSONL plus a small
// atomic metadata document.
package store

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"wifimap/model"
)

const (
	SessionSchema = "wifimap/session/v1"
	GPSFile       = "gps.jsonl"
	ScansFile     = "scans.jsonl"
	WifiFile      = "wifi.json"
	SessionFile   = "session.json"
)

// Store is a data root containing sessions/ and atlases/.
type Store struct {
	Root string
}

// DefaultRoot returns $XDG_DATA_HOME/wifimap or ~/.local/share/wifimap.
func DefaultRoot() string {
	if root := os.Getenv("XDG_DATA_HOME"); root != "" {
		return filepath.Join(root, "wifimap")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "wifimap-data"
	}
	return filepath.Join(home, ".local", "share", "wifimap")
}

// New returns a store rooted at root. An empty root uses DefaultRoot.
func New(root string) *Store {
	if root == "" {
		root = DefaultRoot()
	}
	return &Store{Root: root}
}

// SessionsDir returns the absolute sessions directory.
func (s *Store) SessionsDir() string {
	return filepath.Join(s.Root, "sessions")
}

// SessionDir returns the directory for a session id.
func (s *Store) SessionDir(id string) string {
	return filepath.Join(s.SessionsDir(), id)
}

// NewSessionOptions configures a new session.
type NewSessionOptions struct {
	Name   string
	Source string
	Device map[string]string
	Notes  string
	Wigle  *model.WigleProvenance
	Area   string
	Atlas  string
	Points string
}

// SessionWriter owns the open JSONL files of a session.
type SessionWriter struct {
	store   *Store
	dir     string
	meta    model.Session
	gps     *os.File
	scans   *os.File
	mu      sync.Mutex
	closed  bool
	gpsN    int64
	scansN  int64
	started time.Time
}

// NewSession creates a new session directory and opens its JSONL files.
func (s *Store) NewSession(opts NewSessionOptions) (*SessionWriter, error) {
	if err := os.MkdirAll(s.SessionsDir(), 0o755); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id, err := newSessionID(now)
	if err != nil {
		return nil, err
	}
	dir := s.SessionDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	w := &SessionWriter{
		store:   s,
		dir:     dir,
		started: now,
		meta: model.Session{
			Schema:    SessionSchema,
			ID:        id,
			Name:      opts.Name,
			StartedAt: now.Format(time.RFC3339Nano),
			Status:    "active",
			Source:    opts.Source,
			Device:    opts.Device,
			Notes:     opts.Notes,
			Wigle:     opts.Wigle,
			Area:      opts.Area,
			Atlas:     opts.Atlas,
			Points:    opts.Points,
		},
	}

	if w.gps, err = os.OpenFile(filepath.Join(dir, GPSFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err != nil {
		return nil, err
	}
	if w.scans, err = os.OpenFile(filepath.Join(dir, ScansFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err != nil {
		_ = w.gps.Close()
		return nil, err
	}
	if err := w.writeMeta(); err != nil {
		_ = w.gps.Close()
		_ = w.scans.Close()
		return nil, err
	}
	return w, nil
}

// ID returns the session id.
func (w *SessionWriter) ID() string { return w.meta.ID }

// Dir returns the session directory.
func (w *SessionWriter) Dir() string { return w.dir }

// Meta returns a copy of the session metadata.
func (w *SessionWriter) Meta() model.Session { return w.meta }

// UpdateMeta mutates the session metadata and rewrites session.json. It is
// used by importers to preserve source timestamps and device details.
func (w *SessionWriter) UpdateMeta(update func(*model.Session)) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fmt.Errorf("session is closed")
	}
	update(&w.meta)
	return w.writeMeta()
}

// SetWigle updates the WiGLE import provenance and rewrites session.json.
func (w *SessionWriter) SetWigle(provenance *model.WigleProvenance) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fmt.Errorf("session is closed")
	}
	w.meta.Wigle = provenance
	return w.writeMeta()
}

// AppendGPS appends one fix to gps.jsonl.
func (w *SessionWriter) AppendGPS(fix model.GPSFix) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fmt.Errorf("session is closed")
	}
	if fix.V == 0 {
		fix.V = model.Version
	}
	if err := writeJSONLine(w.gps, fix); err != nil {
		return err
	}
	w.gpsN++
	return nil
}

// AppendScan appends one scan batch to scans.jsonl.
func (w *SessionWriter) AppendScan(batch model.ScanBatch) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fmt.Errorf("session is closed")
	}
	if batch.V == 0 {
		batch.V = model.Version
	}
	if err := writeJSONLine(w.scans, batch); err != nil {
		return err
	}
	w.scansN++
	return nil
}

// Close flushes and closes the session files and marks the session complete.
func (w *SessionWriter) Close() error {
	return w.finish("complete")
}

// Abort marks the session as incomplete and closes it.
func (w *SessionWriter) Abort() error {
	return w.finish("incomplete")
}

func (w *SessionWriter) finish(status string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	var firstErr error
	if w.gps != nil {
		if err := w.gps.Sync(); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := w.gps.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if w.scans != nil {
		if err := w.scans.Sync(); err != nil && firstErr == nil {
			firstErr = err
		}
		if err := w.scans.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	w.meta.EndedAt = time.Now().UTC().Format(time.RFC3339Nano)
	w.meta.Status = status
	if err := w.writeMeta(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (w *SessionWriter) writeMeta() error {
	data, err := json.MarshalIndent(w.meta, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := filepath.Join(w.dir, SessionFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(w.dir, SessionFile))
}

func writeJSONLine(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	_, err = w.Write([]byte{'\n'})
	return err
}

func newSessionID(t time.Time) (string, error) {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return t.Format("20060102T150405Z") + "-" + hex.EncodeToString(buf), nil
}

// SessionInfo is the summary returned by ListSessions.
type SessionInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at,omitempty"`
	Status    string `json:"status"`
	Source    string `json:"source,omitempty"`
	Dir       string `json:"dir"`
	GPS       int64  `json:"gps_records"`
	Scans     int64  `json:"scan_records"`
}

// ListSessions returns all sessions sorted by id.
func (s *Store) ListSessions() ([]SessionInfo, error) {
	entries, err := os.ReadDir(s.SessionsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var result []SessionInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(s.SessionsDir(), entry.Name())
		meta, err := LoadSession(dir)
		if err != nil {
			continue
		}
		result = append(result, SessionInfo{
			ID:        meta.ID,
			Name:      meta.Name,
			StartedAt: meta.StartedAt,
			EndedAt:   meta.EndedAt,
			Status:    meta.Status,
			Source:    meta.Source,
			Dir:       dir,
			GPS:       countLines(filepath.Join(dir, GPSFile)),
			Scans:     countLines(filepath.Join(dir, ScansFile)),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

// LoadSession reads session.json from dir.
func LoadSession(dir string) (model.Session, error) {
	var meta model.Session
	data, err := os.ReadFile(filepath.Join(dir, SessionFile))
	if err != nil {
		return meta, err
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, err
	}
	return meta, nil
}

// UpdateSessionMeta loads, mutates, and rewrites session.json after a writer
// has closed. It is used by importers that need to preserve source timestamps.
func UpdateSessionMeta(dir string, update func(*model.Session)) error {
	meta, err := LoadSession(dir)
	if err != nil {
		return err
	}
	update(&meta)
	data, err := json.MarshalIndent(meta, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := filepath.Join(dir, SessionFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, SessionFile))
}

// FindSession resolves an id or a path to a session directory.
func (s *Store) FindSession(idOrPath string) (string, error) {
	if idOrPath == "" {
		return "", fmt.Errorf("empty session")
	}
	if info, err := os.Stat(idOrPath); err == nil && info.IsDir() {
		if _, err := os.Stat(filepath.Join(idOrPath, SessionFile)); err == nil {
			return idOrPath, nil
		}
	}
	dir := s.SessionDir(idOrPath)
	if _, err := os.Stat(filepath.Join(dir, SessionFile)); err != nil {
		return "", fmt.Errorf("session %q not found", idOrPath)
	}
	return dir, nil
}

// LatestFix returns the last valid GPS record in a session.
func LatestFix(dir string) (model.GPSFix, bool, error) {
	var fix model.GPSFix
	ok, err := readLastJSONLine(filepath.Join(dir, GPSFile), &fix)
	return fix, ok, err
}

// LatestScan returns the last scan batch in a session.
func LatestScan(dir string) (model.ScanBatch, bool, error) {
	var batch model.ScanBatch
	ok, err := readLastJSONLine(filepath.Join(dir, ScansFile), &batch)
	return batch, ok, err
}

// ReadFixes returns all GPS fixes in a session.
func ReadFixes(dir string) ([]model.GPSFix, error) {
	file, err := os.Open(filepath.Join(dir, GPSFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()
	var fixes []model.GPSFix
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var fix model.GPSFix
		if err := json.Unmarshal(line, &fix); err != nil {
			continue
		}
		fixes = append(fixes, fix)
	}
	return fixes, scanner.Err()
}

func readLastJSONLine(path string, out any) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	defer file.Close()
	var last []byte
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		last = append(last[:0], line...)
	}
	if err := scanner.Err(); err != nil {
		return false, err
	}
	if len(last) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(last, out); err != nil {
		return false, err
	}
	return true, nil
}

func countLines(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var n int64
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) != "" {
			n++
		}
	}
	return n
}
