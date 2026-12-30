//go:build linux

package window

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// On WSL without wslview or xdg-open, Windows' explorer.exe opens links and folders, a
// folder by the path Windows knows it by.
func TestWSLOpensWithExplorerWhenNothingElseIsInstalled(t *testing.T) {
	folder := t.TempDir()
	for target, want := range map[string]string{
		"https://example.test/jobs?id=1&ref=a": "https://example.test/jobs?id=1&ref=a",
		folder:                                 `\\wsl$` + folder,
	} {
		bin := t.TempDir()
		opened := filepath.Join(bin, "opened")
		// explorer.exe exits 1 even when it succeeds.
		for name, script := range map[string]string{
			"explorer.exe": `printf '%s' "$1" > '` + opened + `.part'; mv '` + opened + `.part' '` + opened + `'; exit 1`,
			"wslpath":      `printf '%s' '\\wsl$'"$2"`,
			"mv":           `exec /bin/mv "$@"`,
		} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin)
		t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
		if err := openWithDesktop(target); err != nil {
			t.Fatalf("openWithDesktop(%q) = %v", target, err)
		}
		var got []byte
		for deadline := time.Now().Add(5 * time.Second); got == nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			got, _ = os.ReadFile(opened)
		}
		if string(got) != want {
			t.Errorf("explorer.exe was given %q, want %q", got, want)
		}
	}
}
