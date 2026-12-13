package wigleapi

import (
	"context"
	"sort"
	"sync"
	"time"

	"wifimap/model"
	"wifimap/positioning"
)

// Locator uses WiGLE AP positions as a last-resort Wi-Fi positioning provider.
type Locator struct {
	Client  *Client
	MaxAPs  int
	MinRSSI int
	MinAPs  int
	Delay   time.Duration

	mu    sync.Mutex
	cache map[string]Network
}

// NewLocator returns a WiGLE AP locator.
func NewLocator(client *Client) *Locator {
	return &Locator{
		Client:  client,
		MaxAPs:  8,
		MinRSSI: -90,
		MinAPs:  3,
		Delay:   150 * time.Millisecond,
		cache:   map[string]Network{},
	}
}

// LocateScan implements the sampler locator interface.
func (l *Locator) LocateScan(ctx context.Context, scan []model.Observation) (*positioning.Result, error) {
	type measurement struct {
		bssid string
		rssi  int
	}
	var measurements []measurement
	for _, observation := range scan {
		if observation.RSSIDBM == nil || *observation.RSSIDBM < l.MinRSSI {
			continue
		}
		measurements = append(measurements, measurement{bssid: observation.BSSID, rssi: *observation.RSSIDBM})
	}
	sort.Slice(measurements, func(i, j int) bool { return measurements[i].rssi > measurements[j].rssi })
	if len(measurements) > l.MaxAPs {
		measurements = measurements[:l.MaxAPs]
	}
	if len(measurements) < l.MinAPs {
		return nil, positioning.ErrNoMatch
	}
	db := positioning.NewDB()
	for _, item := range measurements {
		network, ok := l.lookup(ctx, item.bssid)
		if !ok {
			continue
		}
		db.AddNetworks([]positioning.NetworkRecord{{
			BSSID:     network.NetID,
			SSID:      network.SSID,
			Lat:       network.Trilat,
			Lon:       network.Trilong,
			AccuracyM: 40,
			QoS:       network.QoS,
			Source:    "wigle",
		}})
	}
	result, err := db.Locate(scan, positioning.Options{MinAPs: l.MinAPs})
	if err != nil {
		return nil, err
	}
	result.Method = "wigle-ap-centroid"
	result.Source = "wigle"
	return result, nil
}

func (l *Locator) lookup(ctx context.Context, bssid string) (Network, bool) {
	l.mu.Lock()
	network, ok := l.cache[bssid]
	l.mu.Unlock()
	if ok {
		return network, true
	}
	page, err := l.Client.Search(ctx, SearchParams{NetID: bssid, ResultsPerPage: 1})
	if err != nil || page == nil || len(page.Networks) == 0 {
		return Network{}, false
	}
	network = page.Networks[0]
	l.mu.Lock()
	l.cache[bssid] = network
	l.mu.Unlock()
	if l.Delay > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(l.Delay):
		}
	}
	return network, network.Trilat != 0 || network.Trilong != 0
}
