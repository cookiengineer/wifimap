package location

import (
	"context"

	"wifimap/model"
	"wifimap/positioning"
)

// FixLocator adapts a single-fix location provider (for example GeoClue) to
// the sampler's scan-based locator chain.
type FixLocator struct {
	Provider Provider
}

// LocateScan gets the current fix and converts it to a positioning result.
func (l FixLocator) LocateScan(ctx context.Context, _ []model.Observation) (*positioning.Result, error) {
	fix, err := l.Provider.Current(ctx)
	if err != nil {
		return nil, err
	}
	accuracy := 0.0
	if fix.EPHM != nil {
		accuracy = *fix.EPHM
	}
	return &positioning.Result{
		Lat:       fix.Lat,
		Lon:       fix.Lon,
		AccuracyM: accuracy,
		Method:    "provider-fix",
		Source:    l.Provider.Name(),
	}, nil
}
