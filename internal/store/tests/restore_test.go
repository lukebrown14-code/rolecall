package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const restartFolder = "jobs/SWE/fern"

// migratedRestore imports the restart fixture, edits it only in SQLite, backs it up and
// restores the backup to a new folder, which it returns.
func migratedRestore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Patch(filepath.Join(root, restartFolder), map[string]string{"title": "Edited after import"}); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	return restored
}

// refusesLostDatabase deletes the database and checks that neither a writer nor
// inspection falls back to the stale legacy files.
func refusesLostDatabase(t *testing.T, root string) {
	t.Helper()
	db := filepath.Join(root, "rolecall.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(db + suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("writer re-imported legacy files after losing the database")
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatalf("writer recreated the database: %v", err)
	}
	if s, err := store.Open(root); err == nil {
		_ = s.Close()
		t.Fatal("inspection read legacy files after losing the database")
	}
}

func TestRestoredWorkspaceRefusesToReimportAfterLosingItsDatabase(t *testing.T) {
	t.Parallel()
	restored := migratedRestore(t)
	// Inspect only: a writer open would mark the folder itself.
	s, err := store.Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil || len(apps) != 1 || apps[0].Title != "Edited after import" {
		t.Fatalf("restored the wrong records: %+v %v", apps, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	refusesLostDatabase(t, restored)
}

// A restore made before backups carried the recovery directory has a database but no
// marker. Its first writer open must mark it, so a later database loss is refused too.
func TestOlderRestoreIsMarkedOnOpen(t *testing.T) {
	t.Parallel()
	restored := migratedRestore(t)
	if err := os.RemoveAll(filepath.Join(restored, ".rolecall-original")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(restored)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	refusesLostDatabase(t, restored)
}
