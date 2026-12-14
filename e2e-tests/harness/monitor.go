package harness

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"
)

// MonitorInterface describes a monitor-mode virtual interface used for Kismet.
// Created is true only when this test run created it; pre-existing interfaces
// are never removed.
type MonitorInterface struct {
	Base    string `json:"base"`
	Name    string `json:"name"`
	Created bool   `json:"created"`
	WasUp   bool   `json:"was_up"`
}

// ResolveMonitorInterface returns the base and monitor interface names. The
// monitor name defaults to base+"mon", matching airmon-ng's convention.
func ResolveMonitorInterface(base, monitor string) (string, string, error) {
	base = strings.TrimSpace(base)
	monitor = strings.TrimSpace(monitor)
	if base == "" {
		return "", "", fmt.Errorf("Kismet base interface is empty")
	}
	if monitor == "" {
		monitor = base + "mon"
	}
	if monitor == base {
		return "", "", fmt.Errorf("monitor interface must differ from base interface %s", base)
	}
	return base, monitor, nil
}

// EnsureMonitorInterface reuses an existing monitor interface or creates one
// with iw. It deliberately avoids airmon-ng, which can kill NetworkManager.
func EnsureMonitorInterface(ctx context.Context, art *Artifacts, base, name string) (*MonitorInterface, error) {
	// airmon-ng may rename the original interface to <name>mon instead of
	// creating a new virtual interface, so an existing monitor interface is
	// usable even when the base name no longer exists.
	kind := InterfaceType(ctx, art, name)
	if kind != "" {
		if !strings.EqualFold(kind, "monitor") {
			return nil, fmt.Errorf("interface %s exists but is type %s, not monitor", name, kind)
		}
		// Kismet needs the interface administratively up. This does not affect
		// NetworkManager's management of the base/LAN interface.
		wasUp := IsLinkUp(name)
		art.Run(ctx, "", "ip", "link", "set", name, "up")
		return &MonitorInterface{Base: base, Name: name, WasUp: wasUp}, nil
	}
	if base == "" {
		return nil, fmt.Errorf("monitor interface %s does not exist and no base interface was given", name)
	}
	if _, err := net.InterfaceByName(base); err != nil {
		return nil, fmt.Errorf("base interface %s: %w", base, err)
	}

	art.Logf("creating monitor interface %s on %s", name, base)
	if result := art.Run(ctx, "", "iw", "dev", base, "interface", "add", name, "type", "monitor"); result.ExitCode != 0 {
		phy := WiphyFor(ctx, art, base)
		if phy == "" {
			return nil, fmt.Errorf("create monitor interface %s: %s", name, strings.TrimSpace(result.Stderr))
		}
		if fallback := art.Run(ctx, "", "iw", "phy", phy, "interface", "add", name, "type", "monitor"); fallback.ExitCode != 0 {
			return nil, fmt.Errorf("create monitor interface %s: %s", name, strings.TrimSpace(fallback.Stderr))
		}
	}
	if result, err := art.RunCheck(ctx, "", "ip", "link", "set", name, "up"); err != nil {
		return nil, fmt.Errorf("bring monitor interface %s up: %w (%s)", name, err, strings.TrimSpace(result.Stderr))
	}
	if err := waitFor(ctx, 5*time.Second, func() bool {
		return strings.EqualFold(InterfaceType(ctx, art, name), "monitor")
	}); err != nil {
		return nil, fmt.Errorf("monitor interface %s did not become ready: %w", name, err)
	}
	return &MonitorInterface{Base: base, Name: name, Created: true}, nil
}

// Remove removes only an interface that this run created.
func (m *MonitorInterface) Remove(ctx context.Context, art *Artifacts) error {
	if m == nil {
		return nil
	}
	if !m.Created {
		// A pre-existing interface is not ours to delete, but Kismet may have
		// left it down. Restore the link state we observed.
		if m.WasUp {
			art.Run(ctx, "", "ip", "link", "set", m.Name, "up")
		}
		return nil
	}
	if InterfaceType(ctx, art, m.Name) == "" {
		m.Created = false
		return nil
	}
	art.Logf("removing monitor interface %s", m.Name)
	art.Run(ctx, "", "ip", "link", "set", m.Name, "down")
	if result := art.Run(ctx, "", "iw", "dev", m.Name, "del"); result.ExitCode != 0 {
		return fmt.Errorf("delete monitor interface %s: %s", m.Name, strings.TrimSpace(result.Stderr))
	}
	if err := waitFor(ctx, 5*time.Second, func() bool {
		return InterfaceType(ctx, art, m.Name) == ""
	}); err != nil {
		return err
	}
	m.Created = false
	return nil
}

// InterfaceType returns the iw interface type, or an empty string when the
// interface does not exist.
func InterfaceType(ctx context.Context, art *Artifacts, iface string) string {
	if iface == "" {
		return ""
	}
	out := CommandText(ctx, art, "iw", "dev", iface, "info")
	if out == "" {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "type ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "type "))
		}
	}
	return ""
}

// WiphyFor returns the wiphy name (for example "phy0") for an interface.
func WiphyFor(ctx context.Context, art *Artifacts, iface string) string {
	out := CommandText(ctx, art, "iw", "dev", iface, "info")
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "wiphy ") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "wiphy "))
			if value != "" {
				return "phy" + value
			}
		}
	}
	return ""
}

// AdapterModesFor returns the supported interface modes for the phy that
// backs iface. Unlike AdapterModes it is unambiguous on multi-radio hosts.
func AdapterModesFor(ctx context.Context, art *Artifacts, iface string) []string {
	phy := WiphyFor(ctx, art, iface)
	if phy == "" {
		return AdapterModes(ctx, art, iface)
	}
	return parseAdapterModes(CommandText(ctx, art, "iw", "phy", phy, "info"))
}

func parseAdapterModes(out string) []string {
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
