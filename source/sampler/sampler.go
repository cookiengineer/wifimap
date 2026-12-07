// Package sampler ties a scanner backend, a location provider, and a session
// writer together.
package sampler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"wifimap/location"
	"wifimap/model"
	"wifimap/scanner"
	"wifimap/store"
)

// Options controls the scan loop.
type Options struct {
	Interval             time.Duration
	Once                 bool
	MaxConsecutiveErrors int
	FixTimeout           time.Duration
	Logger               *log.Logger
}

// Stats summarises a sampler run.
type Stats struct {
	Scans        int64  `json:"scans"`
	Observations int64  `json:"observations"`
	Fixes        int64  `json:"fixes"`
	Errors       int64  `json:"errors"`
	StartedAt    string `json:"started_at"`
	EndedAt      string `json:"ended_at"`
	DurationMS   int64  `json:"duration_ms"`
}

// Run performs scans until ctx is cancelled, the duration is reached, or the
// scanner fails repeatedly.
func Run(ctx context.Context, backend scanner.Backend, loc location.Provider, writer *store.SessionWriter, opts Options) (stats Stats, err error) {
	if backend == nil {
		return Stats{}, fmt.Errorf("nil scanner backend")
	}
	if writer == nil {
		return Stats{}, fmt.Errorf("nil session writer")
	}
	if opts.Interval <= 0 {
		opts.Interval = 3 * time.Second
	}
	if opts.MaxConsecutiveErrors <= 0 {
		opts.MaxConsecutiveErrors = 3
	}
	if opts.FixTimeout <= 0 {
		opts.FixTimeout = 3 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = log.New(io.Discard, "", 0)
	}

	started := time.Now()
	stats = Stats{StartedAt: started.UTC().Format(time.RFC3339Nano)}
	defer func() {
		ended := time.Now()
		stats.EndedAt = ended.UTC().Format(time.RFC3339Nano)
		stats.DurationMS = ended.Sub(started).Milliseconds()
	}()

	consecutiveErrors := 0
	runOnce := func() error {
		scanStarted := time.Now()
		observations, err := backend.Scan(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			stats.Errors++
			consecutiveErrors++
			opts.Logger.Printf("scan error: %v", err)
			if consecutiveErrors >= opts.MaxConsecutiveErrors {
				return fmt.Errorf("scanner failed %d times: %w", consecutiveErrors, err)
			}
			return nil
		}
		consecutiveErrors = 0
		scanEnded := time.Now()

		var fix *model.GPSFix
		if loc != nil {
			fixCtx, cancel := context.WithTimeout(ctx, opts.FixTimeout)
			fixValue, fixErr := loc.Current(fixCtx)
			cancel()
			if fixErr == nil {
				fix = &fixValue
				stats.Fixes++
				if err := writer.AppendGPS(fixValue); err != nil {
					return fmt.Errorf("append GPS fix: %w", err)
				}
			} else if !errors.Is(fixErr, location.ErrNoFix) && ctx.Err() == nil {
				opts.Logger.Printf("GPS error: %v", fixErr)
			}
		}

		batch := model.ScanBatch{
			V:          model.Version,
			TS:         scanEnded.UTC().Format(time.RFC3339Nano),
			DurationMS: scanEnded.Sub(scanStarted).Milliseconds(),
			Origin:     backend.Name(),
			APs:        observations,
		}
		if fix != nil {
			summary := &model.FixSummary{
				Lat:  fix.Lat,
				Lon:  fix.Lon,
				EPHM: fix.EPHM,
				Mode: fix.Mode,
			}
			if fixTime, err := time.Parse(time.RFC3339Nano, fix.TS); err == nil {
				age := scanEnded.Sub(fixTime).Milliseconds()
				if age > 0 {
					summary.AgeMS = age
				}
			}
			batch.Fix = summary
		}
		if err := writer.AppendScan(batch); err != nil {
			return fmt.Errorf("append scan: %w", err)
		}
		stats.Scans++
		stats.Observations += int64(len(observations))
		opts.Logger.Printf("scan %d: %d APs", stats.Scans, len(observations))
		return nil
	}

	if opts.Once {
		if err := runOnce(); err != nil && !errors.Is(err, context.Canceled) {
			return stats, err
		}
		return stats, nil
	}

	if err := runOnce(); err != nil {
		return stats, err
	}

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return stats, nil
		case <-ticker.C:
			if err := runOnce(); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return stats, nil
				}
				return stats, err
			}
		}
	}
}
