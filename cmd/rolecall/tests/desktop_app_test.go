package main_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// installedWithApp is a folder as a package installs it: Rolecall beside a stand-in for the
// Desktop app, which is a shell script.
func installedWithApp(t *testing.T, script string) (rolecall string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for the Desktop app is a shell script")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(buildNoGUIRolecall(t))
	if err != nil {
		t.Fatal(err)
	}
	rolecall = filepath.Join(dir, "rolecall")
	if err := os.WriteFile(rolecall, binary, 0o755); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "rolecall-desktop")
	if err := os.WriteFile(app, []byte("#!/bin/sh\ncd \"$(dirname \"$0\")\"\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return rolecall
}

// runInstalled runs rolecall in a home of its own, which it must leave empty.
func runInstalled(t *testing.T, rolecall string, args ...string) (output string, status int) {
	t.Helper()
	home := t.TempDir()
	cmd := exec.Command(rolecall, args...)
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "XDG_CONFIG_HOME=")
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Errorf("Rolecall itself wrote in the Owner's home: %v %v", entries, err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// `rolecall` opens the Desktop app installed beside it, through a link on PATH too, and ends
// with its status.
func TestRolecallOpensTheDesktopAppBesideIt(t *testing.T) {
	rolecall := installedWithApp(t, `echo "opened $*"; exit 3`)
	link := filepath.Join(t.TempDir(), "rolecall")
	if err := os.Symlink(rolecall, link); err != nil {
		t.Fatal(err)
	}
	for _, program := range []string{rolecall, link} {
		out, status := runInstalled(t, program)
		if out != "opened \n" || status != 3 {
			t.Errorf("%s = %q, status %d; want the app's words and status 3", program, out, status)
		}
	}
}

func TestRolecallPassesTheWorkspaceFolderToTheDesktopApp(t *testing.T) {
	rolecall := installedWithApp(t, `for arg; do echo "[$arg]"; done`)
	dir := filepath.Join(t.TempDir(), `Workspace café "quoted"`)
	out, status := runInstalled(t, rolecall, "--dir", dir)
	if want := "[--rolecall-dir=" + dir + "]\n"; out != want || status != 0 {
		t.Errorf("got %q, status %d; want %q", out, status, want)
	}
}

// A shell leaves a quoted ~ for Rolecall to read, as it does in config.toml.
func TestRolecallReadsAHomeFolderInTheWorkspaceName(t *testing.T) {
	rolecall := installedWithApp(t, `echo "$HOME"; echo "$1"`)
	out, status := runInstalled(t, rolecall, "--dir", "~/Workspace")
	home, arg, _ := strings.Cut(out, "\n")
	if want := "--rolecall-dir=" + filepath.Join(home, "Workspace") + "\n"; arg != want || status != 0 {
		t.Errorf("got %q, status %d; want %q", arg, status, want)
	}
}

func TestOtherCommandsDoNotOpenTheDesktopApp(t *testing.T) {
	rolecall := installedWithApp(t, `echo OPENED`)
	workspace := legacyWorkspace(t)
	for _, args := range [][]string{
		{"--version"},
		{"mcp", "--dir", workspace},
		{"doctor", "--dir", workspace},
		{"export", "--dir", workspace},
	} {
		out, _ := runInstalled(t, rolecall, args...)
		if strings.Contains(out, "OPENED") {
			t.Errorf("rolecall %v opened the Desktop app", args)
		}
	}
}

// An app that started `rolecall` again, and not `rolecall desktop-pipe`, would never stop.
func TestTheDesktopAppCannotOpenItselfInALoop(t *testing.T) {
	rolecall := installedWithApp(t, `echo opened; exec ./rolecall`)
	out, status := runInstalled(t, rolecall)
	if strings.Count(out, "opened") != 1 || status != 1 || !strings.Contains(out, "Install Rolecall again") {
		t.Errorf("got %q, status %d; want one opening, then why it stopped", out, status)
	}
}

func TestAStopRequestReachesTheDesktopApp(t *testing.T) {
	rolecall := installedWithApp(t, "trap 'echo stopped; exit 0' TERM\necho ready\nwhile :; do sleep 0.05; done")
	cmd := exec.Command(rolecall)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	lines := bufio.NewScanner(stdout)
	if !lines.Scan() || lines.Text() != "ready" {
		t.Fatalf("the app did not start: %q", lines.Text())
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if !lines.Scan() || lines.Text() != "stopped" {
		t.Fatalf("the app was not asked to stop: %q", lines.Text())
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutTheDesktopAppRolecallSaysWhereItLooked(t *testing.T) {
	rolecall := installedWithApp(t, "")
	app := filepath.Join(filepath.Dir(rolecall), "rolecall-desktop")
	if err := os.Remove(app); err != nil {
		t.Fatal(err)
	}
	out, status := runInstalled(t, rolecall)
	if status != 1 || !strings.Contains(out, "rolecall --browser") || !strings.Contains(out, app) {
		t.Errorf("got %q, status %d", out, status)
	}
}
