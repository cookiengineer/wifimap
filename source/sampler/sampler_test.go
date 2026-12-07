package sampler

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wifimap/location"
	"wifimap/model"
	"wifimap/scanner/mock"
	"wifimap/store"
)

func TestRunOnce(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)
	writer, err := st.NewSession(store.NewSessionOptions{Name: "sampler test"})
	if err != nil {
		t.Fatal(err)
	}
	loc, err := location.New("mock", location.Options{Lat: 52.5, Lon: 13.4, AccuracyMeters: 4})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := Run(context.Background(), mock.New(), loc, writer, Options{Once: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if stats.Scans != 1 || stats.Observations != 3 || stats.Fixes != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	file, err := os.Open(filepath.Join(writer.Dir(), store.ScansFile))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		t.Fatal("no scan line")
	}
	var batch model.ScanBatch
	if err := json.Unmarshal(scanner.Bytes(), &batch); err != nil {
		t.Fatal(err)
	}
	if batch.Origin != model.OriginMock || batch.Fix == nil || len(batch.APs) != 3 {
		t.Fatalf("unexpected batch: %+v", batch)
	}
}

func TestInterval(t *testing.T) {
	dir := t.TempDir()
	st := store.New(dir)
	writer, err := st.NewSession(store.NewSessionOptions{Name: "interval test"})
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := location.New("mock", location.Options{Lat: 52.5, Lon: 13.4})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	stats, err := Run(ctx, mock.New(), loc, writer, Options{Interval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if stats.Scans < 2 {
		t.Fatalf("expected multiple scans, got %+v", stats)
	}
}
