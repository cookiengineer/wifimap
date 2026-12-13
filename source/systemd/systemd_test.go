package systemd

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestStatusAndExists(t *testing.T) {
	var calls []string
	manager := &Manager{
		Service: "gpsd.service",
		Runner: func(ctx context.Context, password string, name string, args ...string) Result {
			calls = append(calls, name+" "+strings.Join(args, " "))
			switch {
			case strings.Contains(strings.Join(args, " "), "is-active"):
				return Result{Output: "active\n"}
			case strings.Contains(strings.Join(args, " "), "list-unit-files"):
				return Result{Output: "gpsd.service disabled disabled\n"}
			default:
				return Result{}
			}
		},
	}
	status, err := manager.Status(context.Background())
	if err != nil || status != StatusActive {
		t.Fatalf("status = %v, err = %v", status, err)
	}
	active, err := manager.IsActive(context.Background())
	if err != nil || !active {
		t.Fatalf("active = %v, err = %v", active, err)
	}
	exists, err := manager.Exists(context.Background())
	if err != nil || !exists {
		t.Fatalf("exists = %v, err = %v", exists, err)
	}
	if len(calls) != 3 {
		t.Fatalf("unexpected calls: %#v", calls)
	}
}

func TestStartWithPassword(t *testing.T) {
	var gotPassword, gotCommand string
	manager := &Manager{
		Service: "kismet.service",
		Sudo:    true,
		Runner: func(ctx context.Context, password string, name string, args ...string) Result {
			gotPassword = password
			gotCommand = name + " " + strings.Join(args, " ")
			return Result{}
		},
	}
	if err := manager.Start(context.Background(), "hunter2"); err != nil {
		t.Fatal(err)
	}
	if gotPassword != "hunter2" {
		t.Fatalf("password not passed to runner")
	}
	if !strings.Contains(gotCommand, "sudo -S -p  systemctl start kismet.service") {
		t.Fatalf("unexpected command: %q", gotCommand)
	}
}

func TestStartWithoutPassword(t *testing.T) {
	var gotCommand string
	manager := &Manager{
		Service: "kismet.service",
		Sudo:    true,
		Runner: func(ctx context.Context, password string, name string, args ...string) Result {
			gotCommand = name + " " + strings.Join(args, " ")
			return Result{}
		},
	}
	if err := manager.Start(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotCommand, "sudo -n systemctl start kismet.service") {
		t.Fatalf("unexpected command: %q", gotCommand)
	}
}

func TestStartFailure(t *testing.T) {
	manager := &Manager{
		Service: "kismet.service",
		Sudo:    true,
		Runner: func(ctx context.Context, password string, name string, args ...string) Result {
			return Result{Output: "Failed to start", ExitCode: 1, Err: errors.New("exit 1")}
		},
	}
	if err := manager.Start(context.Background(), "bad"); err == nil {
		t.Fatal("expected start error")
	}
}
