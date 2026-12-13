package wigleapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"wifimap/fixture"
	"wifimap/geo"
	"wifimap/positioning"
)

// Dataset is a bounded WiGLE pull.
type Dataset struct {
	Version   int        `json:"version"`
	FetchedAt string     `json:"fetched_at"`
	BBox      geo.Bounds `json:"bbox"`
	OnlyMine  bool       `json:"only_mine"`
	Networks  []Network  `json:"networks"`
	Details   []Detail   `json:"details,omitempty"`
}

// PullOptions configures a bounded WiGLE download.
type PullOptions struct {
	BBox        geo.Bounds
	OnlyMine    bool
	MaxNetworks int
	MaxDetails  int
	DetailDelay time.Duration
	RetryDelay  time.Duration
	MaxRetries  int
	Logger      *log.Logger
}

// PullProgress reports download progress.
type PullProgress struct {
	Phase   string
	Done    int
	Total   int
	Current string
}

// Pull downloads network records and, optionally, observation details.
func Pull(ctx context.Context, client *Client, opts PullOptions) (*Dataset, error) {
	if opts.Logger == nil {
		opts.Logger = log.New(os.Stderr, "wigle ", 0)
	}
	if opts.RetryDelay <= 0 {
		opts.RetryDelay = 20 * time.Second
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 2
	}
	dataset := &Dataset{
		Version:   1,
		FetchedAt: time.Now().UTC().Format(time.RFC3339Nano),
		BBox:      opts.BBox,
		OnlyMine:  opts.OnlyMine,
	}

	searchAfter := ""
	seen := map[string]bool{}
	for page := 0; page < 1000; page++ {
		result, err := retry(ctx, opts, func() (*SearchResult, error) {
			return client.Search(ctx, SearchParams{
				OnlyMine:       opts.OnlyMine,
				BBox:           &opts.BBox,
				ResultsPerPage: 100,
				SearchAfter:    searchAfter,
			})
		})
		if err != nil {
			return nil, err
		}
		for _, network := range result.Networks {
			if network.NetID == "" || seen[network.NetID] {
				continue
			}
			seen[network.NetID] = true
			dataset.Networks = append(dataset.Networks, network)
			if opts.MaxNetworks > 0 && len(dataset.Networks) >= opts.MaxNetworks {
				break
			}
		}
		opts.Logger.Printf("networks: %d (total reported %d)", len(dataset.Networks), result.TotalResults)
		if result.SearchAfter == "" || result.SearchAfter == searchAfter {
			break
		}
		if opts.MaxNetworks > 0 && len(dataset.Networks) >= opts.MaxNetworks {
			break
		}
		searchAfter = result.SearchAfter
	}

	if opts.MaxDetails > 0 {
		sort.SliceStable(dataset.Networks, func(i, j int) bool {
			if dataset.Networks[i].QoS != dataset.Networks[j].QoS {
				return dataset.Networks[i].QoS > dataset.Networks[j].QoS
			}
			return dataset.Networks[i].LastUpdate > dataset.Networks[j].LastUpdate
		})
		limit := opts.MaxDetails
		if limit > len(dataset.Networks) {
			limit = len(dataset.Networks)
		}
		for index := 0; index < limit; index++ {
			network := dataset.Networks[index]
			detail, err := retry(ctx, opts, func() (*Detail, error) {
				return client.Detail(ctx, network.NetID)
			})
			if err != nil {
				opts.Logger.Printf("detail %s failed: %v", network.NetID, err)
				continue
			}
			if detail != nil {
				dataset.Details = append(dataset.Details, *detail)
			}
			if index%10 == 0 {
				opts.Logger.Printf("details: %d/%d", index+1, limit)
			}
			if opts.DetailDelay > 0 {
				select {
				case <-ctx.Done():
					return dataset, ctx.Err()
				case <-time.After(opts.DetailDelay):
				}
			}
		}
	}
	return dataset, nil
}

func retry[T any](ctx context.Context, opts PullOptions, operation func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	for attempt := 0; attempt <= opts.MaxRetries; attempt++ {
		value, err := operation()
		if err == nil {
			return value, nil
		}
		lastErr = err
		var rate *RateLimitError
		if !errors.As(err, &rate) {
			return zero, err
		}
		opts.Logger.Printf("rate limited, waiting %s", opts.RetryDelay)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(opts.RetryDelay):
		}
	}
	return zero, lastErr
}

// PositioningDB converts a dataset into local AP positions and fingerprints.
func (d *Dataset) PositioningDB() *positioning.DB {
	db := positioning.NewDB()
	networks := make([]positioning.NetworkRecord, 0, len(d.Networks))
	for _, network := range d.Networks {
		networks = append(networks, positioning.NetworkRecord{
			BSSID:      network.NetID,
			SSID:       network.SSID,
			Lat:        network.Trilat,
			Lon:        network.Trilong,
			QoS:        network.QoS,
			Channel:    network.Channel,
			LastSeen:   network.LastTime,
			LastUpdate: network.LastUpdate,
			Source:     "wigle",
		})
	}
	db.AddNetworks(networks)
	var observations []positioning.ObservationRecord
	for _, detail := range d.Details {
		for _, location := range detail.Locations {
			if location.Signal == 0 || (location.Latitude == 0 && location.Longitude == 0) {
				continue
			}
			observations = append(observations, positioning.ObservationRecord{
				BSSID:      detail.Network.NetID,
				SSID:       detail.Network.SSID,
				Lat:        location.Latitude,
				Lon:        location.Longitude,
				AccuracyM:  location.Accuracy,
				SignalDBM:  location.Signal,
				Time:       location.Time,
				LastUpdate: location.LastUpdt,
				Channel:    location.Channel,
				Frequency:  location.Frequency,
				Source:     "wigle",
			})
		}
	}
	db.AddObservationRecords(observations)
	return db
}

// Save writes the raw dataset with restrictive permissions.
func (d *Dataset) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(d, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads a raw dataset.
func Load(path string) (*Dataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var dataset Dataset
	if err := json.Unmarshal(data, &dataset); err != nil {
		return nil, err
	}
	return &dataset, nil
}

// SanitizedNetwork is the fixture record for a WiGLE network.
type SanitizedNetwork struct {
	BSSID      string  `json:"bssid"`
	SSID       string  `json:"ssid"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	QoS        int     `json:"qos,omitempty"`
	Channel    int     `json:"channel,omitempty"`
	Frequency  int     `json:"frequency,omitempty"`
	FirstSeen  string  `json:"first_seen,omitempty"`
	LastSeen   string  `json:"last_seen,omitempty"`
	LastUpdate string  `json:"last_update,omitempty"`
	Encryption string  `json:"encryption,omitempty"`
	Type       string  `json:"type,omitempty"`
	Source     string  `json:"source"`
}

// SanitizedObservation is one pseudonymised WiGLE observation.
type SanitizedObservation struct {
	BSSID      string  `json:"bssid"`
	SSID       string  `json:"ssid"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	AccuracyM  float64 `json:"accuracy_m,omitempty"`
	SignalDBM  float64 `json:"signal_dbm,omitempty"`
	NoiseDBM   float64 `json:"noise_dbm,omitempty"`
	SNRDB      float64 `json:"snr_db,omitempty"`
	Time       string  `json:"time,omitempty"`
	LastUpdate string  `json:"last_update,omitempty"`
	Channel    int     `json:"channel,omitempty"`
	Frequency  int     `json:"frequency,omitempty"`
	Source     string  `json:"source"`
}

// SanitizeStats describes a sanitized fixture.
type SanitizeStats struct {
	Networks     int    `json:"networks"`
	Observations int    `json:"observations"`
	NetworksPath string `json:"networks_path"`
	ObsPath      string `json:"observations_path"`
}

// Sanitize writes deterministic pseudonymised JSONL fixtures.
func (d *Dataset) Sanitize(dir string) (*SanitizeStats, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	networksPath := filepath.Join(dir, "networks.jsonl")
	obsPath := filepath.Join(dir, "observations.jsonl")

	netFile, err := os.Create(networksPath)
	if err != nil {
		return nil, err
	}
	defer netFile.Close()
	obsFile, err := os.Create(obsPath)
	if err != nil {
		return nil, err
	}
	defer obsFile.Close()
	netWriter := bufio.NewWriter(netFile)
	obsWriter := bufio.NewWriter(obsFile)
	defer netWriter.Flush()
	defer obsWriter.Flush()

	stats := &SanitizeStats{NetworksPath: networksPath, ObsPath: obsPath}
	for _, network := range d.Networks {
		if network.NetID == "" {
			continue
		}
		bssid := fixture.BSSID(network.NetID)
		ssid := fixture.SSID(network.SSID)
		record := SanitizedNetwork{
			BSSID:      bssid,
			SSID:       ssid,
			Lat:        round(network.Trilat, 6),
			Lon:        round(network.Trilong, 6),
			QoS:        network.QoS,
			Channel:    network.Channel,
			Frequency:  network.Frequency,
			FirstSeen:  network.FirstTime,
			LastSeen:   network.LastTime,
			LastUpdate: network.LastUpdate,
			Encryption: network.Encryption,
			Type:       network.Type,
			Source:     "wigle",
		}
		if err := writeJSONLine(netWriter, record); err != nil {
			return nil, err
		}
		stats.Networks++
	}

	for _, detail := range d.Details {
		bssid := fixture.BSSID(detail.Network.NetID)
		ssid := fixture.SSID(detail.Network.SSID)
		for _, location := range detail.Locations {
			if location.Latitude == 0 && location.Longitude == 0 {
				continue
			}
			record := SanitizedObservation{
				BSSID:      bssid,
				SSID:       ssid,
				Lat:        round(location.Latitude, 6),
				Lon:        round(location.Longitude, 6),
				AccuracyM:  location.Accuracy,
				SignalDBM:  location.Signal,
				NoiseDBM:   location.Noise,
				SNRDB:      location.SNR,
				Time:       location.Time,
				LastUpdate: location.LastUpdt,
				Channel:    location.Channel,
				Frequency:  location.Frequency,
				Source:     "wigle",
			}
			if err := writeJSONLine(obsWriter, record); err != nil {
				return nil, err
			}
			stats.Observations++
		}
	}

	meta := map[string]any{
		"version":      1,
		"source":       "WiGLE API",
		"fetched_at":   d.FetchedAt,
		"bbox":         d.BBox,
		"only_mine":    d.OnlyMine,
		"networks":     stats.Networks,
		"observations": stats.Observations,
		"sanitized":    true,
		"note":         "BSSIDs and SSIDs are deterministic pseudonyms. Address and account data have been removed.",
	}
	metaData, _ := json.MarshalIndent(meta, "", "\t")
	metaData = append(metaData, '\n')
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), metaData, 0o644); err != nil {
		return nil, err
	}
	return stats, nil
}

func writeJSONLine(writer *bufio.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := writer.Write(data); err != nil {
		return err
	}
	return writer.WriteByte('\n')
}

func round(value float64, digits int) float64 {
	power := math.Pow10(digits)
	return math.Round(value*power) / power
}
