package store_test

import (
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// What an edit replaced travels with a backup: Backup verifies each kept version's
// snapshot, and the restored Workspace still lists what was there.
func TestApplicationChangesSurviveABackup(t *testing.T) {
	t.Parallel()
	root := restartDatabase(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	folder, was := apps[0].Folder, apps[0].Title
	if _, err = s.EditApplication(folder, store.ApplicationEdit{Fields: map[string]string{"title": "Corrected"}}, "test"); err != nil {
		t.Fatal(err)
	}
	_, revision, err := s.EditNotes(folder, []byte("First.\n"), "", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.EditNotes(folder, []byte("Second.\n"), revision, "test"); err != nil {
		t.Fatal(err)
	}
	backup, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
	if err = s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	r, err := store.OpenWorkspace(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	rel, err := filepath.Rel(root, folder)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := r.ApplicationChanges(filepath.Join(restored, rel))
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || string(changes[0].Notes) != "First.\n" || changes[1].Replaced == nil || changes[1].Replaced.Fields["title"] != was {
		t.Errorf("changes = %+v, want the notes' first text and the old title", changes)
	}
}
