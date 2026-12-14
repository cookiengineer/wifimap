package kismet

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestScanAndDedupe(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("KISMET"); got != "secret" {
			http.Error(w, "missing api key", http.StatusUnauthorized)
			return
		}
		call := calls.Add(1)
		lastTime := 100
		if call >= 2 {
			lastTime = 101
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `[
			{
				"kismet.device.base.key": "key-1",
				"kismet.device.base.macaddr": "AA:BB:CC:DD:EE:01",
				"kismet.device.base.name": "Test AP",
				"kismet.device.base.type": "Wi-Fi AP",
				"kismet.device.base.phyname": "IEEE802.11",
				"kismet.device.base.channel": "6",
				"kismet.device.base.frequency": 2437,
				"kismet.device.base.last_time": %d,
				"kismet.device.base.crypt": "WPA2-PSK",
				"kismet.device.base.signal": {"kismet.common.signal.last_signal": -55}
			},
			{
				"kismet.device.base.key": "key-2",
				"kismet.device.base.macaddr": "AA:BB:CC:DD:EE:02",
				"kismet.device.base.name": "Client",
				"kismet.device.base.type": "Wi-Fi Client",
				"kismet.device.base.phyname": "IEEE802.11",
				"kismet.device.base.last_time": %d
			},
			{
				"kismet.device.base.key": "key-3",
				"kismet.device.base.macaddr": "AA:BB:CC:DD:EE:03",
				"kismet.device.base.name": "Bluetooth",
				"kismet.device.base.type": "Bluetooth Device",
				"kismet.device.base.phyname": "Bluetooth",
				"kismet.device.base.last_time": %d
			}
		]`, lastTime, lastTime, lastTime)
	}))
	defer server.Close()

	backend := New(Options{Address: server.URL, APIKey: "secret", Timeout: 0})
	first, err := backend.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("got %d observations, want 1: %+v", len(first), first)
	}
	obs := first[0]
	if obs.BSSID != "aa:bb:cc:dd:ee:01" || obs.SSID != "Test AP" {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	if obs.Channel != 6 || obs.FrequencyMHz != 2437 {
		t.Fatalf("unexpected channel: %+v", obs)
	}
	if obs.RSSIDBM == nil || *obs.RSSIDBM != -55 {
		t.Fatalf("unexpected RSSI: %+v", obs.RSSIDBM)
	}
	if obs.Security != "WPA2" {
		t.Fatalf("unexpected security: %q", obs.Security)
	}
	if obs.ImportMeta["kismet_key"] != "key-1" {
		t.Fatalf("missing metadata: %+v", obs.ImportMeta)
	}

	second, err := backend.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 {
		t.Fatalf("got %d observations after update, want 1", len(second))
	}

	third, err := backend.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(third) != 0 {
		t.Fatalf("expected no new observations, got %+v", third)
	}
}

func TestClientParsingFixture(t *testing.T) {
	fixture := filepath.Join("testdata", "clients.json")
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))
	defer server.Close()

	backend := New(Options{Address: server.URL, Timeout: 0})
	result, err := backend.ScanAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.APs) != 1 {
		t.Fatalf("got %d APs, want 1: %+v", len(result.APs), result.APs)
	}
	if len(result.Clients) != 2 {
		t.Fatalf("got %d clients, want 2: %+v", len(result.Clients), result.Clients)
	}

	client := result.Clients[0]
	if client.MAC != "02:11:22:33:44:55" {
		t.Fatalf("clients are not sorted by MAC: %+v", result.Clients)
	}
	if !client.Randomized {
		t.Fatalf("randomized client not flagged: %+v", client)
	}
	if client.SSID != "Phone" {
		t.Fatalf("client name fallback = %q, want Phone", client.SSID)
	}

	client = result.Clients[1]
	if client.MAC != "a4:bb:cc:dd:ee:10" {
		t.Fatalf("unexpected client MAC: %+v", client)
	}
	if client.BSSID != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("unexpected client BSSID: %+v", client)
	}
	if client.RSSIDBM == nil || *client.RSSIDBM != -61 {
		t.Fatalf("unexpected client RSSI: %+v", client.RSSIDBM)
	}
	if client.Channel != 6 || client.FrequencyMHz != 2437 {
		t.Fatalf("unexpected client channel: %+v", client)
	}
	if client.Randomized {
		t.Fatalf("globally administered client flagged as randomized: %+v", client)
	}
	if len(client.ProbedSSIDs) != 2 ||
		client.ProbedSSIDs[0] != "CafeNet" ||
		client.ProbedSSIDs[1] != "HomeNet" {
		t.Fatalf("unexpected probed SSIDs: %+v", client.ProbedSSIDs)
	}
	if client.SSID != "CafeNet" {
		t.Fatalf("client SSID = %q, want CafeNet", client.SSID)
	}

	second, err := backend.ScanAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Clients) != 0 || len(second.APs) != 0 {
		t.Fatalf("expected deduplicated second poll, got %+v", second)
	}
}

func TestFlattenNested(t *testing.T) {
	flat := map[string]any{}
	flatten("", map[string]any{
		"kismet": map[string]any{
			"device": map[string]any{
				"base": map[string]any{
					"macaddr": "AA:BB:CC:DD:EE:FF",
				},
			},
		},
	}, flat)
	if got := getString(flat, "kismet.device.base.macaddr"); got != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("got %q", got)
	}
}
