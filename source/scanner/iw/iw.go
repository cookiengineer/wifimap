// Package iw implements a Wi-Fi scan backend using the iw CLI.
package iw

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wifimap/model"
)

var (
	bssLine    = regexp.MustCompile(`^BSS\s+([0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5})`)
	freqLine   = regexp.MustCompile(`^\s*freq:\s*([0-9]+)`)
	signalLine = regexp.MustCompile(`^\s*signal:\s*(-?[0-9]+(?:\.[0-9]+)?)\s*dBm`)
	ssidLine   = regexp.MustCompile(`^\s*SSID:\s*(.*)$`)
	dsLine     = regexp.MustCompile(`^\s*DS Parameter set:\s*channel\s+([0-9]+)`)
)

// Backend scans with `iw dev <iface> scan`.
type Backend struct {
	iface   string
	timeout time.Duration
}

// New returns an iw backend.
func New(iface string, timeout time.Duration) *Backend {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &Backend{iface: iface, timeout: timeout}
}

func (b *Backend) Name() string { return model.OriginIW }

func (b *Backend) Close() error { return nil }

func (b *Backend) Scan(ctx context.Context) ([]model.Observation, error) {
	if b.iface == "" {
		return nil, fmt.Errorf("iw: no interface specified")
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(750 * time.Millisecond):
			}
		}
		observations, err := b.scanOnce(ctx)
		if err == nil {
			return observations, nil
		}
		lastErr = err
		if !strings.Contains(strings.ToLower(err.Error()), "busy") {
			break
		}
	}
	return nil, lastErr
}

func (b *Backend) scanOnce(ctx context.Context) ([]model.Observation, error) {
	scanCtx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()

	cmd := exec.CommandContext(scanCtx, "iw", "dev", b.iface, "scan")
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		if scanCtx.Err() != nil {
			return nil, fmt.Errorf("iw scan timed out: %w", scanCtx.Err())
		}
		return nil, fmt.Errorf("iw scan failed: %w: %s", err, strings.TrimSpace(text))
	}
	return Parse(text), nil
}

// Parse converts `iw dev <iface> scan` output into observations.
func Parse(text string) []model.Observation {
	var result []model.Observation
	var current *model.Observation
	flush := func() {
		if current == nil {
			return
		}
		if current.Channel == 0 {
			current.Channel = ChannelFromFrequency(current.FrequencyMHz)
		}
		result = append(result, *current)
		current = nil
	}

	for _, line := range strings.Split(text, "\n") {
		if match := bssLine.FindStringSubmatch(line); match != nil {
			flush()
			current = &model.Observation{
				BSSID: strings.ToLower(match[1]),
				Type:  "WIFI",
			}
			continue
		}
		if current == nil {
			continue
		}
		if match := freqLine.FindStringSubmatch(line); match != nil {
			value, _ := strconv.Atoi(match[1])
			current.FrequencyMHz = value
			continue
		}
		if match := signalLine.FindStringSubmatch(line); match != nil {
			value, _ := strconv.ParseFloat(match[1], 64)
			rssi := int(value)
			current.RSSIDBM = &rssi
			continue
		}
		if match := ssidLine.FindStringSubmatch(line); match != nil {
			current.SSID = unescape(match[1])
			continue
		}
		if match := dsLine.FindStringSubmatch(line); match != nil {
			value, _ := strconv.Atoi(match[1])
			current.Channel = value
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "RSN:") {
			current.Security = "WPA2"
			continue
		}
		if strings.HasPrefix(trimmed, "WPA:") {
			if current.Security == "" {
				current.Security = "WPA"
			}
			continue
		}
		if strings.HasPrefix(trimmed, "WEP:") {
			current.Security = "WEP"
		}
	}
	flush()
	return result
}

func unescape(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' || i+1 >= len(value) {
			b.WriteByte(value[i])
			continue
		}
		i++
		if value[i] == 'x' && i+2 < len(value) {
			if v, err := strconv.ParseUint(value[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		switch value[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte(value[i])
		}
	}
	return b.String()
}

// ChannelFromFrequency derives a Wi-Fi channel from a centre frequency.
func ChannelFromFrequency(freq int) int {
	switch {
	case freq == 2484:
		return 14
	case freq >= 2412 && freq <= 2472:
		return (freq - 2407) / 5
	case freq >= 5000 && freq < 5925:
		return (freq - 5000) / 5
	case freq >= 5955 && freq <= 7115:
		return (freq - 5950) / 5
	default:
		return 0
	}
}

// FrequencyFromChannel derives a centre frequency from a Wi-Fi channel.
// Channels 1-14 are treated as 2.4 GHz and 32-177 as 5 GHz. 6 GHz channels
// overlap numerically with 2.4 GHz, so callers should prefer the frequency
// reported by the scan whenever it is available.
func FrequencyFromChannel(channel int) int {
	switch {
	case channel == 14:
		return 2484
	case channel >= 1 && channel <= 13:
		return 2407 + 5*channel
	case channel >= 32 && channel <= 177:
		return 5000 + 5*channel
	default:
		return 0
	}
}
