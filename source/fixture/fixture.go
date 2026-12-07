// Package fixture creates deterministic pseudonyms for committed WiGLE test
// data. The same namespace is used for every import format so a BSSID gets the
// same pseudonym regardless of whether it came from CSV, KML, or the API.
package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// BSSID returns a deterministic, locally administered MAC address.
func BSSID(value string) string {
	sum := sha256.Sum256([]byte("wifimap-fixture-v1|" + strings.ToLower(strings.TrimSpace(value))))
	bytes := sum[:6]
	bytes[0] = (bytes[0] &^ 0x01) | 0x02
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", bytes[0], bytes[1], bytes[2], bytes[3], bytes[4], bytes[5])
}

// SSID returns a deterministic pseudonym for a network name.
func SSID(value string) string {
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("wifimap-fixture-v1|ssid|" + value))
	return "ssid-" + hex.EncodeToString(sum[:6])
}
