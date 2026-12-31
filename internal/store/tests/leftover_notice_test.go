package store_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// These say when the warning about leftover temporary folders comes back after "Got it" (#646).

const leftoverNote = "temporary copy from an earlier Rolecall"

func writeLeftover(t *testing.T, path string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("fictional"), 0o600)); err != nil {
		t.Fatal(err)
	}
}

// leftoverWorkspace has a folder beside it, one in it and a file in it that Rolecall leaves alone.
func leftoverWorkspace(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(restartDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	writeLeftover(t, filepath.Join(filepath.Dir(root), ".rolecall-copy-5", "profile", "resume.md"))
	writeLeftover(t, filepath.Join(filepath.Dir(root), ".rolecall-copy-5", "rolecall.sqlite"))
	writeLeftover(t, filepath.Join(root, ".rolecall-import-55", "desktop.ini"))
	writeLeftover(t, filepath.Join(root, ".meta-5", "a.txt"))
	return root
}

// shown is the warning about leftovers that a start shows, or "".
func shown(t *testing.T, root string) string {
	t.Helper()
	s := openNoted(t, root)
	note := withText(s.NewPrivacyNotes(), leftoverNote)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return note
}

func gotIt(t *testing.T, root string) {
	t.Helper()
	s := openNoted(t, root)
	if err := errors.Join(s.DismissPrivacyNotes(), s.Close()); err != nil {
		t.Fatal(err)
	}
}

func withText(notes []string, want string) string {
	for _, note := range notes {
		if strings.Contains(note, want) {
			return note
		}
	}
	return ""
}

func TestADismissedLeftoverWarningStaysAway(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := leftoverWorkspace(t)
	s := openNoted(t, root)
	if withText(s.NewPrivacyNotes(), leftoverNote) == "" {
		t.Fatal("no warning")
	}
	if err := s.DismissPrivacyNotes(); err != nil {
		t.Fatal(err)
	}
	if note := withText(s.PrivacyNotes(), leftoverNote); note != "" {
		t.Errorf("an AI client is still told: %s", note)
	}
	if withText(s.AllPrivacyNotes(), leftoverNote) == "" {
		t.Error("Settings no longer lists them")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s = openNoted(t, root)
		if note := withText(s.NewPrivacyNotes(), leftoverNote) + withText(s.PrivacyNotes(), leftoverNote); note != "" {
			t.Errorf("said again: %s", note)
		}
		if withText(s.AllPrivacyNotes(), leftoverNote) == "" {
			t.Error("Settings no longer lists them")
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// A dismissal in the app reaches an MCP server that is running already.
func TestAnOpenStoreSeesADismissalMadeElsewhere(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := leftoverWorkspace(t)
	client := openNoted(t, root)
	gotIt(t, root)
	if note := withText(client.PrivacyNotes(), leftoverNote); note != "" {
		t.Errorf("still said: %s", note)
	}
}

func TestAChangedLeftoverIsSaidAgain(t *testing.T) {
	const copyName = ".rolecall-copy-5"
	beside := func(root string, parts ...string) string {
		return filepath.Join(append([]string{filepath.Dir(root), copyName}, parts...)...)
	}
	for name, change := range map[string]func(t *testing.T, root string) error{
		"new folder beside": func(_ *testing.T, root string) error {
			return os.Mkdir(filepath.Join(filepath.Dir(root), ".rolecall-retiring-9"), 0o700)
		},
		"new folder inside": func(_ *testing.T, root string) error {
			return os.MkdirAll(filepath.Join(root, ".rolecall-import-9", "other"), 0o700)
		},
		"new file in it": func(_ *testing.T, root string) error { return os.WriteFile(beside(root, "new.md"), nil, 0o600) },
		"file removed":   func(_ *testing.T, root string) error { return os.Remove(beside(root, "rolecall.sqlite")) },
		"file rewritten": func(_ *testing.T, root string) error {
			return os.WriteFile(beside(root, "rolecall.sqlite"), []byte("fictional and longer"), 0o600)
		},
		"permissions changed": func(_ *testing.T, root string) error { return os.Chmod(beside(root, "rolecall.sqlite"), 0o400) },
		// The same names, sizes and times, in another folder.
		"replaced": func(t *testing.T, root string) error {
			other := filepath.Join(t.TempDir(), "other")
			err := os.CopyFS(other, os.DirFS(beside(root)))
			for _, part := range []string{"profile", "rolecall.sqlite", "."} {
				info, statErr := os.Lstat(beside(root, part))
				err = errors.Join(err, statErr)
				if err == nil {
					err = errors.Join(os.Chmod(filepath.Join(other, part), info.Mode().Perm()),
						os.Chtimes(filepath.Join(other, part), info.ModTime(), info.ModTime()))
				}
			}
			return errors.Join(err, os.Rename(beside(root), filepath.Join(t.TempDir(), "old")), os.Rename(other, beside(root)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			testenv.UseKeeper(t, &testenv.Keeper{})
			root := leftoverWorkspace(t)
			gotIt(t, root)
			if note := shown(t, root); note != "" {
				t.Fatalf("said again before any change: %s", note)
			}
			if err := change(t, root); err != nil {
				t.Fatal(err)
			}
			if shown(t, root) == "" {
				t.Error("not said again")
			}
			gotIt(t, root)
			if note := shown(t, root); note != "" {
				t.Errorf("said again after the second Got it: %s", note)
			}
		})
	}
}

// What a link leads to cannot be checked without following it, so it is always said.
func TestALeftoverThatIsALinkIsAlwaysSaid(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := leftoverWorkspace(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(filepath.Dir(root), ".rolecall-copy-9")); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	gotIt(t, root)
	if shown(t, root) == "" {
		t.Error("not said")
	}
}

func TestDismissingLeftoversHidesNoOtherWarning(t *testing.T) {
	root := leftoverWorkspace(t)
	testenv.UseKeeper(t, &testenv.Keeper{})
	gotIt(t, root)
	refused := filepath.Join(root, "rolecall.sqlite")
	testenv.UseKeeper(t, &testenv.Keeper{Refuse: func(path string) error {
		if path == refused {
			return private.ErrRules
		}
		return nil
	}})
	for range 2 {
		s := openNoted(t, root)
		oneNote(t, s.NewPrivacyNotes(), "could not make everything in this Workspace private")
		oneNote(t, s.PrivacyNotes(), "could not make everything in this Workspace private")
		if err := errors.Join(s.DismissPrivacyNotes(), s.Close()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAChoiceThatCannotBeSavedOrReadLeavesTheWarning(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := leftoverWorkspace(t)
	seen := filepath.Join(root, ".rolecall-privacy-seen.json")
	// A folder in its place can be neither written nor read.
	if err := os.Mkdir(seen, 0o700); err != nil {
		t.Fatal(err)
	}
	s := openNoted(t, root)
	if err := s.DismissPrivacyNotes(); err == nil {
		t.Error("saved")
	}
	if withText(s.NewPrivacyNotes(), leftoverNote) == "" {
		t.Error("hidden although not saved")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if shown(t, root) == "" {
		t.Error("not said")
	}
	if err := os.Remove(seen); err != nil {
		t.Fatal(err)
	}
	gotIt(t, root)
	if err := os.WriteFile(seen, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if shown(t, root) == "" {
		t.Error("not said with a broken file")
	}
}

// An MCP server that runs on, and the app itself, go by what is saved now.
func TestAChoiceThatCanNoLongerBeReadHidesNothing(t *testing.T) {
	for name, spoil := range map[string]func(path string) error{
		"removed": os.Remove,
		"damaged": func(path string) error { return os.WriteFile(path, []byte("{broken"), 0o600) },
		"another version": func(path string) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			changed := strings.Replace(string(data), `"version":1`, `"version":2`, 1)
			if changed == string(data) {
				return errors.New("no version in " + changed)
			}
			return os.WriteFile(path, []byte(changed), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			testenv.UseKeeper(t, &testenv.Keeper{})
			root := leftoverWorkspace(t)
			running := openNoted(t, root)
			if err := running.DismissPrivacyNotes(); err != nil {
				t.Fatal(err)
			}
			client := openNoted(t, root)
			if err := spoil(filepath.Join(root, ".rolecall-privacy-seen.json")); err != nil {
				t.Fatal(err)
			}
			for _, notes := range [][]string{running.NewPrivacyNotes(), running.PrivacyNotes(), client.NewPrivacyNotes(), client.PrivacyNotes()} {
				if withText(notes, leftoverNote) == "" {
					t.Errorf("hidden: %q", notes)
				}
			}
		})
	}
}

func TestAMovedWorkspaceSaysItAgain(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := leftoverWorkspace(t)
	gotIt(t, root)
	moved := root + "-moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if shown(t, moved) == "" {
		t.Error("not said")
	}
}

func TestAnUpdateBackupLeavesTheChoiceOut(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := leftoverWorkspace(t)
	gotIt(t, root)
	s := openNoted(t, root)
	if _, err := s.BackupForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}
	backups := slices.DeleteFunc(testenv.BackupsBeside(t, root), func(path string) bool { return !strings.Contains(path, "-update-") })
	if len(backups) != 1 {
		t.Fatalf("backups = %q", backups)
	}
	if err := filepath.WalkDir(backups[0], func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Name() == ".rolecall-privacy-seen.json" {
			t.Errorf("copied to %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsNamesEveryLeftover(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := restartDatabase(t)
	for i := range 25 {
		if err := os.Mkdir(filepath.Join(filepath.Dir(root), fmt.Sprintf(".rolecall-retiring-%d", 100+i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s := openNoted(t, root)
	short := withText(s.NewPrivacyNotes(), leftoverNote)
	for _, want := range []string{"and 5 more", "Settings, under Backup and export, lists them all"} {
		if !strings.Contains(short, want) {
			t.Errorf("warning lacks %q: %s", want, short)
		}
	}
	all := withText(s.AllPrivacyNotes(), leftoverNote)
	for i := range 25 {
		if name := fmt.Sprintf(".rolecall-retiring-%d", 100+i); !strings.Contains(all, name) {
			t.Errorf("Settings lacks %s: %s", name, all)
		}
	}
}
