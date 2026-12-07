package harness

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Snapshot records the state we are allowed to change temporarily.
type Snapshot struct {
	Iface       string `json:"iface"`
	Managed     bool   `json:"managed"`
	Autoconnect bool   `json:"autoconnect"`
	RadioHW     bool   `json:"radio_hw"`
	Radio       bool   `json:"radio"`
	SoftBlocked bool   `json:"soft_blocked"`
	HardBlocked bool   `json:"hard_blocked"`
	LinkUp      bool   `json:"link_up"`
	Profiles    string `json:"profiles"`
}

// SnapshotState records the NetworkManager, rfkill, and link state of iface.
func SnapshotState(ctx context.Context, art *Artifacts, iface string) (*Snapshot, error) {
	s := &Snapshot{Iface: iface}
	s.Managed = parseYesNo(CommandText(ctx, art, "nmcli", "-g", "GENERAL.NM-MANAGED", "device", "show", iface))
	s.Autoconnect = parseYesNo(CommandText(ctx, art, "nmcli", "-g", "GENERAL.AUTOCONNECT", "device", "show", iface))
	s.RadioHW, s.Radio = parseRadio(ctx, art)
	s.SoftBlocked, s.HardBlocked = parseRfkill(ctx, art)
	s.LinkUp = IsLinkUp(iface)
	s.Profiles = CommandText(ctx, art, "nmcli", "-t", "-f", "NAME,UUID,TYPE", "connection", "show")
	if !s.Managed && s.Autoconnect {
		// NM can report the last known value for an unmanaged device. Preserve
		// it anyway so Restore is symmetric.
	}
	return s, nil
}

// PrepareIW releases the device from NetworkManager and brings it up for raw
// iw scans. It does not modify connection profiles.
func (s *Snapshot) PrepareIW(ctx context.Context, art *Artifacts) error {
	if s.HardBlocked {
		return fmt.Errorf("%s is hard-blocked by rfkill", s.Iface)
	}
	art.Logf("prepare iw: autoconnect=no managed=no radio=on link=up for %s", s.Iface)
	if result := art.Run(ctx, "", "nmcli", "device", "set", s.Iface, "autoconnect", "no"); result.ExitCode != 0 {
		art.Logf("warning: disable autoconnect failed: %s", strings.TrimSpace(result.Stderr))
	}
	if result, err := art.RunCheck(ctx, "", "nmcli", "device", "set", s.Iface, "managed", "no"); err != nil {
		return err
	} else if result.ExitCode != 0 {
		return fmt.Errorf("nmcli managed no failed")
	}
	if !s.Radio {
		if _, err := art.RunCheck(ctx, "", "nmcli", "radio", "wifi", "on"); err != nil {
			return err
		}
	}
	art.Run(ctx, "", "rfkill", "unblock", "wifi")
	if _, err := art.RunCheck(ctx, "", "ip", "link", "set", s.Iface, "up"); err != nil {
		return err
	}
	return waitFor(ctx, 5*time.Second, func() bool { return IsLinkUp(s.Iface) })
}

// PrepareNM makes the device managed and radio-enabled for nmcli scans. It
// disables autoconnect temporarily so a saved profile cannot hijack the
// interface.
func (s *Snapshot) PrepareNM(ctx context.Context, art *Artifacts) error {
	if s.HardBlocked {
		return fmt.Errorf("%s is hard-blocked by rfkill", s.Iface)
	}
	art.Logf("prepare nmcli: autoconnect=no managed=yes radio=on for %s", s.Iface)
	if _, err := art.RunCheck(ctx, "", "nmcli", "device", "set", s.Iface, "autoconnect", "no"); err != nil {
		return fmt.Errorf("disable autoconnect before NM scan: %w", err)
	}
	if !s.Radio {
		if _, err := art.RunCheck(ctx, "", "nmcli", "radio", "wifi", "on"); err != nil {
			return err
		}
	}
	art.Run(ctx, "", "rfkill", "unblock", "wifi")
	if _, err := art.RunCheck(ctx, "", "nmcli", "device", "set", s.Iface, "managed", "yes"); err != nil {
		return err
	}
	return waitFor(ctx, 10*time.Second, func() bool {
		state := strings.ToLower(CommandText(ctx, art, "nmcli", "-g", "GENERAL.STATE", "device", "show", s.Iface))
		return state != "" && !strings.Contains(state, "unavailable") && !strings.Contains(state, "unmanaged")
	})
}

// Restore returns NetworkManager, rfkill, and link state to the snapshot.
func (s *Snapshot) Restore(ctx context.Context, art *Artifacts) error {
	art.Logf("restore state for %s: radio=%v softblock=%v managed=%v autoconnect=%v", s.Iface, s.Radio, s.SoftBlocked, s.Managed, s.Autoconnect)
	var failures []string
	check := func(err error) {
		if err != nil {
			failures = append(failures, err.Error())
		}
	}

	art.Run(ctx, "", "ip", "link", "set", s.Iface, "down")

	if s.Radio {
		_, err := art.RunCheck(ctx, "", "nmcli", "radio", "wifi", "on")
		check(err)
	} else {
		_, err := art.RunCheck(ctx, "", "nmcli", "radio", "wifi", "off")
		check(err)
	}
	if s.SoftBlocked {
		art.Run(ctx, "", "rfkill", "block", "wifi")
	} else {
		art.Run(ctx, "", "rfkill", "unblock", "wifi")
	}

	managed := "no"
	if s.Managed {
		managed = "yes"
	}
	_, err := art.RunCheck(ctx, "", "nmcli", "device", "set", s.Iface, "managed", managed)
	check(err)

	autoconnect := "no"
	if s.Autoconnect {
		autoconnect = "yes"
	}
	_, err = art.RunCheck(ctx, "", "nmcli", "device", "set", s.Iface, "autoconnect", autoconnect)
	check(err)

	if len(failures) > 0 {
		return fmt.Errorf("restore failures: %s", strings.Join(failures, "; "))
	}
	return nil
}

// ProfilesUnchanged compares the connection profile list before and after.
func ProfilesUnchanged(before, after string) bool {
	return normalizeLines(before) == normalizeLines(after)
}

func parseYesNo(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value == "yes" || value == "true" || value == "1" || value == "enabled"
}

func parseRadio(ctx context.Context, art *Artifacts) (hardware bool, enabled bool) {
	out := CommandText(ctx, art, "nmcli", "radio", "all")
	lines := nonEmptyLines(out)
	if len(lines) < 2 {
		return false, false
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) >= 2 {
		hardware = fields[0] == "enabled"
		enabled = fields[1] == "enabled"
	}
	return hardware, enabled
}

func parseRfkill(ctx context.Context, art *Artifacts) (soft bool, hard bool) {
	out := CommandText(ctx, art, "rfkill", "list", "wifi")
	for _, line := range strings.Split(out, "\n") {
		lower := strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(lower, "soft blocked:") {
			soft = strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(lower, "soft blocked:")), "yes")
		}
		if strings.HasPrefix(lower, "hard blocked:") {
			hard = strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(lower, "hard blocked:")), "yes")
		}
	}
	return soft, hard
}

func waitFor(ctx context.Context, timeout time.Duration, check func() bool) error {
	deadline := time.Now().Add(timeout)
	for {
		if check() {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("condition not met within %s", timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func nonEmptyLines(value string) []string {
	var result []string
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}

func normalizeLines(value string) string {
	lines := nonEmptyLines(value)
	for i := range lines {
		lines[i] = strings.Join(strings.Fields(lines[i]), " ")
	}
	return strings.Join(lines, "\n")
}
