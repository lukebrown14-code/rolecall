//go:build linux

package desktop_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop"
)

func TestFileURIFormatting(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"plain file", "/tmp/downloads/resume.pdf", "file:///tmp/downloads/resume.pdf"},
		{"spaces and hash", "/tmp/My Downloads/Sam #1.pdf", "file:///tmp/My%20Downloads/Sam%20%231.pdf"},
		{"unicode", "/tmp/Sam résumé.pdf", "file:///tmp/Sam%20r%C3%A9sum%C3%A9.pdf"},
		{"question and percent", "/tmp/100%25?a.pdf", "file:///tmp/100%2525%3Fa.pdf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := desktop.FileURI(tc.path)
			if err != nil {
				t.Fatalf("FileURI(%q) error = %v", tc.path, err)
			}
			if got != tc.want {
				t.Errorf("FileURI(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
	if _, err := desktop.FileURI("   "); !errors.Is(err, desktop.ErrNoRevealPaths) {
		t.Errorf("FileURI blank error = %v, want ErrNoRevealPaths", err)
	}
}

func TestShowItemsArgsEscapesQuotes(t *testing.T) {
	args := desktop.ShowItemsArgs([]string{
		"file:///tmp/O'Brien.pdf",
		"file:///tmp/second.pdf",
	})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--session",
		"--dest org.freedesktop.FileManager1",
		"--object-path /org/freedesktop/FileManager1",
		"--method org.freedesktop.FileManager1.ShowItems",
		`['file:///tmp/O\'Brien.pdf', 'file:///tmp/second.pdf']`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("ShowItemsArgs = %q, missing %q", joined, want)
		}
	}
	if args[len(args)-1] != "" {
		t.Errorf("startup-id arg = %q, want empty string", args[len(args)-1])
	}
}

func TestRevealFolder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "resume.pdf")
	if err := os.WriteFile(file, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotFile, err := desktop.RevealFolder(file)
	if err != nil || gotFile != dir {
		t.Errorf("RevealFolder(file) = (%q, %v), want (%q, nil)", gotFile, err, dir)
	}
	gotDir, err := desktop.RevealFolder(dir)
	if err != nil || gotDir != dir {
		t.Errorf("RevealFolder(dir) = (%q, %v), want (%q, nil)", gotDir, err, dir)
	}
}

func writeFakeExecutable(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitForFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
	return ""
}

func TestRevealPathsUsesDBusShowItemsWhenAvailable(t *testing.T) {
	binDir := t.TempDir()
	logDir := t.TempDir()
	gdbusLog := filepath.Join(logDir, "gdbus.log")
	xdgLog := filepath.Join(logDir, "xdg.log")

	writeFakeExecutable(t, binDir, "gdbus", `printf '%s\n' "$@" > `+gdbusLog)
	writeFakeExecutable(t, binDir, "xdg-open", `printf '%s\n' "$@" > `+xdgLog)
	t.Setenv("PATH", binDir)

	dlDir := t.TempDir()
	first := filepath.Join(dlDir, "Sam Resume.pdf")
	second := filepath.Join(dlDir, "Cover Letter.pdf")
	os.WriteFile(first, []byte("a"), 0o600)
	os.WriteFile(second, []byte("b"), 0o600)

	if err := desktop.RevealPaths(first, second); err != nil {
		t.Fatalf("RevealPaths error = %v", err)
	}
	got, err := os.ReadFile(gdbusLog)
	if err != nil {
		t.Fatalf("gdbus was not invoked: %v", err)
	}
	text := string(got)
	wantFirst, _ := desktop.FileURI(first)
	wantSecond, _ := desktop.FileURI(second)
	if !strings.Contains(text, "org.freedesktop.FileManager1.ShowItems") ||
		!strings.Contains(text, wantFirst) ||
		!strings.Contains(text, wantSecond) {
		t.Errorf("gdbus args = %q", text)
	}
	if _, err := os.Stat(xdgLog); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("xdg-open should not have been called when gdbus succeeded")
	}
}

func TestRevealPathsFallsBackToOpeningFolderWhenDBusFails(t *testing.T) {
	binDir := t.TempDir()
	logDir := t.TempDir()
	xdgLog := filepath.Join(logDir, "xdg.log")

	writeFakeExecutable(t, binDir, "gdbus", `exit 1`)
	writeFakeExecutable(t, binDir, "xdg-open", `printf '%s\n' "$@" > `+xdgLog)
	t.Setenv("PATH", binDir)

	dlDir := t.TempDir()
	file := filepath.Join(dlDir, "Sam Resume.pdf")
	os.WriteFile(file, []byte("a"), 0o600)

	if err := desktop.RevealPaths(file); err != nil {
		t.Fatalf("RevealPaths fallback error = %v", err)
	}
	got := strings.TrimSpace(waitForFile(t, xdgLog))
	if got != dlDir {
		t.Errorf("xdg-open target = %q, want %q", got, dlDir)
	}
}

func TestRevealPathsFallsBackWhenGdbusMissing(t *testing.T) {
	binDir := t.TempDir()
	logDir := t.TempDir()
	xdgLog := filepath.Join(logDir, "xdg.log")

	writeFakeExecutable(t, binDir, "xdg-open", `printf '%s\n' "$@" > `+xdgLog)
	t.Setenv("PATH", binDir)

	dlDir := t.TempDir()
	file := filepath.Join(dlDir, "Sam Resume.pdf")
	os.WriteFile(file, []byte("a"), 0o600)

	if err := desktop.RevealPaths(file); err != nil {
		t.Fatalf("RevealPaths without gdbus error = %v", err)
	}
	got := strings.TrimSpace(waitForFile(t, xdgLog))
	if got != dlDir {
		t.Errorf("xdg-open target = %q, want %q", got, dlDir)
	}
}

func TestRevealPathsRejectsEmptyAndMissingOpeners(t *testing.T) {
	if err := desktop.RevealPaths(); !errors.Is(err, desktop.ErrNoRevealPaths) {
		t.Errorf("RevealPaths() = %v, want ErrNoRevealPaths", err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := desktop.RevealPaths(filepath.Join(t.TempDir(), "a.pdf")); err == nil {
		t.Error("RevealPaths with neither gdbus nor xdg-open succeeded, want error")
	}
}
