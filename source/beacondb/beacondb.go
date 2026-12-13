// Package beacondb provides a direct Wi-Fi geolocation lookup using the
// MLS/Ichnaea-compatible beaconDB endpoint.
package beacondb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"wifimap/model"
	"wifimap/positioning"
)

// DefaultURL is the public beaconDB geolocation endpoint.
const DefaultURL = "https://api.beacondb.net/v1/geolocate"

// Client calls beaconDB.
type Client struct {
	URL       string
	UserAgent string
	HTTP      *http.Client
	MaxAPs    int
	MinRSSI   int
}

// New returns a beaconDB client.
func New(url string) *Client {
	if url == "" {
		url = DefaultURL
	}
	return &Client{
		URL:       url,
		UserAgent: "wifimap/0.1 (Wi-Fi mapping; local-first positioning)",
		HTTP:      &http.Client{Timeout: 15 * time.Second},
		MaxAPs:    12,
		MinRSSI:   -92,
	}
}

type accessPoint struct {
	MAC     string `json:"macAddress"`
	Signal  int    `json:"signalStrength"`
	Channel int    `json:"channel,omitempty"`
}

type request struct {
	WiFi []accessPoint `json:"wifiAccessPoints"`
}

type response struct {
	Location struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	} `json:"location"`
	Accuracy float64 `json:"accuracy"`
}

// LocateScan implements the sampler scan locator interface.
func (c *Client) LocateScan(ctx context.Context, scan []model.Observation) (*positioning.Result, error) {
	aps := make([]accessPoint, 0, len(scan))
	for _, observation := range scan {
		if observation.RSSIDBM == nil || *observation.RSSIDBM < c.MinRSSI {
			continue
		}
		aps = append(aps, accessPoint{
			MAC:     observation.BSSID,
			Signal:  *observation.RSSIDBM,
			Channel: observation.Channel,
		})
	}
	sort.Slice(aps, func(i, j int) bool { return aps[i].Signal > aps[j].Signal })
	if len(aps) > c.MaxAPs {
		aps = aps[:c.MaxAPs]
	}
	if len(aps) < 3 {
		return nil, positioning.ErrNoMatch
	}
	body, err := json.Marshal(request{WiFi: aps})
	if err != nil {
		return nil, err
	}
	requestHTTP, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	requestHTTP.Header.Set("Content-Type", "application/json")
	requestHTTP.Header.Set("Accept", "application/json")
	requestHTTP.Header.Set("User-Agent", c.UserAgent)
	responseHTTP, err := c.HTTP.Do(requestHTTP)
	if err != nil {
		return nil, err
	}
	defer responseHTTP.Body.Close()
	data, err := io.ReadAll(io.LimitReader(responseHTTP.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	if responseHTTP.StatusCode == http.StatusNotFound || responseHTTP.StatusCode == http.StatusBadRequest {
		return nil, positioning.ErrNoMatch
	}
	if responseHTTP.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("beaconDB HTTP %d: %s", responseHTTP.StatusCode, truncate(string(data), 300))
	}
	var result response
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("beaconDB JSON: %w", err)
	}
	if result.Location.Lat == 0 && result.Location.Lng == 0 {
		return nil, positioning.ErrNoMatch
	}
	accuracy := result.Accuracy
	if accuracy <= 0 {
		accuracy = 100
	}
	return &positioning.Result{
		Lat:       result.Location.Lat,
		Lon:       result.Location.Lng,
		AccuracyM: accuracy,
		Method:    "beacondb",
		Shared:    len(aps),
		Source:    "beacondb",
	}, nil
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
