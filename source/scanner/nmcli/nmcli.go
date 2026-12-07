// Package nmcli implements a Wi-Fi scan backend using NetworkManager's CLI.
package nmcli

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"wifimap/model"
	"wifimap/scanner/iw"
)

// Backend scans with `nmcli device wifi list`.
type Backend struct {
	iface   string
	timeout time.Duration
}

// New returns an nmcli backend.
func New(iface string, timeout time.Duration) *Backend {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Backend{iface: iface, timeout: timeout}
}

func (b *Backend) Name() string { return model.OriginNMCli }

func (b *Backend) Close() error { return nil }

func (b *Backend) Scan(ctx context.Context) ([]model.Observation, error) {
	if b.iface == "" {
		return nil, fmt.Errorf("nmcli: no interface specified")
	}

	scanCtx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()

	// Request a rescan first. NetworkManager rate-limits this, so a rejected
	// request is not fatal; the cached BSS list may still be useful.
	rescanOut, rescanErr := run(scanCtx, "device", "wifi", "rescan", "ifname", b.iface)
	if scanCtx.Err() != nil {
		return nil, fmt.Errorf("nmcli scan: %w", scanCtx.Err())
	}

	wait := 8 * time.Second
	if b.timeout < wait {
		wait = b.timeout
	}
	deadline := time.Now().Add(wait)
	seen := map[string]model.Observation{}
	var firstResultAt time.Time
	var lastErr error

	listArgs := []string{
		"-t", "-f", "BSSID,SSID,SIGNAL,FREQ,CHAN,SECURITY",
		"device", "wifi", "list", "ifname", b.iface,
	}
	for {
		out, err := run(scanCtx, listArgs...)
		if err != nil {
			lastErr = fmt.Errorf("nmcli list failed: %w: %s", err, strings.TrimSpace(string(out)))
		} else {
			lastErr = nil
			for _, obs := range Parse(string(out)) {
				seen[obs.BSSID] = obs
			}
			if len(seen) > 0 {
				if firstResultAt.IsZero() {
					firstResultAt = time.Now()
				}
				// Give NM a moment to finish filling the list.
				if time.Since(firstResultAt) >= 750*time.Millisecond {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-scanCtx.Done():
			if len(seen) > 0 {
				return sorted(seen), nil
			}
			return nil, fmt.Errorf("nmcli scan: %w", scanCtx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}

	if len(seen) == 0 {
		if lastErr != nil {
			return nil, fmt.Errorf("%v (rescan: %s)", lastErr, strings.TrimSpace(string(rescanOut)))
		}
		if rescanErr != nil {
			// The rescan was rejected but nmcli itself works. Return an empty
			// scan so the caller can distinguish "radio quiet" from "backend
			// broken".
			return nil, nil
		}
	}
	return sorted(seen), nil
}

func sorted(input map[string]model.Observation) []model.Observation {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]model.Observation, 0, len(keys))
	for _, key := range keys {
		result = append(result, input[key])
	}
	return result
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "nmcli", args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	return cmd.CombinedOutput()
}

// Parse converts terse nmcli Wi-Fi output into observations.
func Parse(text string) []model.Observation {
	var result []model.Observation
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := splitTerse(line)
		if len(fields) < 6 {
			continue
		}
		bssid := strings.ToLower(strings.TrimSpace(fields[0]))
		if bssid == "" || bssid == "--" || !looksLikeMAC(bssid) {
			continue
		}

		obs := model.Observation{
			BSSID: bssid,
			SSID:  fields[1],
			Type:  "WIFI",
		}
		if signal, err := strconv.Atoi(strings.TrimSpace(fields[2])); err == nil {
			obs.SignalPercent = &signal
		}
		if freq, ok := firstInt(fields[3]); ok {
			obs.FrequencyMHz = freq
		}
		if channel, err := strconv.Atoi(strings.TrimSpace(fields[4])); err == nil {
			obs.Channel = channel
		}
		if obs.Channel == 0 {
			obs.Channel = iw.ChannelFromFrequency(obs.FrequencyMHz)
		}
		security := strings.TrimSpace(fields[5])
		if security == "" || security == "--" {
			security = "OPEN"
		}
		obs.Security = security
		result = append(result, obs)
	}
	return result
}

// splitTerse splits nmcli terse output on unescaped colons. nmcli escapes
// colons in values such as BSSIDs as `\:`.
func splitTerse(line string) []string {
	var fields []string
	var b strings.Builder
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			b.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == ':' {
			fields = append(fields, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	fields = append(fields, b.String())
	return fields
}

func firstInt(value string) (int, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	end := 0
	for end < len(value) && (value[end] == '-' || value[end] == '+' || (value[end] >= '0' && value[end] <= '9')) {
		end++
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(value[:end])
	return n, err == nil
}

func looksLikeMAC(value string) bool {
	if len(value) != 17 {
		return false
	}
	for i, c := range value {
		if i%3 == 2 {
			if c != ':' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
