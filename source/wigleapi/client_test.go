package wigleapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"wifimap/geo"
)

func TestClientSearchDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := "Basic " + base64.StdEncoding.EncodeToString([]byte("name:token"))
		if r.Header.Get("Authorization") != expected {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v2/network/search":
			if r.URL.Query().Get("onlymine") != "1" {
				t.Errorf("missing onlymine")
			}
			if r.URL.Query().Get("latrange1") != "49.4" {
				t.Errorf("missing bbox")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"totalResults":1,"results":[{"netid":"AA:BB:CC:DD:EE:01","ssid":"Test","trilat":49.43,"trilong":11.04,"qos":7,"channel":6}],"searchAfter":"next"}`))
		case "/api/v2/network/detail":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"results":[{"netid":"AA:BB:CC:DD:EE:01","ssid":"Test","locationData":[{"latitude":49.43,"longitude":11.04,"signal":-55,"accuracy":10,"time":"2020-01-01T00:00:00Z"}]}]}`))
		case "/api/v2/file/transactions":
			_, _ = w.Write([]byte(`{"success":true,"results":[{"transid":"1","fileName":"test.csv","status":"done"}]}`))
		case "/api/v2/profile/user":
			// WiGLE currently returns success as a string for some accounts.
			_, _ = w.Write([]byte(`{"success":"true","userid":"user-1","joindate":"2020-01-01"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := New("name", "token")
	client.BaseURL = server.URL
	profile, err := client.Profile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if profile.UserID != "user-1" {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	bounds := geo.Bounds{Min: geo.Point{Lat: 49.4, Lon: 11.0}, Max: geo.Point{Lat: 49.5, Lon: 11.1}}
	result, err := client.Search(context.Background(), SearchParams{OnlyMine: true, BBox: &bounds, ResultsPerPage: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Networks) != 1 || result.SearchAfter != "next" {
		t.Fatalf("unexpected search: %+v", result)
	}
	detail, err := client.Detail(context.Background(), "AA:BB:CC:DD:EE:01")
	if err != nil {
		t.Fatal(err)
	}
	if detail == nil || len(detail.Locations) != 1 || detail.Locations[0].Signal != -55 {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	transactions, err := client.Transactions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(transactions) != 1 || transactions[0].FileName != "test.csv" {
		t.Fatalf("unexpected transactions: %+v", transactions)
	}
}

func TestRateLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "too many queries", http.StatusTooManyRequests)
	}))
	defer server.Close()
	client := New("name", "token")
	client.BaseURL = server.URL
	_, err := client.Profile(context.Background())
	var rate *RateLimitError
	if !errors.As(err, &rate) {
		t.Fatalf("expected rate limit error, got %v", err)
	}
}

func TestSanitize(t *testing.T) {
	dataset := &Dataset{
		Version:   1,
		FetchedAt: "2020-01-01T00:00:00Z",
		BBox:      geo.Bounds{Min: geo.Point{Lat: 49.4, Lon: 11.0}, Max: geo.Point{Lat: 49.5, Lon: 11.1}},
		Networks: []Network{
			{NetID: "AA:BB:CC:DD:EE:01", SSID: "Private Network", Trilat: 49.43, Trilong: 11.04, QoS: 7, Channel: 6},
		},
		Details: []Detail{
			{
				Network: Network{NetID: "AA:BB:CC:DD:EE:01", SSID: "Private Network"},
				Locations: []Location{
					{Latitude: 49.43, Longitude: 11.04, Signal: -55, Accuracy: 10, Time: "2020-01-01T00:00:00Z"},
				},
			},
		},
	}
	dir := t.TempDir()
	stats, err := dataset.Sanitize(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Networks != 1 || stats.Observations != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	networkData, err := os.ReadFile(stats.NetworksPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(networkData), "AA:BB:CC:DD:EE:01") || strings.Contains(string(networkData), "Private Network") {
		t.Fatalf("sanitized output leaked identifiers: %s", networkData)
	}
}
