// Package scanner provides Wi-Fi scan backends.
package scanner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"wifimap/model"
	"wifimap/scanner/iw"
	"wifimap/scanner/kismet"
	"wifimap/scanner/mock"
	"wifimap/scanner/nmcli"
)

// Backend performs one complete scan and returns the observed access points.
type Backend interface {
	Name() string
	Scan(ctx context.Context) ([]model.Observation, error)
	Close() error
}

// FullBackend is implemented by backends that can return Wi-Fi and cellular
// observations from the same scan cycle.
type FullBackend interface {
	ScanAll(ctx context.Context) (model.ScanResult, error)
}

// Options configures a backend.
type Options struct {
	Interface string
	Timeout   time.Duration
	Kismet    kismet.Options
}

// New constructs a backend by name. Supported names: iw, nmcli, mock, auto.
func New(name string, opts Options) (Backend, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 20 * time.Second
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto":
		if _, err := exec.LookPath("iw"); err == nil && os.Geteuid() == 0 {
			return iw.New(opts.Interface, opts.Timeout), nil
		}
		return nmcli.New(opts.Interface, opts.Timeout), nil
	case "iw":
		return iw.New(opts.Interface, opts.Timeout), nil
	case "nmcli", "networkmanager":
		return nmcli.New(opts.Interface, opts.Timeout), nil
	case "kismet":
		kismetOpts := opts.Kismet
		if kismetOpts.Timeout <= 0 {
			kismetOpts.Timeout = opts.Timeout
		}
		return kismet.New(kismetOpts), nil
	case "mock":
		return mock.New(), nil
	default:
		return nil, fmt.Errorf("unknown scanner backend %q", name)
	}
}

// DetectInterfaces returns wireless interface names. It prefers the kernel
// sysfs view and falls back to parsing `iw dev`.
func DetectInterfaces() ([]string, error) {
	entries, err := os.ReadDir("/sys/class/net")
	if err == nil {
		var result []string
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, "p2p-") {
				continue
			}
			if _, err := os.Stat(filepath.Join("/sys/class/net", name, "wireless")); err == nil {
				result = append(result, name)
			}
		}
		if len(result) > 0 {
			sort.Strings(result)
			return result, nil
		}
	}

	out, err := exec.Command("iw", "dev").Output()
	if err != nil {
		return nil, fmt.Errorf("no wireless interfaces found: %w", err)
	}
	var result []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Interface ") {
			name := strings.TrimSpace(strings.TrimPrefix(line, "Interface "))
			if name != "" && !strings.HasPrefix(name, "p2p-") {
				result = append(result, name)
			}
		}
	}
	sort.Strings(result)
	if len(result) == 0 {
		return nil, fmt.Errorf("no wireless interfaces found")
	}
	return result, nil
}

// FirstInterface returns the first detected wireless interface.
func FirstInterface() (string, error) {
	names, err := DetectInterfaces()
	if err != nil {
		return "", err
	}
	return names[0], nil
}
