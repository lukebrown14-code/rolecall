package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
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
			t.Errorf("%s: the refusal should name both lengths: %v", tc.name, err)
		}
	}
}

func TestApproveEditorSaysHowToRepairPermissions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix permissions")
	}
	for _, tc := range []struct {
		name                    string
		mode                    os.FileMode
		existing, missingFolder bool
	}{
		{"read-only folder", 0o500, true, false},
		{"locked folder", 0, true, false},
		{"no file to replace", 0o500, false, false},
		{"missing folder", 0o500, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := filepath.Join(t.TempDir(), "it's here")
			if err := os.Mkdir(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			folder := parent
			if tc.missingFolder {
				folder = filepath.Join(parent, "settings", "rolecall")
			}
			path, approval := filepath.Join(folder, "config.toml"), filepath.Join(folder, ".editor-approval")
			if tc.existing {
				if err := os.WriteFile(approval, []byte("old\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(parent, tc.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
			_, err := config.ApproveEditor(path, "code")
			repair := "chmod u+rwX '" + strings.ReplaceAll(parent, "'", `'\''`) + "'"
			if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), approval) || !strings.Contains(err.Error(), repair) {
				t.Fatalf("no repair for %s: %v", approval, err)
			}
			if config.EditorApproved(path, "code") {
				t.Fatal("approved without a saved approval")
			}
			if err := os.Chmod(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			if _, err := config.ApproveEditor(path, "code"); err != nil || !config.EditorApproved(path, "code") {
				t.Fatalf("the advice did not repair it: %v", err)
			}
		})
	}
}

// A new private file takes the old one's place, even if the old file was write-only.
func TestApproveEditorReplacesOldPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix permissions")
	}
	folder := t.TempDir()
	path, approval := filepath.Join(folder, "config.toml"), filepath.Join(folder, ".editor-approval")
	for _, mode := range []os.FileMode{0o200, 0o400} {
		if err := os.WriteFile(approval, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(approval, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := config.ApproveEditor(path, "code"); err != nil || !config.EditorApproved(path, "code") {
			t.Fatalf("replacing %o: %v", mode, err)
		}
		if info, err := os.Stat(approval); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("replacement is not private: %v, %v", info, err)
		}
	}
}

type writeOnlyKeeper struct{ testenv.Keeper }

func (*writeOnlyKeeper) NewFile(path string) (*os.File, error, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o200)
	return f, nil, err
}

func TestApproveEditorRefusesAnUnreadableNewApproval(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix permissions")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if _, err := config.ApproveEditor(path, "old"); err != nil {
		t.Fatal(err)
	}
	was := private.Windows
	private.Windows = &writeOnlyKeeper{}
	t.Cleanup(func() { private.Windows = was })
	_, err := config.ApproveEditor(path, "code")
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), ".editor-approval") ||
		!strings.Contains(err.Error(), "read back") || !strings.Contains(err.Error(), "read new files") {
		t.Fatalf("no explanation for an unreadable approval: %v", err)
	}
	if !config.EditorApproved(path, "old") || config.EditorApproved(path, "code") {
		t.Fatal("a refused approval replaced the last readable one")
	}
}
