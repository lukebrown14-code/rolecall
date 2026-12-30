package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestSettingsArePrivateBeforeTheyHoldAnything(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := config.Path(home)
	if _, err := config.Patch(path, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Folders, filepath.Dir(path)) || k.Folders[0] != filepath.Dir(path) {
		t.Errorf("folders %q, files %q: want the folder first", k.Folders, k.Insides)
	}
	own := filepath.Join(filepath.Dir(path), "notes.md")
	if err := os.WriteFile(own, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.KeepPrivate(path); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Insides, path) || slices.Contains(k.Insides, own) {
		t.Errorf("files %q, want config.toml and nothing of the Owner's", k.Insides)
	}
}

func TestSettingsAreSavedWhenTheyCannotBePrivate(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrNoPermissions})
	path := config.Path(t.TempDir())
	exposed, err := config.Patch(path, "compact_rows", true)
	if err != nil || !errors.Is(exposed, private.ErrNoPermissions) {
		t.Errorf("exposed %v, err %v", exposed, err)
	}
	if text, err := os.ReadFile(path); err != nil || string(text) != "compact_rows = true\n" {
		t.Errorf("saved %q, %v", text, err)
	}
}

// A config.toml that links to a file elsewhere has that file made private, not its folder.
func TestLinkedSettingsArePrivateWhereTheyAre(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, target := config.Path(home), filepath.Join(home, "dotfiles", "rolecall.toml")
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(target)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	if _, err := config.Patch(path, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if len(k.Files) != 3 || k.Files[0] != target || filepath.Dir(k.Files[1]) != filepath.Dir(target) || k.Files[2] != target {
		t.Errorf("files = %q, want the target, the new text beside it, and the target again", k.Files)
	}
	if slices.Contains(k.Folders, filepath.Dir(target)) {
		t.Error("the dotfiles folder was changed")
	}
}

// A settings folder that is a link leads to a folder of the Owner's own.
func TestALinkedSettingsFolderIsLeftAsItIs(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, dotfiles := config.Path(home), filepath.Join(home, "dotfiles")
	for _, dir := range []string{dotfiles, filepath.Dir(filepath.Dir(path))} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dotfiles, filepath.Dir(path)); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	if exposed, err := config.Patch(path, "compact_rows", true); err != nil || exposed != nil {
		t.Fatal(exposed, err)
	}
	if len(k.Folders) != 0 || !slices.Contains(k.Files, filepath.Join(dotfiles, "config.toml")) {
		t.Errorf("folders %q, files %q: want only config.toml", k.Folders, k.Files)
	}
}
