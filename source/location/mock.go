package location

import (
	"context"
	"sync"
	"time"

	"wifimap/model"
)

type mockProvider struct {
	mu      sync.Mutex
	lat     float64
	lon     float64
	step    float64
	calls   int
	eph     float64
	started time.Time
}

func newMock(opts Options) *mockProvider {
	eph := opts.AccuracyMeters
	if eph <= 0 {
		eph = 5
	}
	return &mockProvider{
		lat:     opts.Lat,
		lon:     opts.Lon,
		step:    opts.StepMeters,
		eph:     eph,
		started: time.Now(),
	}
}

func (m *mockProvider) Name() string { return "mock" }

func (m *mockProvider) Close() error { return nil }

func (m *mockProvider) Current(ctx context.Context) (model.GPSFix, error) {
	if err := ctx.Err(); err != nil {
		return model.GPSFix{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++

	lat := m.lat
	lon := m.lon
	if m.step != 0 {
		// Move north by step metres per call. This keeps tests deterministic
		// while exercising the "device is moving" code path.
		lat += float64(m.calls) * m.step / 111320.0
	}
	now := time.Now().UTC()
	eph := m.eph
	alt := 0.0
	return model.GPSFix{
		V:         model.Version,
		TS:        now.Format(time.RFC3339Nano),
		MonoMS:    time.Since(m.started).Milliseconds(),
		Lat:       lat,
		Lon:       lon,
		AltM:      &alt,
		EPHM:      &eph,
		Mode:      3,
		Sats:      9,
		Source:    "mock",
		ValidTime: true,
	}, nil
}
