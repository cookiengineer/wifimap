package iw

import "testing"

func TestParseScan(t *testing.T) {
	input := `BSS 02:00:00:00:00:01 (on wlan0)
	freq: 2412
	signal: -55.00 dBm
	SSID: wifimap-test
	DS Parameter set: channel 1
	RSN:	 * Version: 1
BSS 02:00:00:00:00:02 (on wlan0) -- associated
	freq: 5180
	signal: -71.50 dBm
	SSID: 
	WPA:	 * Version: 1
`
	got := Parse(input)
	if len(got) != 2 {
		t.Fatalf("got %d observations, want 2", len(got))
	}
	if got[0].BSSID != "02:00:00:00:00:01" || got[0].SSID != "wifimap-test" {
		t.Fatalf("unexpected first observation: %+v", got[0])
	}
	if got[0].FrequencyMHz != 2412 || got[0].Channel != 1 {
		t.Fatalf("unexpected first channel: %+v", got[0])
	}
	if got[0].RSSIDBM == nil || *got[0].RSSIDBM != -55 {
		t.Fatalf("unexpected first RSSI: %+v", got[0].RSSIDBM)
	}
	if got[0].Security != "WPA2" {
		t.Fatalf("unexpected first security: %q", got[0].Security)
	}
	if got[1].Channel != 36 || got[1].Security != "WPA" {
		t.Fatalf("unexpected second observation: %+v", got[1])
	}
}

func TestChannelFromFrequency(t *testing.T) {
	cases := map[int]int{2412: 1, 2437: 6, 2484: 14, 5180: 36, 5955: 1}
	for freq, want := range cases {
		if got := ChannelFromFrequency(freq); got != want {
			t.Errorf("ChannelFromFrequency(%d)=%d, want %d", freq, got, want)
		}
	}
}
