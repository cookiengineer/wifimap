package location

import (
	"context"
	"errors"

	"wifimap/model"
)

// Chain tries providers in order and returns the first usable fix.
type Chain struct {
	providers []Provider
}

// NewChain returns a provider chain.
func NewChain(providers ...Provider) *Chain {
	return &Chain{providers: providers}
}

func (c *Chain) Name() string { return "chain" }

func (c *Chain) Close() error {
	var first error
	for _, provider := range c.providers {
		if err := provider.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (c *Chain) Current(ctx context.Context) (model.GPSFix, error) {
	var lastErr error
	for _, provider := range c.providers {
		fix, err := provider.Current(ctx)
		if err == nil {
			return fix, nil
		}
		lastErr = err
		if errors.Is(err, ErrNoFix) {
			continue
		}
	}
	if lastErr == nil {
		return model.GPSFix{}, ErrNoFix
	}
	return model.GPSFix{}, lastErr
}

// AutoChain returns gpsd followed by GeoClue2 when available. It is the
// portable default for a Pi/laptop with a GPS and a mobile Linux system with
// GeoClue installed.
func AutoChain(gpsdAddress string) Provider {
	providers := []Provider{newGPSDProvider(gpsdAddress)}
	if geoClue, err := NewGeoClue(""); err == nil {
		providers = append(providers, geoClue)
	}
	return NewChain(providers...)
}

func newGPSDProvider(address string) Provider {
	provider, err := newGPSD(address)
	if err != nil {
		return noneProvider{}
	}
	return provider
}
