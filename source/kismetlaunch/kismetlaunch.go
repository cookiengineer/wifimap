// Package kismetlaunch starts a private, transient Kismet instance when no
// system Kismet service is installed.
package kismetlaunch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Runtime describes the private Kismet instance.
type Runtime struct {
	Unit       string `json:"unit"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	Address    string `json:"address"`
	ConfigPath string `json:"config_path"`
	HomeDir    string `json:"home_dir"`
	Interface  string `json:"interface,omitempty"`
}

// Options configures the fallback launcher.
type Options struct {
	StateDir   string
	BaseConfig string
	Kismet     string
	SystemdRun string
	Interface  string
	Address    string
	Unit       string
	Username   string
	Password   string
	AppPID     int
	Timeout    time.Duration
}

// DefaultStateDir returns the private Kismet state directory.
func DefaultStateDir() string {
	if value := os.Getenv("XDG_STATE_HOME"); value != "" {
		return filepath.Join(value, "wifimap", "kismet")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "wifimap-kismet"
	}
	return filepath.Join(home, ".local", "state", "wifimap", "kismet")
}

// LoadRuntime reads the saved private Kismet credentials.
func LoadRuntime(stateDir string) (*Runtime, error) {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	data, err := os.ReadFile(filepath.Join(stateDir, "runtime.json"))
	if err != nil {
		return nil, err
	}
	var runtime Runtime
	if err := json.Unmarshal(data, &runtime); err != nil {
		return nil, err
	}
	return &runtime, nil
}

func saveRuntime(stateDir string, runtime *Runtime) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(runtime, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := filepath.Join(stateDir, "runtime.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Start launches a transient Kismet unit with private credentials and waits
// for its API. It returns the runtime credentials to use for API requests.
func Start(ctx context.Context, sudoPassword string, opts Options) (*Runtime, error) {
	if opts.StateDir == "" {
		opts.StateDir = DefaultStateDir()
	}
	if opts.BaseConfig == "" {
		opts.BaseConfig = "/etc/kismet/kismet.conf"
	}
	if opts.Kismet == "" {
		path, err := exec.LookPath("kismet")
		if err != nil {
			return nil, fmt.Errorf("kismet binary not found")
		}
		opts.Kismet = path
	}
	if opts.SystemdRun == "" {
		path, err := exec.LookPath("systemd-run")
		if err != nil {
			return nil, fmt.Errorf("systemd-run not found")
		}
		opts.SystemdRun = path
	}
	if opts.Interface == "" {
		return nil, fmt.Errorf("no Wi-Fi interface for Kismet")
	}
	if opts.Unit == "" {
		opts.Unit = "wifimap-kismet.service"
	}
	if opts.Address == "" {
		opts.Address = "http://127.0.0.1:2501"
	}
	if opts.AppPID == 0 {
		opts.AppPID = os.Getpid()
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 25 * time.Second
	}

	runtime, err := LoadRuntime(opts.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if runtime == nil {
		runtime = &Runtime{Unit: opts.Unit, Address: opts.Address}
	}
	runtime.Unit = opts.Unit
	runtime.Address = opts.Address
	runtime.Interface = opts.Interface
	if opts.Username != "" {
		runtime.Username = opts.Username
	}
	if runtime.Username == "" {
		runtime.Username = "wifimap"
	}
	if opts.Password != "" {
		runtime.Password = opts.Password
	}
	if runtime.Password == "" {
		password, err := randomPassword()
		if err != nil {
			return nil, err
		}
		runtime.Password = password
	}

	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		return nil, err
	}
	runtime.HomeDir = filepath.Join(opts.StateDir, "home")
	runtime.ConfigPath = filepath.Join(opts.StateDir, "kismet.conf")
	if err := os.MkdirAll(runtime.HomeDir, 0o755); err != nil {
		return nil, err
	}
	if err := writeConfig(opts.BaseConfig, runtime); err != nil {
		return nil, err
	}
	if err := saveRuntime(opts.StateDir, runtime); err != nil {
		return nil, err
	}

	// A previous transient instance may still exist; stop and clear it.
	_, _ = runSudo(ctx, sudoPassword, "systemctl", "stop", opts.Unit)
	_, _ = runSudo(ctx, sudoPassword, "systemctl", "reset-failed", opts.Unit)

	// Keep the transient Kismet instance tied to the app lifetime. The shell
	// monitors the app PID and terminates Kismet when the app exits or crashes.
	monitor := `app=$1; shift; "$@" & kpid=$!; while kill -0 "$app" 2>/dev/null; do if ! kill -0 "$kpid" 2>/dev/null; then exit 1; fi; sleep 2; done; kill "$kpid" 2>/dev/null; wait "$kpid" 2>/dev/null`
	kismetArgs := []string{
		"-f", runtime.ConfigPath,
		"--homedir", runtime.HomeDir,
		"--no-ncurses-wrapper",
		"--no-console-wrapper",
		"-n",
		"-c", opts.Interface + ":name=wifimap",
	}
	args := []string{
		"--unit=" + opts.Unit,
		"--property=Restart=on-failure",
		"--property=StandardOutput=null",
		"--property=StandardError=journal",
		"/bin/sh", "-c", monitor, "wifimap-monitor",
		strconv.Itoa(opts.AppPID), opts.Kismet,
	}
	args = append(args, kismetArgs...)
	if _, err := runSudo(ctx, sudoPassword, opts.SystemdRun, args...); err != nil {
		return nil, err
	}

	if err := waitAPI(ctx, runtime, opts.Timeout); err != nil {
		return nil, err
	}
	return runtime, nil
}

// Stop stops a private Kismet transient unit.
func Stop(ctx context.Context, sudoPassword string, runtime *Runtime) error {
	if runtime == nil || runtime.Unit == "" {
		return nil
	}
	if _, err := runSudo(ctx, sudoPassword, "systemctl", "stop", runtime.Unit); err != nil {
		return err
	}
	_, _ = runSudo(ctx, sudoPassword, "systemctl", "reset-failed", runtime.Unit)
	return nil
}

func writeConfig(basePath string, runtime *Runtime) error {
	base, err := os.ReadFile(basePath)
	if err != nil {
		return fmt.Errorf("read Kismet base config %s: %w", basePath, err)
	}
	port := 2501
	if parsed, err := url.Parse(runtime.Address); err == nil && parsed.Port() != "" {
		if value, err := strconv.Atoi(parsed.Port()); err == nil {
			port = value
		}
	}
	config := string(base)
	config += "\n# wifimap private fallback\n"
	config += "httpd_username=" + runtime.Username + "\n"
	config += "httpd_password=" + runtime.Password + "\n"
	config += "httpd_bind_address=127.0.0.1\n"
	config += "httpd_port=" + strconv.Itoa(port) + "\n"
	if err := os.WriteFile(runtime.ConfigPath, []byte(config), 0o600); err != nil {
		return err
	}
	return nil
}

func waitAPI(ctx context.Context, runtime *Runtime, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	address := strings.TrimRight(runtime.Address, "/") + "/system/status.json"
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err == nil {
			request.SetBasicAuth(runtime.Username, runtime.Password)
			response, err := client.Do(request)
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("private Kismet API did not become ready within %s", timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func runSudo(ctx context.Context, password, name string, args ...string) (string, error) {
	var command *exec.Cmd
	if os.Geteuid() == 0 {
		command = exec.CommandContext(ctx, name, args...)
	} else if password == "" {
		command = exec.CommandContext(ctx, "sudo", append([]string{"-n", name}, args...)...)
	} else {
		command = exec.CommandContext(ctx, "sudo", append([]string{"-S", "-p", "", name}, args...)...)
		command.Stdin = strings.NewReader(password + "\n")
	}
	command.Env = append(os.Environ(), "LC_ALL=C")
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return "", fmt.Errorf("%s failed: %s", filepath.Base(name), message)
	}
	return string(output), nil
}

func randomPassword() (string, error) {
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}
