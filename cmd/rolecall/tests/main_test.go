package main_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// A dashboard-era SHORTLIST.md is never read, so doctor names it and the migration.
func TestCLIDoctorWarnsAboutLegacyShortlist(t *testing.T) {
	binary := buildRolecall(t)
	workspace := filepath.Join(t.TempDir(), "ws")
	home := t.TempDir()
	if _, err := tracker.CreateWorkspace(home, workspace, tracker.CreateWorkspaceOptions{}); err != nil {
		t.Fatalf("CreateWorkspace failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "jobs", "SHORTLIST.md"), []byte("# Shortlist\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "doctor")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, _ := cmd.CombinedOutput()
	for _, want := range []string{"WARNING: jobs/SHORTLIST.md is from an older rolecall", "v0.9.0", "migrate.py", "--dry-run"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("doctor output missing %q:\n%s", want, out)
		}
	}
}

func TestCLI(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	cmd := exec.Command(binary, "--browser")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "GOCACHE="+filepath.Join(t.TempDir(), "cache"))
	out, err := cmd.CombinedOutput()
	if err == nil || string(out) != "No Workspace yet. Launch `rolecall` to create one, or set workspace in "+filepath.Join(home, ".config/rolecall/config.toml")+"\n" {
		t.Fatalf("%s %v", out, err)
	}
}

// Each writer migrates a complete legacy Workspace in its own temporary directory.
func legacyWorkspace(t *testing.T) string {
	t.Helper()
	ws := filepath.Join(t.TempDir(), "ws")
	if err := os.CopyFS(ws, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	return ws
}

// interrupt ends cmd as Ctrl+C does. Windows cannot send that to another program, so there cmd is
// killed: left alone, it would run until its test's time limit.
func interrupt(cmd *exec.Cmd) {
	if cmd.Process.Signal(os.Interrupt) != nil {
		_ = cmd.Process.Kill()
	}
}

// browserLimit is how long a test in browser mode may take. The first open writes a backup and an
// import, and waits for the disk after each part: a busy Windows runner has needed over 10 seconds.
const browserLimit = time.Minute

// browserRun is a Rolecall in browser mode, which the end of the test stops.
type browserRun struct {
	t       *testing.T
	ctx     context.Context
	cmd     *exec.Cmd
	stdin   io.Writer
	lines   *bufio.Scanner
	stderr  bytes.Buffer
	started time.Time
}

func startBrowser(t *testing.T, workspace string) *browserRun {
	t.Helper()
	binary := buildRolecall(t)
	ctx, cancel := context.WithTimeout(t.Context(), browserLimit)
	b := &browserRun{t: t, ctx: ctx, cmd: exec.CommandContext(ctx, binary, "--browser", "--no-open", "--dir", workspace)}
	b.cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	b.cmd.Stderr = &b.stderr
	stdin, inErr := b.cmd.StdinPipe()
	stdout, outErr := b.cmd.StdoutPipe()
	if err := errors.Join(inErr, outErr); err != nil {
		cancel()
		t.Fatal(err)
	}
	b.stdin, b.lines, b.started = stdin, bufio.NewScanner(stdout), time.Now()
	if err := b.cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		interrupt(b.cmd)
		_ = b.cmd.Wait()
		cancel()
	})
	return b
}

// line is the rest of the next line that starts with prefix. Without one it says why the program
// printed no more: it ran out of time, or it stopped by itself.
func (b *browserRun) line(prefix string) string {
	b.t.Helper()
	for b.lines.Scan() {
		if found, ok := strings.CutPrefix(strings.TrimSpace(b.lines.Text()), prefix); ok {
			return found
		}
	}
	took, why := time.Since(b.started).Round(time.Millisecond), "the program stopped by itself"
	if b.ctx.Err() != nil {
		why = "the test's time limit ended the program"
	}
	exit := b.cmd.Wait() // which also ends the writing to stderr
	b.t.Fatalf("no line starting %q after %v: %s (%v, reading: %v); stderr: %s", prefix, took, why, exit, b.lines.Err(), b.stderr.String())
	return ""
}

func TestCLIBrowserModeServesDesktop(t *testing.T) {
	workspace := legacyWorkspace(t)
	b := startBrowser(t, workspace)
	url := b.line("Rolecall is at ")
	if _, err := os.Stat(filepath.Join(workspace, "rolecall.sqlite")); err != nil {
		t.Fatalf("browser launch did not migrate Workspace: %v", err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(b.ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal("could not create the desktop request")
	}
	res, err := (&http.Client{Jar: jar}).Do(req)
	if err != nil {
		t.Fatal("could not reach the desktop server")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("desktop returned HTTP %d", res.StatusCode)
	}
}

// The printed link signs in once; Enter in the terminal prints a new one without a restart.
func TestCLIBrowserLinkWorksOnceAndEnterPrintsANewOne(t *testing.T) {
	b := startBrowser(t, legacyWorkspace(t))
	status := func(url string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(b.ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("could not reach the desktop server: %v", err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}

	printed := b.line("Rolecall is at ")
	if got := []int{status(printed), status(printed)}; got[0] != http.StatusOK || got[1] != http.StatusUnauthorized {
		t.Errorf("printed link: statuses %v, want 200 then 401", got)
	}
	if _, err := b.stdin.Write([]byte("\n")); err != nil {
		t.Fatal(err)
	}
	fresh := b.line("New sign-in link: ")
	if fresh == printed || status(fresh) != http.StatusOK {
		t.Errorf("Enter printed %q; want a new link that signs in", fresh)
	}
}

// Before first run there is no config file: doctor still runs its setup checks, then
// fails with the next step instead of stopping at the missing Workspace.
func TestCLIDoctorWithoutConfigRunsChecksAndPointsToDesktopLaunch(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	cmd := exec.Command(binary, "doctor")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Launch `rolecall` to create one") {
		t.Fatalf("doctor output = %q, err = %v; want a failure pointing to launching rolecall", out, err)
	}
	for _, check := range []string{"typst", "Plugin path", "Template in use"} {
		if !strings.Contains(string(out), check) {
			t.Errorf("doctor output missing %s: %q", check, out)
		}
	}
}

// A configured Workspace that is not on disk is reported on one line that names the config file.
func TestCLIMissingWorkspaceNamesConfigPath(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	config := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(home, "nowhere")
	if err := os.WriteFile(config, []byte("workspace = "+strconv.Quote(missing)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "--browser")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	if err == nil || strings.Count(string(out), "\n") != 1 || !strings.Contains(string(out), config) || !strings.Contains(string(out), missing) {
		t.Fatalf("want one line naming %s and %s, got %q %v", config, missing, out, err)
	}
}

func TestCLIMalformedConfigNamesPathWithoutValues(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	path := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("workspace = \"private-sentinel\"\neditor = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "--browser")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	message := string(out)
	for _, want := range []string{path, "line 2, column 11", "array is incomplete", "rolecall doctor", "rolecall --dir"} {
		if err == nil || !strings.Contains(message, want) || strings.Contains(message, "private-sentinel") {
			t.Fatalf("want safe error with %q, got %q %v", want, out, err)
		}
	}
	// doctor reports the same problem, then carries on with the other checks and fails.
	cmd = exec.Command(binary, "doctor")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err = cmd.CombinedOutput()
	message = string(out)
	for _, want := range []string{"PROBLEM: " + path, "line 2, column 11", "Editor", "config.toml is invalid"} {
		if err == nil || !strings.Contains(message, want) || strings.Contains(message, "private-sentinel") {
			t.Fatalf("doctor: want %q, got %q %v", want, out, err)
		}
	}
}

// doctor applies the Track name rules the app applies, so a tracks list the app refuses
// (one listed twice, a blank one) fails doctor too.
func TestCLIDoctorReportsTrackListTheAppRefuses(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	workspace := filepath.Join(t.TempDir(), "ws")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tracks := range []string{`["SWE","SWE"]`, `["SWE",""]`} {
		if err := os.WriteFile(filepath.Join(workspace, "workspace.json"), []byte(`{"tracks":`+tracks+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binary, "doctor", "--dir", workspace)
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "PROBLEM: "+filepath.Join(workspace, "workspace.json")) || !strings.Contains(string(out), "tracks:") {
			t.Fatalf("tracks %s: want a PROBLEM, got %q %v", tracks, out, err)
		}
	}
}

// follow_up_days outside 1-90 is clamped, and doctor says so.
func TestCLIDoctorWarnsAboutFollowUpDaysOutOfRange(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	path := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("follow_up_days = 500\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "doctor")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "WARNING: "+path+": follow_up_days = 500 is outside 1-90; using 90") {
		t.Fatalf("no range warning:\n%s", out)
	}
}

// The app opens with an invalid workspace.json (TestInvalidWorkspaceFileStillStarts), so
// doctor is where it fails: it names the file and the reason, and never a value.
func TestCLIDoctorReportsMalformedWorkspaceWithoutValues(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	config := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(home, "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("workspace = "+strconv.Quote(workspace)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workspaceConfig := filepath.Join(workspace, "workspace.json")
	if err := os.WriteFile(workspaceConfig, []byte(`{"tracks":"private-sentinel"`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "doctor")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	message := string(out)
	if err == nil || !strings.Contains(message, "PROBLEM: "+workspaceConfig) || !strings.Contains(message, "unexpected end of JSON input") || strings.Contains(message, "private-sentinel") {
		t.Fatalf("want safe error naming %s, got %q %v", workspaceConfig, out, err)
	}
}

func TestCLIDoctorUsesConfiguredWorkspaceAndIgnoresDownloads(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	workspace := filepath.Join(home, "private-workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(home, "Downloads")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "loose.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("workspace = "+strconv.Quote(workspace)+"\ndownloads = "+strconv.Quote(outside)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binary, "doctor")
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), outside) {
		t.Fatalf("doctor output = %q, err = %v", out, err)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if !strings.Contains(string(out), "Workspace permissions are private.") {
			t.Errorf("doctor output = %q", out)
		}
	})
}

func TestCLIDoctorDirWarnsButExitsSuccessfully(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	binary := buildRolecall(t)
	home := t.TempDir()
	workspace := filepath.Join(home, "selected")
	if err := os.Mkdir(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(home, ".config/rolecall/config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("workspace = \"/a/different/workspace\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(binary, "doctor", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), workspace+" (directory)") || !strings.Contains(string(out), "chmod 700 "+workspace) || !strings.Contains(string(out), "Template in use: Header Band (default)") || !strings.Contains(string(out), "#make-your-documents-yours") {
		t.Fatalf("doctor output = %q, err = %v", out, err)
	}
	for _, check := range []string{"typst", "pandoc", "Plugin path", "MCP server"} {
		if !strings.Contains(string(out), "WARNING: "+check) && !strings.Contains(string(out), "OK: "+check) {
			t.Errorf("doctor output missing %s result: %q", check, out)
		}
	}
}

func TestCLIDoctorRejectsWorkspaceThatCannotBeOpened(t *testing.T) {
	binary := buildRolecall(t)
	home := t.TempDir()
	workspaceFile := filepath.Join(home, "not-a-workspace")
	if err := os.WriteFile(workspaceFile, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "doctor", "--dir", workspaceFile)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "open Workspace") {
		t.Fatalf("doctor output = %q, err = %v; want Workspace open failure", out, err)
	}
	if !strings.Contains(string(out), "Plugin path") {
		t.Errorf("doctor stopped before its setup checks: %q", out)
	}
}

var cachedRolecall = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "rolecall-cli-testbin-*")
	if err != nil {
		return "", err
	}
	testenv.RegisterCleanup(func() { _ = os.RemoveAll(dir) })
	binary := filepath.Join(dir, testenv.Exe("rolecall"))
	args := append(append([]string{"build"}, testenv.BuildTagArgs()...), "-o", binary, "..")
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("build: %s %w", out, err)
	}
	return binary, nil
})

func buildRolecall(t *testing.T) string {
	t.Helper()
	binary, err := cachedRolecall()
	if err != nil {
		t.Fatal(err)
	}
	return binary
}

// `rolecall --version` reports the build version injected with ldflags.
func TestCLIVersionFlagReportsBuildVersion(t *testing.T) {
	binary := filepath.Join(t.TempDir(), testenv.Exe("rolecall"))
	args := append(append([]string{"build"}, testenv.BuildTagArgs()...), "-ldflags", "-X main.version=v9.9.9", "-o", binary, "..")
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil || string(out) != "rolecall v9.9.9\n" {
		t.Fatalf("--version output = %q, err = %v; want \"rolecall v9.9.9\\n\"", out, err)
	}
}

// A development build still reports a version, without a Workspace.
func TestCLIVersionFlagDefaultsWithoutInjectingLdflags(t *testing.T) {
	binary := buildRolecall(t)
	cmd := exec.Command(binary, "--version")
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "rolecall dev\n" {
		t.Fatalf("--version output = %q, err = %v; want \"rolecall dev\\n\"", out, err)
	}
}

// A Workspace copied with loose permissions is one summary line, not one per file; the
// Editor fallback and the documentation pointers are plain URLs; the exit status is 0.
func TestCLIDoctorCollapsesPermissionsAndWarnsOnViFallback(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	binary := buildRolecall(t)
	home := t.TempDir()
	workspace := filepath.Join(home, "ws")
	for _, d := range []string{"a", "b", "c"} {
		if err := os.MkdirAll(filepath.Join(workspace, "jobs", d), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workspace, "jobs", d, "f.md"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// doctor warns on the vi fallback only when vi is installed, so the test brings its own
	// stub vi and a PATH holding only that, whatever the machine has.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "vi"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "doctor", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "VISUAL=", "EDITOR=", "PATH="+bin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out)
	}
	text := string(out)
	if strings.Count(text, "permissions 0") != 0 || !strings.Contains(text, "chmod -R go-rwx "+workspace) {
		t.Errorf("permission warnings not collapsed:\n%s", text)
	}
	if strings.Contains(text, "OK: Editor") || !strings.Contains(text, "WARNING: Editor") || !strings.Contains(text, "vi fallback") {
		t.Errorf("Editor fallback not a warning:\n%s", text)
	}
	if strings.Contains(text, "README") || !strings.Contains(text, "https://github.com/lukebrown14-code/rolecall/blob/main/docs/harnesses.md") {
		t.Errorf("README pointers remain:\n%s", text)
	}
}

// doctor judges workspace.json by the Plugin's own rules, so a Workspace the Sweep
// refuses never reports OK.
func TestDoctorFailsWhatTheSweepRefuses(t *testing.T) {
	plugin, err := filepath.Abs(filepath.Join("..", "..", "..", "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(t.TempDir(), "ws")
	if err := os.CopyFS(workspace, os.DirFS(filepath.Join("..", "..", "..", "fixtures", "workspace"))); err != nil {
		t.Fatal(err)
	}
	settings := `{"tracks":["SWE"],"sources":[{"name":"jora","type":"manual","last_swept":"soon"}]}`
	if err := os.WriteFile(filepath.Join(workspace, "workspace.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(buildRolecall(t), "doctor", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir(), "ROLECALL_PLUGIN="+plugin)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("doctor passed:\n%s", out)
	}
	for _, want := range []string{"PROBLEM: ", "workspace.json", "last_swept must be a YYYY-MM-DD date", "need"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out)
		}
	}
}

func TestCLIFirstRunMakesTheWorkspacePrivateUnderALooseUmask(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	if !window.BuiltWithGUI() {
		t.Skip("nogui build refuses default window mode before first-run starter setup")
	}
	binary := buildRolecall(t)
	home := t.TempDir()
	workspace := filepath.Join(home, ".rolecall", "workspace")
	cmd := exec.Command("sh", "-c", `umask 022 && exec "$0"`, binary)
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME=")
	_, _, _ = launchUntil(t, cmd, exists(filepath.Join(home, ".config", "rolecall", "config.toml")))
	for path, want := range map[string]os.FileMode{"": 0o700, "rolecall.sqlite": 0o600, "profile": 0o700, "jobs": 0o700, "cv": 0o700} {
		info, err := os.Stat(filepath.Join(workspace, path))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", path, got, want)
		}
	}
}

// doctor --fix applies the fix doctor suggests, says how much it changed, and the
// next doctor finds nothing to warn about.
func TestCLIDoctorFixMakesTheWorkspacePrivate(t *testing.T) {
	testenv.NeedsPrivateFiles(t)
	binary := buildRolecall(t)
	workspace := filepath.Join(t.TempDir(), "ws")
	home := t.TempDir()
	if _, err := tracker.CreateWorkspace(home, workspace, tracker.CreateWorkspaceOptions{}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	loose := filepath.Join(workspace, "jobs", "copied")
	if err := os.Mkdir(loose, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loose, "resume.md"), []byte("fictional"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{loose, filepath.Join(loose, "resume.md")} {
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if out := run("doctor", "--fix"); !strings.Contains(out, "Made 2 files and folders private") || strings.Contains(out, "not private") {
		t.Errorf("doctor --fix output:\n%s", out)
	}
	if out := run("doctor"); !strings.Contains(out, "Workspace permissions are private.") {
		t.Errorf("doctor after --fix still warns:\n%s", out)
	}
}

// doctor --fix adds the lock file and .previous/ to a Workspace .gitignore made before
// starter Workspaces wrote them, keeps what the Owner wrote, and says so.
func TestCLIDoctorFixIgnoresTheLockAndKeptCopies(t *testing.T) {
	binary := buildRolecall(t)
	workspace := filepath.Join(t.TempDir(), "ws")
	home := t.TempDir()
	if _, err := tracker.CreateWorkspace(home, workspace, tracker.CreateWorkspaceOptions{}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	path := filepath.Join(workspace, ".gitignore")
	if err := os.WriteFile(path, []byte("*.swp\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if out := run("doctor", "--fix"); !strings.Contains(out, "FIXED: Added .rolecall-lock and .rolecall-update-use and .rolecall-update-id and .previous/ to the Workspace .gitignore.") {
		t.Errorf("doctor --fix output:\n%s", out)
	}
	if got, _ := os.ReadFile(path); string(got) != "*.swp\n.rolecall-lock\n.rolecall-update-use\n.rolecall-update-id\n.previous/\n" {
		t.Errorf(".gitignore = %q, want the Owner's line kept and two added", got)
	}
	if out := run("doctor", "--fix"); strings.Contains(out, ".gitignore") {
		t.Errorf("a second doctor --fix says it changed .gitignore:\n%s", out)
	}
}
