// Package location provides GPS position providers.
package location

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"wifimap/model"
)

// ErrNoFix means the provider is working but has no usable position yet.
var ErrNoFix = errors.New("no GPS fix")

// Provider returns the most recent usable position.
type Provider interface {
	Name() string
	Current(ctx context.Context) (model.GPSFix, error)
	Close() error
}

// Options configures a location provider.
type Options struct {
	Address        string
	Lat            float64
	Lon            float64
	AccuracyMeters float64
	StepMeters     float64
}

// New constructs a provider by name. Supported names: none, mock, gpsd.
func New(name string, opts Options) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "none":
		return noneProvider{}, nil
	case "mock":
		return newMock(opts), nil
	case "gpsd":
		return newGPSD(opts.Address)
	case "geoclue", "geoclue2":
		return NewGeoClue("")
	case "auto", "chain":
		return AutoChain(opts.Address), nil
	default:
		return nil, fmt.Errorf("unknown GPS provider %q", name)
	}
}

type noneProvider struct{}

func (noneProvider) Name() string { return "none" }
func (noneProvider) Current(context.Context) (model.GPSFix, error) {
	return model.GPSFix{}, ErrNoFix
}
func (noneProvider) Close() error { return nil }
