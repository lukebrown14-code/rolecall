package store_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	oldProfile = "profile/master-profile.md"
	// newMeta is a record that v0.7.4 made after the import.
	newMeta = "jobs/SWE/later-example/meta.yml"
)

// filesWorkspace is a Workspace that v0.7.4 made.
func filesWorkspace(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/old-releases/v0.7.4")); err != nil {
		t.Fatal(err)
	}
	return root
}

func openRecords(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func closeRecords(t *testing.T, s *store.Store) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func addTo(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); errors.Join(err, f.Close()) != nil {
		t.Fatal(err)
	}
}

// told checks which old records the Owner is told of.
func told(t *testing.T, s *store.Store, want ...string) {
	t.Helper()
	var got []string
	for _, record := range s.ChangedOldRecords() {
		if record.Unread {
			record.Path += " unread"
		}
		got = append(got, record.Path)
	}
	if !slices.Equal(got, want) {
		t.Errorf("told of %q, want %q", got, want)
	}
}

func keysOf(records []store.OldRecord) (keys []string) {
	for _, record := range records {
		keys = append(keys, record.Key)
	}
	return keys
}

// dismiss dismisses all that the Owner is told of now.
func dismiss(t *testing.T, s *store.Store) {
	t.Helper()
	if err := s.DismissOldRecords(keysOf(s.ChangedOldRecords())); err != nil {
		t.Fatal(err)
	}
}

func TestTheOwnerIsToldOnceOfEachOldRecordThatChanges(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	told(t, s)
	// While it is open, and what only looks like a record or stays in use.
	addTo(t, root, oldProfile, "An older Rolecall's line\n")
	addTo(t, root, newMeta, "title: Later\n")
	addTo(t, root, "jobs/SWE/later-example/notes.md", "A note\n")
	addTo(t, root, "cv/General.md", "A CV\n")
	told(t, s, newMeta, oldProfile)
	closeRecords(t, s)

	s = openRecords(t, root) // still, until dismissed
	told(t, s, newMeta, oldProfile)
	dismiss(t, s)
	told(t, s)
	closeRecords(t, s)

	s = openRecords(t, root)
	told(t, s)
	addTo(t, root, oldProfile, "One more\n")
	told(t, s, oldProfile)
	if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(oldProfile))); err != nil || !strings.HasSuffix(string(data), "line\nOne more\n") {
		t.Errorf("the new text is not kept: %v", err)
	}
}

// Only what the notice showed is dismissed, though another page has been drawn since.
func TestAChangeThatTheNoticeDidNotShowIsNotDismissed(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	addTo(t, root, oldProfile, "One\n")
	addTo(t, root, "workspace.json", "\n")
	shown := keysOf(s.ChangedOldRecords())
	addTo(t, root, oldProfile, "Two\n")
	addTo(t, root, newMeta, "title: Later\n")
	told(t, s, newMeta, oldProfile, "workspace.json") // a partial refresh
	if err := s.DismissOldRecords(shown); err != nil {
		t.Fatal(err)
	}
	told(t, s, newMeta, oldProfile)
}

// Another imported file can have held the same text all along.
func TestAFileThatNowEqualsAnotherIsNamed(t *testing.T) {
	const other = "profile/projects.md"
	root := filesWorkspace(t)
	write := func(name string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	write(other)
	s := openRecords(t, root)
	told(t, s)
	write(oldProfile)
	told(t, s, oldProfile)
}

// A renamed Track, or a restore, moves a file and changes nothing in it.
func TestAMovedOldRecordIsNotNamedUntilItChanges(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	found, err := filepath.Glob(filepath.Join(root, "jobs", "*", "*", "meta.yml"))
	if err != nil || len(found) == 0 {
		t.Fatalf("no record: %v", err)
	}
	folder := filepath.Dir(found[0])
	if err := os.Rename(folder, folder+"-moved"); err != nil {
		t.Fatal(err)
	}
	told(t, s)
	name, err := filepath.Rel(root, filepath.Join(folder+"-moved", "meta.yml"))
	if err != nil {
		t.Fatal(err)
	}
	name = filepath.ToSlash(name)
	addTo(t, root, name, "# more\n")
	told(t, s, name)
}

func TestARecordThatCannotBeReadDoesNotHideTheOthers(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not stop this user from reading")
	}
	lock := func(t *testing.T, path string) (unlock func()) {
		t.Helper()
		info, err := os.Stat(path)
		if err == nil {
			err = os.Chmod(path, 0)
		}
		if err != nil {
			t.Fatal(err)
		}
		unlock = func() { _ = os.Chmod(path, info.Mode().Perm()) }
		t.Cleanup(unlock)
		return unlock
	}
	for name, unread := range map[string]string{"a file": "workspace.json", "a folder": "jobs/Platform"} {
		t.Run(name, func(t *testing.T) {
			root := filesWorkspace(t)
			s := openRecords(t, root)
			addTo(t, root, oldProfile, "One\n")
			path := filepath.Join(root, filepath.FromSlash(unread))
			if err := os.Chtimes(path, time.Now(), time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			unlock := lock(t, path)
			want := []string{oldProfile, unread + " unread"}
			slices.Sort(want)
			told(t, s, want...)
			dismiss(t, s)
			told(t, s)
			unlock()
			told(t, s)
			if name == "a file" {
				addTo(t, root, unread, "\n")
				told(t, s, unread)
			}
		})
	}
	t.Run("the import's copy", func(t *testing.T) {
		root := filesWorkspace(t)
		closeRecords(t, openRecords(t, root))
		addTo(t, root, oldProfile, "One\n")
		unlock := lock(t, filepath.Join(root, ".rolecall-original", "workspace.json"))
		s := openRecords(t, root)
		told(t, s, oldProfile, "workspace.json unread")
		unlock()
		told(t, s, oldProfile)
	})
	// What the Owner dismissed is the text that the file had, though nobody knows what it was before.
	t.Run("the import's copy, dismissed", func(t *testing.T) {
		root := filesWorkspace(t)
		closeRecords(t, openRecords(t, root))
		unlock := lock(t, filepath.Join(root, ".rolecall-original", "workspace.json"))
		s := openRecords(t, root)
		told(t, s, "workspace.json unread")
		dismiss(t, s)
		told(t, s)
		addTo(t, root, "workspace.json", "\n")
		told(t, s, "workspace.json unread")
		dismiss(t, s)
		told(t, s)
		addTo(t, root, "workspace.json", "\n\n")
		unlock()
		told(t, s, "workspace.json")
	})
}

func TestOldRecordsThatDidNotChangeAreNotNamed(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	addTo(t, root, oldProfile, "One\n")
	told(t, s, oldProfile)
	dismiss(t, s)
	backup, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
	if err := errors.Join(s.Backup(backup), store.RestoreBackup(backup, restored)); err != nil {
		t.Fatal(err)
	}
	closeRecords(t, s)
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.CopyFS(moved, os.DirFS(root)); err != nil { // with new file times
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	for _, name := range []string{oldProfile, "workspace.json"} {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(name)), later, later); err != nil {
			t.Fatal(err)
		}
	}
	// Git on Windows can change every line ending.
	path := filepath.Join(moved, "workspace.json")
	data, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "\n", "\r\n")), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"new file times": root, "a restored backup": restored, "a copy": moved} {
		t.Run(name, func(t *testing.T) { told(t, openRecords(t, dir)) })
	}
}

// Every release that imported records kept them, and none wrote the files again.
func TestTheRecordsOfOldReleasesAreNotNamed(t *testing.T) {
	for _, name := range []string{"old-releases/v0.7.4", "old-releases/v0.7.4-full", "old-releases/v0.8.0", "old-releases/v0.9.0", "old-releases/v0.10.1", "old-releases/v0.11.2-full", "old-releases/v0.12-full", "v0.11-workspace", "v0.12-workspace"} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.CopyFS(root, os.DirFS("../../../fixtures/"+name)); err != nil {
				t.Fatal(err)
			}
			s := openRecords(t, root)
			told(t, s)
			closeRecords(t, s)
			told(t, openRecords(t, root))
		})
	}
}

// A restore by an early release has the records and no copy of them.
func TestOldRecordsWithoutAnImportsCopyAreNamedOnceTheyChange(t *testing.T) {
	root := filesWorkspace(t)
	closeRecords(t, openRecords(t, root))
	original := filepath.Join(root, ".rolecall-original")
	if err := errors.Join(os.RemoveAll(original), os.Mkdir(original, 0o700)); err != nil {
		t.Fatal(err)
	}
	s := openRecords(t, root)
	told(t, s)
	closeRecords(t, s)
	addTo(t, root, oldProfile, "One\n")
	told(t, openRecords(t, root), oldProfile)
}

// v0.7.4 can write its files into a Workspace that never had any.
func TestOldRecordsThatAppearInANewWorkspaceAreNamed(t *testing.T) {
	root := t.TempDir()
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	s := openRecords(t, root)
	told(t, s)
	addTo(t, root, newMeta, "title: Later\n")
	told(t, s, newMeta)
	closeRecords(t, s)
	for range 2 {
		s = openRecords(t, root)
		told(t, s, newMeta)
		closeRecords(t, s)
	}
	s = openRecords(t, root)
	told(t, s, newMeta)
	dismiss(t, s)
	closeRecords(t, s)
	told(t, openRecords(t, root))
}

// These are records that an import of a whole Workspace reads, but not ones that make a folder a
// Workspace. So opening makes no .rolecall-original for them, and dismissing the notice must.
func TestANoticeIsDismissedInAWorkspaceThatNoImportMade(t *testing.T) {
	const original = ".rolecall-original"
	for _, name := range []string{"profile/projects.md", "profile/form-answers.yml", "jobs/roles.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := store.InitializeStarterWorkspace(root); err != nil {
				t.Fatal(err)
			}
			s := openRecords(t, root)
			addTo(t, root, name, "[]\n")
			told(t, s, name)
			if _, err := os.Lstat(filepath.Join(root, original)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%s is there before: %v", original, err)
			}
			dismiss(t, s)
			told(t, s)
			info, err := os.Stat(filepath.Join(root, original))
			if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
				t.Errorf("%s: %v, %v", original, info, err)
			}
			backup, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
			if err := errors.Join(s.Backup(backup), store.RestoreBackup(backup, restored)); err != nil {
				t.Fatal(err)
			}
			closeRecords(t, s)
			for _, dir := range []string{root, restored} {
				s := openRecords(t, dir)
				told(t, s)
				closeRecords(t, s)
			}

			// Without its database it is the folder that it was without a dismissal.
			if err := os.Rename(filepath.Join(root, "rolecall.sqlite"), filepath.Join(t.TempDir(), "moved")); err != nil {
				t.Fatal(err)
			}
			looks := func() string {
				_, opened := store.Open(root)
				_, whole := store.OpenWorkspace(root)
				if whole == nil {
					t.Fatal("a Workspace without its database was opened")
				}
				return fmt.Sprint(opened, "; ", whole)
			}
			with := looks()
			if err := os.Rename(filepath.Join(root, original), filepath.Join(t.TempDir(), original)); err != nil {
				t.Fatal(err)
			}
			if without := looks(); with != without {
				t.Errorf("with the folder: %s\nwithout it: %s", with, without)
			}
		})
	}
}

func TestWhatTheOwnerDismissedTravelsWithABackup(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	addTo(t, root, oldProfile, "An older Rolecall's line\n")
	told(t, s, oldProfile)
	dismiss(t, s)
	first := s.FirstOpenBackup()
	if first.Backup == "" || first.Seen {
		t.Fatalf("FirstOpenBackup = %+v", first)
	}
	backup, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
	if err := errors.Join(s.DismissFirstOpenBackup(), s.Backup(backup), store.RestoreBackup(backup, restored)); err != nil {
		t.Fatal(err)
	}
	s = openRecords(t, restored)
	told(t, s)
	if again := s.FirstOpenBackup(); again.Backup != first.Backup || !again.Seen {
		t.Errorf("FirstOpenBackup in the restored copy = %+v, want it dismissed", again)
	}
}
