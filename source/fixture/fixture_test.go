package fixture

import (
	"strconv"
	"strings"
	"testing"
)

func TestBSSID(t *testing.T) {
	first := BSSID("AA:BB:CC:DD:EE:01")
	second := BSSID("aa:bb:cc:dd:ee:01")
	if first != second {
		t.Fatalf("pseudonym is case-sensitive: %q != %q", first, second)
	}
	if first == "aa:bb:cc:dd:ee:01" {
		t.Fatal("BSSID was not pseudonymised")
	}
	parts := strings.Split(first, ":")
	if len(parts) != 6 {
		t.Fatalf("not a MAC address: %q", first)
	}
	octet, err := strconv.ParseUint(parts[0], 16, 8)
	if err != nil {
		t.Fatal(err)
	}
	if octet&0x02 == 0 {
		t.Fatalf("BSSID is not locally administered: %q", first)
	}
	if octet&0x01 != 0 {
		t.Fatalf("BSSID is multicast: %q", first)
	}
}

func TestSSID(t *testing.T) {
	if got := SSID(""); got != "" {
		t.Fatalf("empty SSID should stay empty, got %q", got)
	}
	first := SSID("My Network")
	if first == "" || first == "My Network" {
		t.Fatalf("SSID was not pseudonymised: %q", first)
	}
	if first != SSID("My Network") {
		t.Fatal("SSID pseudonym is not deterministic")
	}
}
