package testenv

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

var (
	importedMu sync.Mutex
	imported   = map[string]func() (string, error){}
)

// ImportedFixture is SQLiteFixture for a test that opens the Workspace with
// store.OpenWorkspace and changes nothing before it does. The import runs once for each
// src in a test binary; every test gets its own copy of the result, so what it writes is its
// own. A test that edits files first, to be imported, uses SQLiteFixture. A package that
// calls this needs a TestMain that calls Main, so the shared import is removed at the end.
func ImportedFixture(t testing.TB, src string) string {
	t.Helper()
	root := t.TempDir()
	PrepareImportedFixture(t, root, src)
	return root
}

// PrepareImportedFixture is ImportedFixture with the copy made at root.
func PrepareImportedFixture(t testing.TB, root, src string) {
	t.Helper()
	importedMu.Lock()
	once, ok := imported[src]
	if !ok {
		once = sync.OnceValues(func() (string, error) { return importFixture(src) })
		imported[src] = once
	}
	importedMu.Unlock()
	template, err := once()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(root, os.DirFS(template)); err != nil {
		t.Fatal(err)
	}
}

func importFixture(src string) (string, error) {
	dir, err := os.MkdirTemp("", "rolecall-imported-fixture-*")
	if err != nil {
		return "", err
	}
	RegisterCleanup(func() { _ = os.RemoveAll(dir) })
	if err := PrepareSQLiteFixture(dir, src); err != nil {
		return "", err
	}
	s, err := store.OpenWorkspace(dir)
	if err != nil {
		return "", err
	}
	// The copies start with the notice about the import's backup read, and the backup,
	// which is saved beside dir, goes with it.
	backup := s.FirstOpenBackup().Backup
	RegisterCleanup(func() { _ = os.RemoveAll(backup) })
	if err := errors.Join(s.DismissFirstOpenBackup(), s.Close()); err != nil {
		return "", err
	}
	// The lock file is left by the import, and is not part of what a test starts from.
	if err := os.Remove(filepath.Join(dir, ".rolecall-lock")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return dir, nil
}
