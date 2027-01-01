package main_test

import (
	"bufio"
	"bytes"
	"context"
	"debug/elf"
	"debug/macho"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

var cachedNoGUIRolecall = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "rolecall-nogui-testbin-*")
	if err != nil {
		return "", err
	}
	testenv.RegisterCleanup(func() { _ = os.RemoveAll(dir) })
	binary := filepath.Join(dir, testenv.Exe("rolecall-nogui"))
	cmd := exec.Command("go", "build", "-tags", "nogui", "-o", binary, "..")
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "CGO_ENABLED=") {
			continue
		}
		env = append(env, entry)
	}
	cmd.Env = append(env, "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("CGO_ENABLED=0 go build -tags nogui failed: %s %w", out, err)
	}
	return binary, nil
})

func buildNoGUIRolecall(t *testing.T) string {
	t.Helper()
	binary, err := cachedNoGUIRolecall()
	if err != nil {
		t.Fatal(err)
	}
	return binary
}

// The nogui build compiles without CGo or GUI libraries and supports every headless
// command plus browser mode, while default launch prints a one-line message and exits 1.
func TestCLINoGUI(t *testing.T) {
	binary := buildNoGUIRolecall(t)
	workspace := legacyWorkspace(t)

	t.Run("no GUI libraries linked", func(t *testing.T) {
		switch runtime.GOOS {
		case "linux":
			f, err := elf.Open(binary)
			if err != nil {
				t.Fatalf("open ELF %s: %v", binary, err)
			}
			defer f.Close()
			libs, err := f.ImportedLibraries()
			if err != nil {
				t.Fatalf("read imported libraries: %v", err)
			}
			if len(libs) != 0 {
				t.Errorf("CGO_ENABLED=0 nogui Linux binary imports dynamic libraries: %v", libs)
			}
			for _, lib := range libs {
				lower := strings.ToLower(lib)
				for _, forbidden := range []string{"gtk", "webkit", "gdk", "glib"} {
					if strings.Contains(lower, forbidden) {
						t.Errorf("nogui binary dynamically links GUI library %q", lib)
					}
				}
			}
		case "darwin":
			f, err := macho.Open(binary)
			if err != nil {
				t.Fatalf("open Mach-O %s: %v", binary, err)
			}
			defer f.Close()
			libs, err := f.ImportedLibraries()
			if err != nil {
				t.Fatalf("read imported libraries: %v", err)
			}
			for _, lib := range libs {
				lower := strings.ToLower(lib)
				for _, forbidden := range []string{"webkit", "appkit", "cocoa", "gtk"} {
					if strings.Contains(lower, forbidden) {
						t.Errorf("nogui binary dynamically links GUI framework %q", lib)
					}
				}
			}
		}
	})

	t.Run("mcp initializes cleanly without display", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()

		started := time.Now()
		cmd := exec.CommandContext(ctx, binary, "mcp", "--dir", workspace)
		cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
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

		req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}` + "\n"
		if _, err := io.WriteString(stdin, req); err != nil {
			t.Fatalf("write initialize: %v; stderr: %s", err, stderr.String())
		}

		lines := bufio.NewScanner(stdout)
		if !lines.Scan() {
			t.Fatalf("no initialize response: %v; stderr: %s", lines.Err(), stderr.String())
		}
		var resp struct {
			Version string `json:"jsonrpc"`
			ID      int    `json:"id"`
			Result  struct {
				ServerInfo struct {
					Name string `json:"name"`
				} `json:"serverInfo"`
			} `json:"result"`
		}
		if err := json.Unmarshal(lines.Bytes(), &resp); err != nil {
			t.Fatalf("invalid JSON-RPC response %q: %v", lines.Text(), err)
		}
		if resp.Version != "2.0" || resp.ID != 1 || resp.Result.ServerInfo.Name != "rolecall" {
			t.Fatalf("unexpected initialize response: %s", lines.Text())
		}

		if err := stdin.Close(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("mcp exit error: %v; stderr: %s", err, stderr.String())
		}
		if got := beyondImportProgress(stderr.String(), time.Since(started)); got != "" {
			t.Errorf("mcp wrote to stderr: %q", got)
		}
	})

	t.Run("version succeeds", func(t *testing.T) {
		cmd := exec.Command(binary, "--version")
		cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != "rolecall dev\n" {
			t.Fatalf("--version = %q, %v; want \"rolecall dev\\n\"", out, err)
		}
	})

	t.Run("doctor succeeds", func(t *testing.T) {
		cmd := exec.Command(binary, "doctor", "--dir", workspace)
		cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "OK: Workspace found") {
			t.Fatalf("doctor = %q, %v; want OK: Workspace found", out, err)
		}
	})

	t.Run("export succeeds", func(t *testing.T) {
		cmd := exec.Command(binary, "export", "--dir", workspace, "--format", "json")
		cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("export failed: %v\nstderr: %s", err, stderr.String())
		}
		var apps []map[string]any
		if err := json.Unmarshal(out, &apps); err != nil || len(apps) == 0 {
			t.Fatalf("export JSON = %q (%v), want non-empty JSON array", out, err)
		}
	})

	t.Run("browser mode serves the Desktop app", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		cmd := exec.CommandContext(ctx, binary, "--browser", "--no-open", "--dir", workspace)
		cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			interrupt(cmd)
			_ = cmd.Wait()
		}()

		line, err := bufio.NewReader(out).ReadString('\n')
		url, ok := strings.CutPrefix(strings.TrimSpace(line), "Rolecall is at ")
		if err != nil || !ok {
			t.Fatalf("serve did not print a launch URL: %q (%v)", line, err)
		}
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := (&http.Client{Jar: jar}).Do(req)
		if err != nil {
			t.Fatalf("could not reach browser mode server: %v", err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("browser mode returned HTTP %d", res.StatusCode)
		}
	})

	t.Run("default launch prints one-line no-window message and exits non-zero", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"no arguments", nil},
			{"with workspace dir", []string{"--dir", workspace}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				temp := t.TempDir()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()

				cmd := exec.CommandContext(ctx, binary, tc.args...)
				cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir(), "TMPDIR="+temp)
				var stdout, stderr bytes.Buffer
				cmd.Stdout = &stdout
				cmd.Stderr = &stderr

				err := cmd.Run()
				if err == nil {
					t.Fatalf("expected non-zero exit; stdout=%q stderr=%q", stdout.String(), stderr.String())
				}
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
					t.Fatalf("exit err = %v, want exit code 1; stderr=%q", err, stderr.String())
				}
				if stdout.Len() != 0 {
					t.Errorf("stdout = %q, want empty", stdout.String())
				}
				msg := stderr.String()
				if strings.Count(msg, "\n") != 1 {
					t.Errorf("stderr should be one line, got %q", msg)
				}
				for _, want := range []string{"no desktop window", "rolecall --browser"} {
					if !strings.Contains(msg, want) {
						t.Errorf("stderr = %q, want %q", msg, want)
					}
				}
				if left, readErr := os.ReadDir(temp); readErr != nil || len(left) != 0 {
					t.Errorf("TMPDIR not empty after nogui failure: %v (%v)", left, readErr)
				}
			})
		}
	})
}

func TestApproveEditorCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	binary := buildNoGUIRolecall(t)
	editor := "code   --wait\n\x1b\u202eend"
	run := func(terminal bool, answer string) (string, error) {
		cmd := exec.Command(binary, "approve-editor")
		if terminal {
			// util-linux script supplies a real pseudo-terminal in headless Linux tests.
			cmd = exec.Command("script", "-qec", `"$TEST_ROLECALL" approve-editor`, "/dev/null")
		}
		cmd.Env = append(os.Environ(), "TEST_ROLECALL="+binary, "HOME="+home, "USERPROFILE="+home, "VISUAL="+editor, "EDITOR=code --fallback")
		cmd.Stdin = strings.NewReader(answer + "\n")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(false, "yes"); err == nil || !strings.Contains(out, "terminal") || config.EditorApproved(config.Path(home), editor) {
		t.Fatal("accepted redirected input", out)
	}
	if runtime.GOOS != "linux" {
		return
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("pseudo-terminal unavailable")
	}
	if out, err := run(true, ""); err != nil || !strings.Contains(out, "$VISUAL") || !strings.Contains(out, `code\x20\x20\x20--wait\n\x1b\u202eend"`) || config.EditorApproved(config.Path(home), editor) {
		t.Fatal("unsafe prompt or default", out)
	}
	if out, err := run(true, "yes"); err != nil || !config.EditorApproved(config.Path(home), editor) || config.EditorApproved(config.Path(home), editor+"x") {
		t.Fatal("approval did not bind the exact Editor", out)
	}
	editor = ""
	if out, err := run(true, ""); err != nil || !strings.Contains(out, "$EDITOR") || !strings.Contains(out, "code --fallback") {
		t.Fatal("missing fallback source", out)
	}
	editor = "code " + strings.Repeat("x", 596)
	if out, err := run(true, "yes"); err == nil || !strings.Contains(out, "601 characters as Rolecall shows it. Use 600 or fewer") || config.EditorApproved(config.Path(home), editor) {
		t.Fatal("accepted long command", out)
	}
	if err := os.WriteFile(config.Path(home), []byte("editor = \"code --configured\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(true, "yes"); err != nil || !strings.Contains(out, "config.toml") || !config.EditorApproved(config.Path(home), "code --configured") {
		t.Fatal("missing configured source", out)
	}
	approval := filepath.Join(filepath.Dir(config.Path(home)), ".editor-approval")
	if err := os.Rename(approval, approval+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(approval, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := run(true, "yes"); err == nil || !strings.Contains(out, "Could not save the Editor approval in "+approval) ||
		!strings.Contains(out, "Rename that folder") || strings.Contains(out, "could not save Editor approval:") || strings.Contains(out, "Editor approved.") {
		t.Fatal("a failed approval should give one repair", out)
	}
}
