package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

func TestWindowsDoesNotRunBatchFiles(t *testing.T) {
	local := t.TempDir()
	t.Setenv("PATH", local)
	t.Setenv("PATHEXT", ".CMD;.BAT")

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

func TestWindowsDoesNotSearchUnregisteredInstallerDirectories(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		filepath.Join(root, "scoop", "shims"),
		filepath.Join(root, "chocolatey", "bin"),
		filepath.Join(root, "Microsoft", "WinGet", "Links"),
		filepath.Join(root, "Pandoc"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "rolecall-test-unregistered.exe"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"ProgramData", "LOCALAPPDATA", "ProgramFiles", "USERPROFILE", "SCOOP", "SCOOP_GLOBAL", "ChocolateyInstall"} {
		t.Setenv(key, root)
	}
	t.Setenv("PATH", root)
	if path, err := process.LookPath("rolecall-test-unregistered"); err == nil {
		t.Fatalf("resolved planted program %q", path)
	}
}

func TestWindowsResolvesNativeEditorsBesideTheirLaunchers(t *testing.T) {
	for _, tc := range []struct{ command, relativeBin, exe string }{
		{"codium", "bin", "VSCodium.exe"},
		{"cursor", filepath.Join("resources", "app", "bin"), "Cursor.exe"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			base := t.TempDir()
			bin := filepath.Join(base, tc.relativeBin)
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(base, tc.exe)
			for _, path := range []string{want, filepath.Join(bin, tc.command+".cmd")} {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)
			t.Setenv("PATHEXT", ".CMD;.BAT")
			if got, err := process.LookPath(tc.command); !strings.EqualFold(got, want) || err != nil {
				t.Fatalf("editor = %q, %v, want %q", got, err, want)
			}
		})
	}
}
