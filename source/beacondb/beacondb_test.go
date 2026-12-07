package beacondb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"wifimap/model"
	"wifimap/positioning"
)

func TestLocateScan(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("missing user agent")
		}
		var request request
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if len(request.WiFi) != 3 {
			t.Errorf("got %d APs, want 3", len(request.WiFi))
		}
		_, _ = w.Write([]byte(`{"location":{"lat":52.52,"lng":13.405},"accuracy":35}`))
	}))
	defer server.Close()
	client := New(server.URL)
	rssi1, rssi2, rssi3 := -50, -60, -70
	scan := []model.Observation{
		{BSSID: "aa:00:00:00:00:01", RSSIDBM: &rssi1, Channel: 1},
		{BSSID: "aa:00:00:00:00:02", RSSIDBM: &rssi2, Channel: 6},
		{BSSID: "aa:00:00:00:00:03", RSSIDBM: &rssi3, Channel: 11},
	}
	result, err := client.LocateScan(context.Background(), scan)
	if err != nil {
		t.Fatal(err)
	}
	if result.Method != "beacondb" || result.AccuracyM != 35 || result.Shared != 3 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestTooFewAPs(t *testing.T) {
	client := New("http://127.0.0.1:1")
	rssi := -50
	_, err := client.LocateScan(context.Background(), []model.Observation{{BSSID: "aa:00:00:00:00:01", RSSIDBM: &rssi}})
	if err != positioning.ErrNoMatch {
		t.Fatalf("expected ErrNoMatch, got %v", err)
	}
}
