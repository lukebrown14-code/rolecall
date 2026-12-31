package main_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
)

func withoutDisplay(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, "DISPLAY=") ||
			strings.HasPrefix(entry, "WAYLAND_DISPLAY=") ||
			strings.HasPrefix(entry, "GDK_BACKEND=") {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// launchUntil starts a default `rolecall` launch and returns its output once it exits by
// itself or once ready reports what the test waits for. With no display, Linux exits at
// the window; a macOS session always reaches the window server, so there the window
// opens and stays open until the test stops it. A nil ready waits briefly instead, for
// a launch whose point is what it must not do. exited is false when the test stopped it.
func launchUntil(t *testing.T, cmd *exec.Cmd, ready func() bool) (out []byte, exited bool, err error) {
	t.Helper()
	var buf strings.Builder
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	limit := time.After(15 * time.Second)
	if ready == nil {
		limit = time.After(3 * time.Second)
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return []byte(buf.String()), true, err
		case <-tick.C:
			if ready == nil || !ready() {
				continue
			}
		case <-limit:
			if ready != nil {
				_ = cmd.Process.Kill()
				<-done
				t.Fatalf("launch neither exited nor got ready in time; output:\n%s", buf.String())
			}
		}
		_ = cmd.Process.Kill()
		<-done
		return []byte(buf.String()), false, nil
	}
}

// exists reports whether every path is there.
func exists(paths ...string) func() bool {
	return func() bool {
		for _, p := range paths {
			if _, err := os.Stat(p); err != nil {
				return false
			}
		}
		return true
	}
}

// `rolecall mcp` returns before any GUI toolkit code runs, so it answers an MCP
// initialize handshake cleanly when both DISPLAY and WAYLAND_DISPLAY are unset.
func TestCLIMCPInitializesWithoutDisplay(t *testing.T) {
	binary := buildRolecall(t)
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`
	const listResources = `{"jsonrpc":"2.0","id":1,"method":"resources/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	t.Run("records the client", func(t *testing.T) { checkMCPConnection(t, binary, initialize, false) })
	t.Run("records a client without a handshake", func(t *testing.T) { checkMCPConnection(t, binary, listResources, false) })
	t.Run("starts when the record cannot be saved", func(t *testing.T) { checkMCPConnection(t, binary, initialize, true) })
}

func checkMCPConnection(t *testing.T, binary, request string, blocked bool) {
	t.Helper()
	workspace := legacyWorkspace(t)
	record := filepath.Join(workspace, ".rolecall-last-client.json")
	if blocked {
		if err := os.Mkdir(record, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, binary, "mcp", "--dir", workspace)
	home, config := t.TempDir(), t.TempDir()
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home,
		"XDG_CONFIG_HOME="+config, "APPDATA="+config, "LOCALAPPDATA="+config)
	started := time.Now()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	if _, err := io.WriteString(stdin, request+"\n"); err != nil {
		t.Fatalf("write request: %v; stderr: %s", err, stderr.String())
	}

	lines := bufio.NewScanner(stdout)
	if !lines.Scan() {
		t.Fatalf("no response: %v; stderr: %s", lines.Err(), stderr.String())
	}
	var resp struct {
		Version string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(lines.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON-RPC response %q: %v", lines.Text(), err)
	}
	if resp.Version != "2.0" || resp.ID != 1 || len(resp.Result) == 0 {
		t.Fatalf("unexpected response: %s", lines.Text())
	}

	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("mcp exit error: %v; stderr: %s", err, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(workspace, "rolecall.sqlite")); err != nil {
		t.Fatalf("MCP launch did not migrate Workspace: %v", err)
	}
	if got := beyondImportProgress(stderr.String(), time.Since(started)); got != "" {
		t.Errorf("mcp wrote to stderr without a display: %q", got)
	}
	if blocked {
		return
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]string
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, saved["at"])
	if err != nil || at.Before(started) || at.After(time.Now()) || len(saved) != 2 || saved["name"] != "test" {
		t.Fatalf("expected only the client name and connection time, got %s", data)
	}
}

// `rolecall --version` returns before any GUI toolkit code runs.
func TestCLIVersionWithoutDisplay(t *testing.T) {
	binary := buildRolecall(t)
	cmd := exec.Command(binary, "--version")
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "rolecall dev\n" {
		t.Fatalf("--version without display = %q, %v; want \"rolecall dev\\n\"", out, err)
	}
}

// With no display available, default `rolecall` exits cleanly with status 1 and a clear
// error message (never crashing with SIGABRT/SIGSEGV), and writes no handoff file.
func TestCLINativeWindowWithoutDisplayExitsCleanly(t *testing.T) {
	if !window.BuiltWithGUI() {
		t.Skip("nogui build has no native desktop window (tested by TestCLINoGUI)")
	}
	if runtime.GOOS == "darwin" {
		t.Skip("macOS has no display variable to unset: a logged-in session always reaches the window server, so the window would open")
	}
	binary := buildRolecall(t)
	workspace := legacyWorkspace(t)
	temp := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, binary, "--dir", workspace)
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir(), "TMPDIR="+temp)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit without a display; output = %q", out)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("exit err = %v (code %d), want clean exit code 1; output:\n%s", err, exitErr.ExitCode(), out)
	}
	want := "no display is available"
	if runtime.GOOS != "linux" {
		want = "not available on this platform"
	}
	if !strings.Contains(string(out), want) {
		t.Errorf("output = %q, want %q", out, want)
	}
	if left, readErr := os.ReadDir(temp); readErr != nil || len(left) != 0 {
		t.Errorf("TMPDIR not empty after window mode failure: %v (%v)", left, readErr)
	}
}

// Launching default `rolecall` with no config.toml creates ~/.rolecall/workspace
// and config.toml before attempting to open the native window.
func TestCLIFirstRunAutoCreatesStarterWorkspace(t *testing.T) {
	if !window.BuiltWithGUI() {
		t.Skip("nogui build refuses default window mode before first-run starter setup")
	}
	binary := buildRolecall(t)
	home := t.TempDir()
	starter := filepath.Join(home, ".rolecall", "workspace")
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")

	cmd := exec.Command(binary)
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME=")
	out, exited, err := launchUntil(t, cmd, exists(configPath))
	if exited && err == nil {
		t.Fatalf("expected non-zero exit without display; output = %q", out)
	}
	if _, statErr := os.Stat(filepath.Join(starter, "rolecall.sqlite")); statErr != nil {
		t.Fatalf("starter rolecall.sqlite not created: %v (output: %s)", statErr, out)
	}
	if _, err := os.Stat(filepath.Join(starter, ".git")); !os.IsNotExist(err) {
		t.Fatal("unexpected Git repository")
	}
	cfgBytes, readErr := os.ReadFile(configPath)
	if readErr != nil || !strings.Contains(string(cfgBytes), strings.Trim(strconv.Quote(starter), `"`)) {
		t.Fatalf("config.toml = %q (%v), want path %q", string(cfgBytes), readErr, starter)
	}
}

// Launching default `rolecall` when ~/.rolecall/workspace already holds non-Workspace files leaves
// ~/.rolecall/workspace untouched and does not write config.toml.
func TestCLIFirstRunConflictLeavesDefaultFolderUntouched(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	conflict := filepath.Join(home, ".rolecall", "workspace")
	if err := os.MkdirAll(conflict, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(conflict, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binary)
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME=")
	_, _, _ = launchUntil(t, cmd, nil)

	if got, err := os.ReadFile(sentinel); err != nil || string(got) != "untouched" {
		t.Fatalf("sentinel file modified: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(conflict, "rolecall.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("rolecall.sqlite created inside non-Workspace ~/.rolecall/workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "rolecall", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("config.toml written despite conflict: %v", err)
	}
}
