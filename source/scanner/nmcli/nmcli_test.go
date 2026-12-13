package nmcli

import "testing"

func TestParseTerse(t *testing.T) {
	input := `02\:00\:00\:00\:00\:01:Test\:Network:72:2412 MHz:1:WPA2
02\:00\:00\:00\:00\:02:Open:41:5180 MHz:36:--
`
	got := Parse(input)
	if len(got) != 2 {
		t.Fatalf("got %d observations, want 2", len(got))
	}
	if got[0].BSSID != "02:00:00:00:00:01" {
		t.Fatalf("unexpected BSSID: %q", got[0].BSSID)
	}
	if got[0].SSID != "Test:Network" {
		t.Fatalf("unexpected SSID: %q", got[0].SSID)
	}
	if got[0].SignalPercent == nil || *got[0].SignalPercent != 72 {
		t.Fatalf("unexpected signal: %+v", got[0].SignalPercent)
	}
	if got[0].FrequencyMHz != 2412 || got[0].Channel != 1 {
		t.Fatalf("unexpected channel: %+v", got[0])
	}
	if got[1].Security != "OPEN" {
		t.Fatalf("unexpected open security: %q", got[1].Security)
	}
}

func TestSplitTerse(t *testing.T) {
	fields := splitTerse(`aa\:bb\:cc\:dd\:ee\:ff:ssid\:with\:colons:50:2412 MHz:1:OPEN`)
	if len(fields) != 6 {
		t.Fatalf("got %d fields: %#v", len(fields), fields)
	}
	if fields[0] != "aa:bb:cc:dd:ee:ff" || fields[1] != "ssid:with:colons" {
		t.Fatalf("unexpected fields: %#v", fields)
	}
}
