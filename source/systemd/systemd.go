// Package systemd provides small, testable wrappers around systemctl for
// service lifecycle management.
package systemd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Status is the systemd unit state.
type Status string

const (
	StatusActive   Status = "active"
	StatusInactive Status = "inactive"
	StatusFailed   Status = "failed"
	StatusUnknown  Status = "unknown"
)

// Result is the output of one command.
type Result struct {
	Output   string
	ExitCode int
	Err      error
}

// Runner executes one command. It is injectable for tests.
type Runner func(ctx context.Context, password string, name string, args ...string) Result

// Manager controls a single systemd service.
type Manager struct {
	Service string
	Sudo    bool
	Runner  Runner
}

// New returns a manager for service. Sudo is enabled automatically for
// unprivileged processes.
func New(service string) *Manager {
	return &Manager{Service: service, Sudo: os.Geteuid() != 0, Runner: run}
}

func (m *Manager) runner() Runner {
	if m.Runner != nil {
		return m.Runner
	}
	return run
}

// Status returns the unit state.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	result := m.runner()(ctx, "", "systemctl", "is-active", m.Service)
	status := parseStatus(result.Output)
	if status != StatusUnknown {
		return status, nil
	}
	if result.Err != nil {
		return StatusUnknown, fmt.Errorf("systemctl is-active %s: %w: %s", m.Service, result.Err, strings.TrimSpace(result.Output))
	}
	return StatusUnknown, nil
}

// IsActive reports whether the unit is active.
func (m *Manager) IsActive(ctx context.Context) (bool, error) {
	status, err := m.Status(ctx)
	return status == StatusActive, err
}

// Exists reports whether systemd knows the unit.
func (m *Manager) Exists(ctx context.Context) (bool, error) {
	result := m.runner()(ctx, "", "systemctl", "list-unit-files", "--type=service", "--no-legend", m.Service)
	if result.Err != nil {
		if result.ExitCode == 1 {
			return false, nil
		}
		return false, fmt.Errorf("systemctl list-unit-files %s: %w: %s", m.Service, result.Err, strings.TrimSpace(result.Output))
	}
	return strings.Contains(result.Output, m.Service), nil
}

// Start starts the unit. With no password it uses `sudo -n` so a cached sudo
// timestamp can be used without prompting. With a password it runs `sudo -S`.
func (m *Manager) Start(ctx context.Context, password string) error {
	if !m.Sudo {
		result := m.runner()(ctx, "", "systemctl", "start", m.Service)
		return commandError("start", m.Service, result)
	}
	if password == "" {
		result := m.runner()(ctx, "", "sudo", "-n", "systemctl", "start", m.Service)
		return commandError("start", m.Service, result)
	}
	result := m.runner()(ctx, password, "sudo", "-S", "-p", "", "systemctl", "start", m.Service)
	return commandError("start", m.Service, result)
}

// Stop stops the unit.
func (m *Manager) Stop(ctx context.Context, password string) error {
	if !m.Sudo {
		result := m.runner()(ctx, "", "systemctl", "stop", m.Service)
		return commandError("stop", m.Service, result)
	}
	if password == "" {
		result := m.runner()(ctx, "", "sudo", "-n", "systemctl", "stop", m.Service)
		return commandError("stop", m.Service, result)
	}
	result := m.runner()(ctx, password, "sudo", "-S", "-p", "", "systemctl", "stop", m.Service)
	return commandError("stop", m.Service, result)
}

// WaitActive waits until the unit is active.
func (m *Manager) WaitActive(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		active, err := m.IsActive(ctx)
		if err == nil && active {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return fmt.Errorf("%s did not become active within %s", m.Service, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func commandError(action, service string, result Result) error {
	if result.Err == nil {
		return nil
	}
	message := strings.TrimSpace(result.Output)
	if message == "" {
		message = result.Err.Error()
	}
	return fmt.Errorf("systemctl %s %s: %s", action, service, message)
}

func parseStatus(output string) Status {
	fields := strings.Fields(strings.TrimSpace(output))
	if len(fields) == 0 {
		return StatusUnknown
	}
	switch fields[0] {
	case "active":
		return StatusActive
	case "inactive":
		return StatusInactive
	case "failed":
		return StatusFailed
	default:
		return StatusUnknown
	}
}

func run(ctx context.Context, password string, name string, args ...string) Result {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if password != "" {
		cmd.Stdin = strings.NewReader(password + "\n")
	}
	output, err := cmd.CombinedOutput()
	result := Result{Output: string(output), Err: err}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		} else {
			result.ExitCode = -1
		}
	}
	return result
}
