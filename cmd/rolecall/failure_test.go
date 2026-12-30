package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// writeConfig puts a config.toml under a fresh HOME and returns the HOME.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if body != "" {
		path := filepath.Join(home, ".config", "rolecall", "config.toml")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// Browser mode without a usable Workspace keeps the command's error, with the next step named.
func TestBrowserNamesTheNextStepWithoutAWorkspace(t *testing.T) {
	writeConfig(t, "")
	if err := browserCommand("", false, strings.NewReader(""), io.Discard, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "No Workspace yet") || !strings.Contains(err.Error(), "Launch `rolecall`") {
		t.Fatalf("err = %v, want the next step", err)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	if err := browserCommand(gone, false, strings.NewReader(""), io.Discard, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "--dir PATH") {
		t.Fatalf("err = %v, want the next step", err)
	}
}

func TestDoctorFailsForAMissingWorkspaceAndPassesForAnInitializedOne(t *testing.T) {
	home := writeConfig(t, "")
	if err := runDoctor(filepath.Join(t.TempDir(), "gone"), false); err == nil {
		t.Fatal("doctor should fail for a Workspace that does not exist")
	}
	workspace := filepath.Join(t.TempDir(), "ws")
	if _, err := tracker.CreateWorkspace(home, workspace, tracker.CreateWorkspaceOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := runDoctor(workspace, false); err != nil {
		t.Fatalf("doctor on a fresh Workspace: %v", err)
	}
}

// Browser mode on WSL without wslview or xdg-open opens the page with Windows' explorer.exe,
// which exits 1 even when it succeeds.
func TestOpenBrowserUsesExplorerOnWSL(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("WSL is Linux")
	}
	bin := t.TempDir()
	opened := filepath.Join(bin, "opened")
	for name, script := range map[string]string{
		"explorer.exe": `printf '%s' "$1" > '` + opened + `'; exit 1`,
		"wslpath":      `printf '%s' "windows:$2"`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	if err := openBrowser("/tmp/sign in.html"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(opened); err != nil || string(got) != "windows:/tmp/sign in.html" {
		t.Errorf("explorer.exe was given %q, %v", got, err)
	}
}
