package harness

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Environment describes the machine state relevant to the e2e tests.
type Environment struct {
	Root         bool              `json:"root"`
	UID          int               `json:"uid"`
	WifiIface    string            `json:"wifi_interface"`
	LANIface     string            `json:"lan_interface"`
	Commands     map[string]string `json:"commands"`
	AdapterModes []string          `json:"adapter_modes,omitempty"`
	Driver       string            `json:"driver,omitempty"`
	NMProfiles   string            `json:"nm_profiles,omitempty"`
	NMStatus     string            `json:"nm_status,omitempty"`
	Routes       string            `json:"routes,omitempty"`
}

// DetectEnvironment inspects the host. It never changes state.
func DetectEnvironment(ctx context.Context, art *Artifacts) (*Environment, error) {
	env := &Environment{
		Root:     os.Geteuid() == 0,
		UID:      os.Geteuid(),
		Commands: map[string]string{},
	}
	for _, name := range []string{"iw", "nmcli", "rfkill", "ip", "gpsd", "gpsfake", "kismet", "ethtool"} {
		if path, err := exec.LookPath(name); err == nil {
			env.Commands[name] = path
		}
	}

	iface := os.Getenv("WIFIMAP_E2E_WIFI_IFACE")
	if iface == "" {
		ifaces, _ := DetectWifiInterfaces(ctx, art)
		if len(ifaces) > 0 {
			iface = ifaces[0]
		}
	}
	env.WifiIface = iface

	if env.WifiIface != "" {
		env.AdapterModes = AdapterModes(ctx, art, env.WifiIface)
		env.Driver = DriverName(env.WifiIface)
	}

	lan := os.Getenv("WIFIMAP_E2E_LAN_IFACE")
	if lan == "" {
		lan = DefaultRouteInterface(ctx, art)
	}
	env.LANIface = lan

	env.NMProfiles = CommandText(ctx, art, "nmcli", "-t", "-f", "NAME,UUID,TYPE", "connection", "show")
	env.NMStatus = CommandText(ctx, art, "nmcli", "-t", "-f", "DEVICE,TYPE,STATE,CONNECTION", "device", "status")
	env.Routes = CommandText(ctx, art, "ip", "route")

	if env.Root && env.WifiIface == "" {
		return env, fmt.Errorf("no wireless interface detected")
	}
	if env.LANIface == "" {
		return env, fmt.Errorf("no default-route interface detected")
	}
	return env, nil
}

// DetectWifiInterfaces returns wireless interfaces from sysfs, falling back to
// parsing `iw dev`.
func DetectWifiInterfaces(ctx context.Context, art *Artifacts) ([]string, error) {
	var result []string
	entries, err := os.ReadDir("/sys/class/net")
	if err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, "p2p-") {
				continue
			}
			if _, err := os.Stat(filepath.Join("/sys/class/net", name, "wireless")); err == nil {
				result = append(result, name)
			}
		}
	}
	if len(result) == 0 {
		out := CommandText(ctx, art, "iw", "dev")
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Interface ") {
				name := strings.TrimSpace(strings.TrimPrefix(line, "Interface "))
				if name != "" && !strings.HasPrefix(name, "p2p-") {
					result = append(result, name)
				}
			}
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("no wireless interface found")
	}
	return result, nil
}

// DefaultRouteInterface parses `ip route` for the default-route device.
func DefaultRouteInterface(ctx context.Context, art *Artifacts) string {
	out := CommandText(ctx, art, "ip", "route")
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "default" {
			continue
		}
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "dev" {
				return fields[i+1]
			}
		}
	}
	return ""
}

// AdapterModes returns the supported interface modes reported by `iw list`.
func AdapterModes(ctx context.Context, art *Artifacts, iface string) []string {
	out := CommandText(ctx, art, "iw", "list")
	var modes []string
	inModes := false
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "Supported interface modes:") {
			inModes = true
			continue
		}
		if inModes {
			if strings.HasPrefix(trimmed, "Band ") || strings.HasPrefix(trimmed, "Software interface modes") {
				break
			}
			if strings.HasPrefix(trimmed, "*") {
				mode := strings.TrimSpace(strings.TrimPrefix(trimmed, "*"))
				if mode != "" {
					modes = append(modes, mode)
				}
			}
		}
	}
	return modes
}

// DriverName returns the kernel driver for an interface.
func DriverName(iface string) string {
	if target, err := filepath.EvalSymlinks(filepath.Join("/sys/class/net", iface, "device", "driver")); err == nil {
		return filepath.Base(target)
	}
	return ""
}

// IsLinkUp reports whether the interface is administratively up. An
// unassociated Wi-Fi interface commonly has operstate "down" even after
// `ip link set up`, so checking operstate alone is wrong here.
func IsLinkUp(iface string) bool {
	value, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	return value.Flags&net.FlagUp != 0
}

// HasDefaultRoute reports whether a default route exists.
func HasDefaultRoute(ctx context.Context, art *Artifacts) bool {
	return DefaultRouteInterface(ctx, art) != ""
}

// LANConnected reports whether the configured LAN interface is connected.
func LANConnected(ctx context.Context, art *Artifacts, lan string) bool {
	if lan == "" {
		return false
	}
	out := CommandText(ctx, art, "nmcli", "-t", "-f", "DEVICE,STATE", "device", "status")
	for _, line := range strings.Split(out, "\n") {
		fields := strings.SplitN(line, ":", 2)
		if len(fields) == 2 && fields[0] == lan && strings.HasPrefix(strings.TrimSpace(fields[1]), "connected") {
			return true
		}
	}
	return false
}

// CommandText runs a command and returns combined output.
func CommandText(ctx context.Context, art *Artifacts, name string, args ...string) string {
	result := art.Run(ctx, "", name, args...)
	return strings.TrimSpace(result.Stdout + result.Stderr)
}
