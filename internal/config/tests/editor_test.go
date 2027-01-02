package config_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

// The one limit is on the command as the Owner reads it, and a refusal says so.
func TestEditorLimitCountsTheCommandAsShown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, command string
		shown         int
	}{
		{"plain", "code " + strings.Repeat("x", 595), 600},
		{"plain, over", "code " + strings.Repeat("x", 596), 601},
		{"accents", "code " + strings.Repeat("é", 99), 599},
		{"accents, over", "code " + strings.Repeat("é", 100), 605},
		{"repeated spaces, over", "code" + strings.Repeat(" ", 150), 604},
	} {
		err := config.CheckEditor(tc.command)
		if (err != nil) != (tc.shown > 600) {
			t.Errorf("%s: %d characters shown: %v", tc.name, tc.shown, err)
		}
		if err != nil && (!strings.Contains(err.Error(), "600") || !strings.Contains(err.Error(), strconv.Itoa(tc.shown))) {
			t.Errorf("%s: the refusal names neither length: %v", tc.name, err)
		}
	}
}

// Whatever permission stops an approval, the advice given repairs it.
func TestApproveEditorSaysHowToRepairPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	for name, mode := range map[string]struct{ folder, file os.FileMode }{
		"read-only folder":   {0o500, 0o600},
		"read-only file":     {0o700, 0o400},
		"unreadable file":    {0o700, 0o200},
		"locked folder":      {0o000, 0o600},
		"no file to replace": {0o500, 0},
	} {
		t.Run(name, func(t *testing.T) {
			folder := filepath.Join(t.TempDir(), "it's here")
			path, approval := filepath.Join(folder, "config.toml"), filepath.Join(folder, ".editor-approval")
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			if mode.file != 0 {
				if err := os.WriteFile(approval, []byte("old\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(approval, mode.file); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(folder, mode.folder); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
			err := config.ApproveEditor(path, "code")
			if err == nil || !strings.Contains(err.Error(), approval) || !strings.Contains(err.Error(), "chmod u+rwX") {
				t.Fatalf("no repair for %s: %v", approval, err)
			}
			if config.EditorApproved(path, "code") {
				t.Fatal("approved without a saved approval")
			}
			if name == "unreadable file" {
				if err := os.Chmod(approval, 0o600); err != nil {
					t.Fatal(err)
				}
				if config.EditorApproved(path, "code") {
					t.Fatal("a refused approval counts once the file can be read")
				}
				if err := os.Chmod(approval, mode.file); err != nil {
					t.Fatal(err)
				}
			}
			// What the message says to run, on the folder and any file in it.
			for _, target := range []string{folder, approval} {
				if strings.Contains(err.Error(), "'"+strings.ReplaceAll(target, "'", `'\''`)+"'") {
					info, statErr := os.Stat(target)
					if statErr != nil {
						t.Fatal(statErr)
					}
					add := os.FileMode(0o600)
					if info.IsDir() {
						add = 0o700
					}
					if err := os.Chmod(target, info.Mode().Perm()|add); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := config.ApproveEditor(path, "code"); err != nil || !config.EditorApproved(path, "code") {
				t.Fatalf("the advice did not repair it: %v", err)
			}
		})
	}
}
