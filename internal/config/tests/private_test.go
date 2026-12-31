package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	left := filepath.Join(filepath.Dir(path), ".config-123") // by a save that a crash stopped
	if err := errors.Join(os.WriteFile(own, nil, 0o600), os.WriteFile(left, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := config.KeepPrivate(path); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Insides, path) || !slices.Contains(k.Insides, left) || slices.Contains(k.Insides, own) {
		t.Errorf("files %q, want config.toml and nothing of the Owner's", k.Insides)
	}
}

// What a crash left cannot stop config.toml itself from being made private.
func TestSettingsArePrivateWhenWhatWasLeftCannotBe(t *testing.T) {
	path := config.Path(t.TempDir())
	left := filepath.Join(filepath.Dir(path), ".config-123")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600), os.WriteFile(left, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{Refuse: func(path string) error {
		if filepath.Base(path) == ".config-123" {
			return private.ErrRules
		}
		return nil
	}})
	if err := config.KeepPrivate(path); !errors.Is(err, private.ErrRules) {
		t.Errorf("err = %v", err)
	}
	if !slices.Equal(k.Insides, []string{path, left}) {
		t.Errorf("files %q, want config.toml first", k.Insides)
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
	if !slices.Equal(k.Files, []string{target, target}) || len(k.NewFiles) != 1 || filepath.Dir(k.NewFiles[0]) != filepath.Dir(target) {
		t.Errorf("files %q, made %q: want the target, the new text beside it, and the target again", k.Files, k.NewFiles)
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
	// The first save has no config.toml to follow, and others may read the folder.
	if len(k.NewFiles) != 1 || filepath.Dir(k.NewFiles[0]) != filepath.Dir(path) {
		t.Errorf("made private from the start: %q, want the temporary file", k.NewFiles)
	}
}

// A later success does not hide that the settings were open to others while they were written.
func TestSettingsThatWereOpenForAMomentAreSaid(t *testing.T) {
	refused := &os.PathError{Op: "open", Path: "x", Err: errors.New("Access is denied.")}
	testenv.UseKeeper(t, &testenv.Keeper{NewErr: refused})
	path := config.Path(t.TempDir())
	exposed, err := config.Patch(path, "compact_rows", true)
	var moment private.Moment
	if err != nil || !errors.As(exposed, &moment) || !errors.Is(exposed, refused) {
		t.Fatalf("exposed %v, err %v", exposed, err)
	}
	note := private.Note("Rolecall's settings folder", exposed)
	if !strings.Contains(note, "for a moment. It is private now. The reason: Access is denied.") {
		t.Errorf("note = %q", note)
	}
	if text, err := os.ReadFile(path); err != nil || string(text) != "compact_rows = true\n" {
		t.Errorf("saved %q, %v", text, err)
	}
}

// The update files beside config.toml are made as it is, also when they come first.
func TestUpdateFilesArePrivateFromTheStart(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	settings := config.Path(t.TempDir())
	dir := filepath.Dir(settings)
	if !config.ClaimUpdateNotice(settings, "v1.0.0") || config.ClaimUpdateNotice(settings, "v1.0.0") {
		t.Error("the receipt was not made once")
	}
	if err := config.SaveUpdateOffer(settings, []byte("[]")); err != nil {
		t.Fatal(err)
	}
	// It also asks for those that are there already.
	made := func(paths []string) []string { return slices.Compact(slices.Sorted(slices.Values(paths))) }
	notices := filepath.Join(dir, "update-notices")
	if want := []string{dir, notices}; !slices.Equal(made(k.NewFolders), want) {
		t.Errorf("folders made private = %q, want %q", k.NewFolders, want)
	}
	files := made(k.NewFiles)
	if len(files) != 2 || filepath.Dir(files[0]) != dir || files[1] != filepath.Join(notices, "v1.0.0") {
		t.Errorf("files made private = %q, want the offer's temporary file and the receipt", files)
	}
}

func TestUpdateNoticeClaimedLooksWithoutCreatingAReceipt(t *testing.T) {
	settings := config.Path(t.TempDir())
	notices := filepath.Join(filepath.Dir(settings), "update-notices")
	if config.UpdateNoticeClaimed(settings, "available-v1.2.0") {
		t.Fatal("an absent receipt was reported as claimed")
	}
	if _, err := os.Stat(notices); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("checking an absent receipt created or exposed the folder: %v", err)
	}
	if !config.ClaimUpdateNotice(settings, "available-v1.2.0") || !config.UpdateNoticeClaimed(settings, "available-v1.2.0") {
		t.Fatal("a claimed receipt was not found")
	}
	for _, receipt := range []string{"", "../v1.2.0", "."} {
		if config.UpdateNoticeClaimed(settings, receipt) {
			t.Errorf("invalid receipt %q was reported as claimed", receipt)
		}
	}
}
