package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestSettingsArePrivateBeforeTheyHoldAnything(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := config.Path(home)
	if err := config.Patch(path, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Folders, filepath.Dir(path)) || len(k.Insides) != 0 {
		t.Errorf("folders %q, files %q: want the folder, and before config.toml is there", k.Folders, k.Insides)
	}
	if err := config.KeepPrivate(path); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Insides, path) {
		t.Errorf("config.toml is not among %q", k.Insides)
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
	if err := config.Patch(path, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if len(k.Files) != 2 || k.Files[0] != target || filepath.Dir(k.Files[1]) != filepath.Dir(target) {
		t.Errorf("files = %q, want the target and the new text beside it", k.Files)
	}
	if slices.Contains(k.Folders, filepath.Dir(target)) {
		t.Error("the dotfiles folder was changed")
	}
}
