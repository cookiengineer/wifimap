// Package mock provides a deterministic scanner backend for tests.
package mock

import (
	"context"
	"sync/atomic"

	"wifimap/model"
)

// Backend returns a small set of synthetic access points.
type Backend struct {
	calls atomic.Int64
}

// New returns a mock backend.
func New() *Backend { return &Backend{} }

func (b *Backend) Name() string { return model.OriginMock }

func (b *Backend) Close() error { return nil }

func (b *Backend) Scan(ctx context.Context) ([]model.Observation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	call := b.calls.Add(1)
	base := -55 - int(call%5)
	makeRSSI := func(delta int) *int {
		v := base + delta
		return &v
	}
	return []model.Observation{
		{
			BSSID:        "02:00:00:00:00:01",
			SSID:         "wifimap-mock-open",
			Security:     "OPEN",
			FrequencyMHz: 2412,
			Channel:      1,
			RSSIDBM:      makeRSSI(0),
			Type:         "WIFI",
		},
		{
			BSSID:        "02:00:00:00:00:02",
			SSID:         "wifimap-mock-wpa2",
			Security:     "WPA2",
			FrequencyMHz: 5180,
			Channel:      36,
			RSSIDBM:      makeRSSI(-12),
			Type:         "WIFI",
		},
		{
			BSSID:        "02:00:00:00:00:03",
			SSID:         "wifimap-mock-hidden",
			Security:     "WPA3",
			FrequencyMHz: 5955,
			Channel:      1,
			RSSIDBM:      makeRSSI(-25),
			Type:         "WIFI",
		},
	}, nil
}
