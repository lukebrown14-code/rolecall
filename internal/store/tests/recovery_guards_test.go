package store_test

import (
	"crypto/sha256"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The ADR-0016 recovery rules: each refuses a damaged or wrong folder before any write.

// tree is every file under root with its digest, so a test can show nothing was written.
func tree(t *testing.T, root string) map[string][sha256.Size]byte {
	t.Helper()
	files := map[string][sha256.Size]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		files[rel] = sha256.Sum256(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sameTree(t *testing.T, before, after map[string][sha256.Size]byte) {
	t.Helper()
	for path, sum := range after {
		if was, ok := before[path]; !ok || was != sum {
			t.Errorf("%s was written", path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			t.Errorf("%s was removed", path)
		}
	}
}

// A database a newer Rolecall stamped is refused by both a writer and inspection, and
// left as it was.
func TestNewerDatabaseVersionIsRefused(t *testing.T) {
	t.Parallel()
	root := restartDatabase(t, "PRAGMA user_version=99")
	before := tree(t, root)
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("a writer opened a database of version 99")
	} else if !strings.Contains(err.Error(), "version 99") {
		t.Errorf("writer message = %v", err)
	}
	if s, err := store.Open(root); err == nil {
		_ = s.Close()
		t.Fatal("inspection opened a database of version 99")
	} else if !strings.Contains(err.Error(), "version 99") {
		t.Errorf("inspection message = %v", err)
	}
	sameTree(t, before, tree(t, root))
}

// A folder Backup wrote is sealed: opening it as a live Workspace is refused with the
// restore advice and writes nothing, not even the lock.
func TestBackupFolderIsNotALiveWorkspace(t *testing.T) {
	t.Parallel()
	root := restartDatabase(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	backup := filepath.Join(t.TempDir(), "backup")
	if err = s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	before := tree(t, backup)
	if opened, err := store.OpenWorkspace(backup); err == nil {
		_ = opened.Close()
		t.Fatal("a sealed backup opened as a live Workspace")
	} else if !strings.Contains(err.Error(), "restore this backup to a new Workspace") {
		t.Errorf("message = %v", err)
	}
	sameTree(t, before, tree(t, backup))
}

// A stored Application folder outside jobs/<track>/<slug> fails the read: the store never
// joins it onto the Workspace root.
func TestStoredApplicationPathIsChecked(t *testing.T) {
	t.Parallel()
	for _, folder := range []string{"../x/y/z", "jobs/a", "jobs/SWE/fern/deeper", "notjobs/SWE/fern", "jobs/SWE/../fern"} {
		t.Run(folder, func(t *testing.T) {
			root := restartDatabase(t, "UPDATE applications SET folder='"+folder+"'")
			s, err := store.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if apps, err := s.Scan(); err == nil || !strings.Contains(err.Error(), "invalid Application path") {
				t.Fatalf("Scan = %d apps, %v", len(apps), err)
			}
		})
	}
}

// A startup that resumes an interrupted import, between publishing the recovery copy and
// moving the database, stops when a source file no longer matches that copy, and
// publishes no database.
func TestResumedCutoverStopsWhenASourceFileChanged(t *testing.T) {
	t.Parallel()
	root := restartDatabase(t)
	// Put the database back where the import staged it, as if the last rename never ran.
	if err := os.Rename(filepath.Join(root, "rolecall.sqlite"), filepath.Join(root, ".rolecall-original", "rolecall.sqlite")); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(filepath.Join(root, "rolecall.sqlite"+suffix)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	meta := filepath.Join(root, restartFolder, "meta.yml")
	b, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(meta, []byte(strings.Replace(string(b), "title: Engineer", "title: Changed", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("the import resumed over a changed source file")
	} else if !strings.Contains(err.Error(), "Workspace files changed during migration") || !strings.Contains(err.Error(), "Original files retained") {
		t.Errorf("message = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "rolecall.sqlite")); !os.IsNotExist(err) {
		t.Errorf("published a database: %v", err)
	}
}
