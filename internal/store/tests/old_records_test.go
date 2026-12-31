package store_test

import (
	"errors"
	"os"
	"path/filepath"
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
	if got := s.ChangedOldRecords(); !slices.Equal(got, want) {
		t.Errorf("told of %q, want %q", got, want)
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
	if err := s.DismissOldRecords(); err != nil {
		t.Fatal(err)
	}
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

// Only what the Owner was told of is dismissed.
func TestAChangeAfterTheNoticeIsNotDismissedWithIt(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	addTo(t, root, oldProfile, "One\n")
	told(t, s, oldProfile)
	addTo(t, root, oldProfile, "Two\n")
	if err := s.DismissOldRecords(); err != nil {
		t.Fatal(err)
	}
	told(t, s, oldProfile)
}

func TestOldRecordsThatDidNotChangeAreNotNamed(t *testing.T) {
	root := filesWorkspace(t)
	s := openRecords(t, root)
	addTo(t, root, oldProfile, "One\n")
	told(t, s, oldProfile)
	if err := s.DismissOldRecords(); err != nil {
		t.Fatal(err)
	}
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
	if err := s.DismissOldRecords(); err != nil {
		t.Fatal(err)
	}
	closeRecords(t, s)
	told(t, openRecords(t, root))
}
