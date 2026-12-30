package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

func TestWindowsToolsFindEXEWithAStalePath(t *testing.T) {
	local := filepath.Join(t.TempDir(), "Local Apps")
	links := filepath.Join(local, "Microsoft", "WinGet", "Links")
	if err := os.MkdirAll(links, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(links, "typst.exe"), filepath.Join(local, "typst.cmd")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("PATH", local)
	t.Setenv("PATHEXT", ".CMD;.BAT")

	if _, err := process.LookPath("typst"); err != nil {
		t.Fatal("typst.exe in WinGet Links was missed")
	}
	if _, err := process.LookPath(filepath.Join(local, "typst.cmd")); err == nil {
		t.Fatal("a batch script was treated as an executable")
	}
	for _, ext := range []string{".cmd", ".bat"} {
		path := filepath.Join(local, "editor"+ext)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		got := process.Capture(t.Context(), time.Second, process.Job{Name: path})
		if got.Err == nil || !strings.Contains(got.Err.Error(), ".exe") {
			t.Fatalf("batch script launch: %v, want an error asking for an .exe", got.Err)
		}
	}
}
