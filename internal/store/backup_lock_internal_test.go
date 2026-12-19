package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withBackupCopying runs during on each Backup, after the snapshot and before the copy.
func withBackupCopying(t *testing.T, during func()) {
	t.Helper()
	backupCopying = during
	t.Cleanup(func() { backupCopying = nil })
}

// A writer that starts once the database snapshot is taken does not wait for the file
// copy: the lock is free, so it succeeds at once, and the backup holds the record as the
// snapshot found it.
func TestAWriterProceedsWhileBackupCopiesFiles(t *testing.T) {
	s, folder := sqliteFern(t)
	other, err := OpenWorkspace(s.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	other.lock.wait = 200 * time.Millisecond
	var wrote error
	withBackupCopying(t, func() { wrote = other.Patch(folder, map[string]string{"title": "During backup"}) })
	dest := filepath.Join(t.TempDir(), "backup")
	if err = s.Backup(dest); err != nil {
		t.Fatal(err)
	}
	if wrote != nil {
		t.Fatalf("a write during the file copy: %v", wrote)
	}
	if got := title(t, s, folder); got != "During backup" {
		t.Errorf("live title = %q", got)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err = RestoreBackup(dest, restored); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWorkspace(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if got := title(t, r, filepath.Join(restored, "jobs/SWE/fern")); got != "Engineer" {
		t.Errorf("backed-up title = %q, want the snapshot's", got)
	}
}

// A managed file that changes after the snapshot fails the backup, even when it is
// stable by the time the copy reads it: the files must match the database. Nothing is
// left at the destination or beside it.
func TestAFileChangedAfterTheSnapshotFailsTheBackup(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, root string){
		"added": func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, "jobs/SWE/fern/notes.md"), []byte("new\n"), privateFileMode); err != nil {
				t.Fatal(err)
			}
		},
		"removed": func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, "jobs/SWE/fern/meta.yml")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := sqliteFern(t)
			withBackupCopying(t, func() { change(t, s.root) })
			parent := t.TempDir()
			err := s.Backup(filepath.Join(parent, "backup"))
			if err == nil || !strings.Contains(err.Error(), "Workspace files changed during backup") {
				t.Fatalf("backup = %v", err)
			}
			if left, _ := os.ReadDir(parent); len(left) != 0 {
				t.Errorf("left %v beside the destination", left)
			}
		})
	}
}
