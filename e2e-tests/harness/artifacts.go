// Package harness contains the shared plumbing for wifimap's privileged e2e
// tests.
package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// CommandResult captures one external command.
type CommandResult struct {
	Name     string        `json:"name"`
	Args     []string      `json:"args"`
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	ExitCode int           `json:"exit_code"`
	Duration time.Duration `json:"duration_ns"`
	Err      string        `json:"err,omitempty"`
}

// ResultEntry is one test result entry.
type ResultEntry struct {
	Name    string         `json:"name"`
	Status  string         `json:"status"`
	Time    string         `json:"time"`
	Details map[string]any `json:"details,omitempty"`
}

// Artifacts owns the log directory for one e2e run.
type Artifacts struct {
	Root    string
	RunDir  string
	mu      sync.Mutex
	results []ResultEntry
	logFile *os.File
	cmdFile *os.File
}

// NewArtifacts creates <root>/latest and opens the run logs.
func NewArtifacts(root string) (*Artifacts, error) {
	if root == "" {
		root = "../build/e2e-artifacts"
	}
	runDir := filepath.Join(root, "latest")
	if err := os.RemoveAll(runDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(filepath.Join(runDir, "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	cmdFile, err := os.OpenFile(filepath.Join(runDir, "commands.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		_ = logFile.Close()
		return nil, err
	}
	return &Artifacts{Root: root, RunDir: runDir, logFile: logFile, cmdFile: cmdFile}, nil
}

// Close writes summary.json and closes the log files.
func (a *Artifacts) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	summary := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339Nano),
		"results":      a.results,
	}
	data, _ := json.MarshalIndent(summary, "", "\t")
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(a.RunDir, "summary.json"), data, 0o644); err != nil {
		return err
	}
	if a.logFile != nil {
		_ = a.logFile.Close()
	}
	if a.cmdFile != nil {
		_ = a.cmdFile.Close()
	}
	return nil
}

// Logf writes a line to run.log.
func (a *Artifacts) Logf(format string, args ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	line := fmt.Sprintf("%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf(format, args...))
	_, _ = a.logFile.WriteString(line)
}

// Write writes a file inside the run directory.
func (a *Artifacts) Write(name string, data []byte) error {
	path := filepath.Join(a.RunDir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// WriteJSON writes pretty-printed JSON inside the run directory.
func (a *Artifacts) WriteJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "\t")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return a.Write(name, data)
}

// Result records a test result for summary.json.
func (a *Artifacts) Result(name, status string, details map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.results = append(a.results, ResultEntry{
		Name:    name,
		Status:  status,
		Time:    time.Now().UTC().Format(time.RFC3339Nano),
		Details: details,
	})
}

// Run executes a command and records its output.
func (a *Artifacts) Run(ctx context.Context, dir string, name string, args ...string) CommandResult {
	started := time.Now()
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	result := CommandResult{
		Name:     name,
		Args:     args,
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(started),
	}
	if err != nil {
		result.Err = err.Error()
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		} else {
			result.ExitCode = -1
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	fmt.Fprintf(a.cmdFile, "\n$ %s %s\n", name, strings.Join(args, " "))
	fmt.Fprintf(a.cmdFile, "cwd: %s\nduration: %s\nexit: %d\n", dir, result.Duration, result.ExitCode)
	if result.Stdout != "" {
		fmt.Fprintf(a.cmdFile, "--- stdout ---\n%s\n", truncate(result.Stdout, 64*1024))
	}
	if result.Stderr != "" {
		fmt.Fprintf(a.cmdFile, "--- stderr ---\n%s\n", truncate(result.Stderr, 64*1024))
	}
	if result.Err != "" {
		fmt.Fprintf(a.cmdFile, "--- err ---\n%s\n", result.Err)
	}
	return result
}

// RunCheck executes a command and returns an error when it fails.
func (a *Artifacts) RunCheck(ctx context.Context, dir string, name string, args ...string) (CommandResult, error) {
	result := a.Run(ctx, dir, name, args...)
	if result.ExitCode != 0 {
		return result, fmt.Errorf("%s %s failed (%d): %s", name, strings.Join(args, " "), result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return result, nil
}

// Capture writes the output of a command to a file.
func (a *Artifacts) Capture(ctx context.Context, file string, name string, args ...string) {
	result := a.Run(ctx, "", name, args...)
	_ = a.Write(file, []byte("$ "+name+" "+strings.Join(args, " ")+"\n"+result.Stdout+result.Stderr))
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "\n... truncated ...\n"
}

// SortedKeys returns sorted map keys, used for deterministic JSON and logs.
func SortedKeys[V any](input map[string]V) []string {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
