package screens

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUpdateCommandsPreserveTheInstall(t *testing.T) {
	t.Run("Mac app", func(t *testing.T) {
		home := t.TempDir()
		appDir := filepath.Join(home, "Owner's Applications")
		self := filepath.Join(appDir, "Rolecall.app", "Contents", "MacOS", "rolecall")
		if runtime.GOOS == "windows" {
			t.Skip("macOS install paths use POSIX separators")
		}
		command, _ := commandForInstall("darwin", self, home, "v1.2.0", false)
		for _, want := range []string{"ROLECALL_VARIANT=desktop", "ROLECALL_VERSION='v1.2.0'", `Owner'"'"'s Applications`, "/v1.2.0/scripts/install.sh"} {
			if !strings.Contains(command, want) {
				t.Errorf("Mac command must contain %q, got %q", want, command)
			}
		}
	})
	t.Run("MCP-only install in Browser mode", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Linux install paths use POSIX symlinks")
		}
		home := t.TempDir()
		prefix := filepath.Join(home, "custom prefix")
		self := filepath.Join(prefix, "share", "rolecall", "rolecall")
		if err := os.MkdirAll(filepath.Dir(self), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(self, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(self, filepath.Join(prefix, "bin", "rolecall")); err != nil {
			t.Fatal(err)
		}
		self, err := filepath.EvalSymlinks(self)
		if err != nil {
			t.Fatal(err)
		}
		command, _ := commandForInstall("linux", self, home, "v1.2.0", true)
		for _, want := range []string{"ROLECALL_VARIANT=nogui", "custom prefix'", "ROLECALL_VERSION='v1.2.0'"} {
			if !strings.Contains(command, want) {
				t.Errorf("Browser mode command must contain %q, got %q", want, command)
			}
		}
		command, _ = commandForInstall("linux", self, home, "v1.2.0", false)
		if !strings.HasPrefix(command, "xdg-open ") {
			t.Errorf("legacy Linux desktop command could switch package types: %q", command)
		}
	})
	t.Run("unknown installs", func(t *testing.T) {
		for system, opener := range map[string]string{"windows": "Start-Process", "darwin": "open", "linux": "xdg-open"} {
			command, instructions := commandForInstall(system, "", "", "v1.2.0", false)
			want := opener + " 'https://github.com/lukebrown14-code/rolecall/releases/tag/v1.2.0'"
			if command != want || !strings.Contains(instructions, "could not tell how this copy was installed") {
				t.Errorf("%s must open the release page and explain the unknown install, got %q and %q", system, command, instructions)
			}
		}
	})
}
