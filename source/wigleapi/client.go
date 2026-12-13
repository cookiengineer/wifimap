// Package wigleapi is a small client for the WiGLE v2/v3 JSON API.
package wigleapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wifimap/geo"
)

// Error is a WiGLE API error.
type Error struct {
	StatusCode int
	Message    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("WiGLE API %d: %s", e.StatusCode, e.Message)
}

// RateLimitError indicates the daily/query quota was exceeded.
type RateLimitError struct{ Message string }

func (e *RateLimitError) Error() string { return "WiGLE rate limit: " + e.Message }

// Client calls the WiGLE API with Basic authentication.
type Client struct {
	BaseURL   string
	APIName   string
	APIToken  string
	UserAgent string
	HTTP      *http.Client
}

// New returns a WiGLE client.
func New(apiName, apiToken string) *Client {
	return &Client{
		BaseURL:   "https://api.wigle.net",
		APIName:   apiName,
		APIToken:  apiToken,
		UserAgent: "wifimap/0.1 (offline Wi-Fi mapping)",
		HTTP:      &http.Client{Timeout: 30 * time.Second},
	}
}

// Profile is the user profile subset we need.
type Profile struct {
	UserID    any    `json:"userid"`
	JoinDate  string `json:"joindate"`
	LastLogin string `json:"lastlogin"`
}

// Transaction describes one uploaded file.
type Transaction struct {
	TransID     string `json:"transid"`
	FileName    string `json:"fileName"`
	Status      string `json:"status"`
	FirstTime   string `json:"firstTime"`
	LastUpdate  string `json:"lastupdt"`
	FileLines   int64  `json:"fileLines"`
	Total       int64  `json:"total"`
	TotalGPS    int64  `json:"totalGps"`
	TotalLocs   int64  `json:"totalLocations"`
	Discovered  int64  `json:"discovered"`
	PercentDone int    `json:"percentDone"`
}

// Network is a WiGLE Wi-Fi network record.
type Network struct {
	NetID      string  `json:"netid"`
	SSID       string  `json:"ssid"`
	Name       string  `json:"name"`
	Trilat     float64 `json:"trilat"`
	Trilong    float64 `json:"trilong"`
	QoS        int     `json:"qos"`
	Channel    int     `json:"channel"`
	Frequency  int     `json:"frequency"`
	FirstTime  string  `json:"firsttime"`
	LastTime   string  `json:"lasttime"`
	LastUpdate string  `json:"lastupdt"`
	Encryption string  `json:"encryption"`
	Type       string  `json:"type"`
}

// Location is one observation record from /network/detail.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Accuracy  float64 `json:"accuracy"`
	Signal    float64 `json:"signal"`
	Noise     float64 `json:"noise"`
	SNR       float64 `json:"snr"`
	Time      string  `json:"time"`
	LastUpdt  string  `json:"lastupdt"`
	Channel   int     `json:"channel"`
	Frequency int     `json:"frequency"`
	SSID      string  `json:"ssid"`
	NetID     string  `json:"netId"`
}

// Detail is one network plus its observation records.
type Detail struct {
	Network   Network    `json:"network"`
	Locations []Location `json:"locations"`
}

// SearchParams selects WiGLE network records.
type SearchParams struct {
	OnlyMine       bool
	BBox           *geo.Bounds
	ResultsPerPage int
	SearchAfter    string
	LastUpdate     string
	FirstTime      string
	LastTime       string
	NetID          string
}

// SearchResult is one page of network records.
type SearchResult struct {
	Networks     []Network
	SearchAfter  string
	TotalResults int64
	ResultCount  int64
}

// Profile fetches the authenticated profile.
func (c *Client) Profile(ctx context.Context) (*Profile, error) {
	var profile Profile
	if err := c.get(ctx, "/api/v2/profile/user", nil, &profile); err != nil {
		return nil, err
	}
	return &profile, nil
}

// Transactions lists uploaded files.
func (c *Client) Transactions(ctx context.Context) ([]Transaction, error) {
	var response struct {
		Results []Transaction `json:"results"`
	}
	if err := c.get(ctx, "/api/v2/file/transactions", nil, &response); err != nil {
		return nil, err
	}
	return response.Results, nil
}

// Search fetches one page of networks.
func (c *Client) Search(ctx context.Context, params SearchParams) (*SearchResult, error) {
	query := url.Values{}
	if params.OnlyMine {
		query.Set("onlymine", "1")
	}
	if params.BBox != nil {
		query.Set("latrange1", strconv.FormatFloat(params.BBox.Min.Lat, 'f', -1, 64))
		query.Set("latrange2", strconv.FormatFloat(params.BBox.Max.Lat, 'f', -1, 64))
		query.Set("longrange1", strconv.FormatFloat(params.BBox.Min.Lon, 'f', -1, 64))
		query.Set("longrange2", strconv.FormatFloat(params.BBox.Max.Lon, 'f', -1, 64))
	}
	if params.ResultsPerPage <= 0 || params.ResultsPerPage > 100 {
		params.ResultsPerPage = 100
	}
	query.Set("resultsPerPage", strconv.Itoa(params.ResultsPerPage))
	if params.SearchAfter != "" {
		query.Set("searchAfter", params.SearchAfter)
	}
	if params.LastUpdate != "" {
		query.Set("lastupdt", params.LastUpdate)
	}
	if params.FirstTime != "" {
		query.Set("firsttime", params.FirstTime)
	}
	if params.LastTime != "" {
		query.Set("lasttime", params.LastTime)
	}
	if params.NetID != "" {
		query.Set("netid", params.NetID)
	}
	var response struct {
		Results      []Network `json:"results"`
		SearchAfter  string    `json:"searchAfter"`
		TotalResults int64     `json:"totalResults"`
		ResultCount  int64     `json:"resultCount"`
	}
	if err := c.get(ctx, "/api/v2/network/search", query, &response); err != nil {
		return nil, err
	}
	return &SearchResult{
		Networks:     response.Results,
		SearchAfter:  response.SearchAfter,
		TotalResults: response.TotalResults,
		ResultCount:  response.ResultCount,
	}, nil
}

// Detail fetches location observations for one BSSID.
func (c *Client) Detail(ctx context.Context, netid string) (*Detail, error) {
	query := url.Values{}
	query.Set("netid", netid)
	var response struct {
		Results []struct {
			Network
			LocationData []Location `json:"locationData"`
		} `json:"results"`
	}
	if err := c.get(ctx, "/api/v2/network/detail", query, &response); err != nil {
		return nil, err
	}
	if len(response.Results) == 0 {
		return nil, nil
	}
	item := response.Results[0]
	return &Detail{Network: item.Network, Locations: item.LocationData}, nil
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	endpoint := strings.TrimRight(c.BaseURL, "/") + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.SetBasicAuth(c.APIName, c.APIToken)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.UserAgent)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 64*1024*1024))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		message := strings.TrimSpace(string(data))
		if len(message) > 300 {
			message = message[:300]
		}
		if response.StatusCode == http.StatusTooManyRequests {
			return &RateLimitError{Message: message}
		}
		return &Error{StatusCode: response.StatusCode, Message: message}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("WiGLE JSON: %w", err)
	}
	return nil
}
