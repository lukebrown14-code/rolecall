package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// databaseCopy is a Workspace of an old release that this Rolecall has opened before.
func databaseCopy(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	cachedImportedTemplate(t, "database-copy", func(dir string) error {
		return os.CopyFS(dir, os.DirFS("../../fixtures/old-releases/v0.10.1"))
	}, root)
	return root
}

func openCopy(t *testing.T, root string) *Store {
	t.Helper()
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// addToProfile saves line at the end of the Profile.
func addToProfile(s *Store, line string) error {
	doc, err := s.ReadMasterProfile()
	if err != nil {
		return err
	}
	return s.exclusively(func(s *Store) error {
		return s.replaceProfile(masterProfileName, []byte(string(doc.data)+line+"\n"), doc.Revision())
	})
}

func profileHas(t *testing.T, root, line string) bool {
	t.Helper()
	s := openCopy(t, root)
	doc, err := s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(doc.data), line)
}

func readDatabase(t *testing.T, root string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// overwrite writes data over the database without giving it another file.
func overwrite(t *testing.T, root string, data []byte) {
	t.Helper()
	path := filepath.Join(root, databaseName)
	// The clock of a disk can stand still for some milliseconds, and no Owner is that fast.
	later := time.Now().Add(time.Second)
	if err := errors.Join(os.WriteFile(path, data, 0o600), os.Chtimes(path, later, later)); err != nil {
		t.Fatal(err)
	}
}

// swap puts data in the place of the database as a sync program does: by a rename.
func swap(t *testing.T, root string, data []byte) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not let a program rename a file over one that SQLite has open")
	}
	staged := filepath.Join(root, databaseName+".sync")
	later := time.Now().Add(time.Second) // as in overwrite
	if err := errors.Join(os.WriteFile(staged, data, 0o600), os.Chtimes(staged, later, later), os.Rename(staged, filepath.Join(root, databaseName))); err != nil {
		t.Fatal(err)
	}
}

// elsewhere is the database of root after another computer saved each of lines to a copy of it.
func elsewhere(t *testing.T, root string, lines ...string) []byte {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	if err := os.CopyFS(other, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(other)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		if err := addToProfile(s, line); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return readDatabase(t, other)
}

// savesNothing checks that nothing is saved from s, in root or in a backup.
func savesNothing(t *testing.T, s *Store, root string) {
	t.Helper()
	before := readDatabase(t, root)
	if !s.DatabaseReplaced() {
		// An overwritten database is found by the first write.
		if err := addToProfile(s, "Lost line"); !errors.Is(err, ErrDatabaseReplaced) {
			t.Errorf("save: err = %v", err)
		}
	}
	if !s.DatabaseReplaced() {
		t.Error("DatabaseReplaced is false")
	}
	if err := addToProfile(s, "Lost line"); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("save: err = %v", err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("Save backup: err = %v", err)
	}
	if _, err := os.Lstat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused backup is there: %v", err)
	}
	if _, err := s.BackupForUpdate(t.Context()); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("update backup: err = %v", err)
	}
	if found, _ := filepath.Glob(root + "-backup-update-*"); len(found) > 0 {
		t.Errorf("a refused update backup is there: %v", found)
	}
	if string(readDatabase(t, root)) != string(before) {
		t.Error("the database that took its place was changed")
	}
}

func TestADatabaseReplacedByARenameIsNeitherWrittenNorBackedUp(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	swap(t, root, elsewhere(t, root, "From the other computer"))
	savesNothing(t, s, root)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !profileHas(t, root, "From the other computer") {
		t.Error("opening again does not read the database that is there")
	}
	if err := addToProfile(openCopy(t, root), "Saved again"); err != nil {
		t.Errorf("a save after opening again: %v", err)
	}
}

func TestARemovedDatabaseIsNeitherWrittenNorBackedUp(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	if err := os.Rename(filepath.Join(root, databaseName), filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Skip(err) // Windows
	}
	if !s.DatabaseReplaced() {
		t.Error("DatabaseReplaced is false")
	}
	if err := addToProfile(s, "Lost line"); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("save: err = %v", err)
	}
	if err := s.Backup(filepath.Join(t.TempDir(), "backup")); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("backup: err = %v", err)
	}
}

func TestACopyWrittenOverTheDatabaseIsNoticed(t *testing.T) {
	for name, copied := range map[string]func(t *testing.T, s *Store, root string) []byte{
		"as it was before the last save": func(t *testing.T, s *Store, root string) []byte {
			old := readDatabase(t, root)
			if err := addToProfile(s, "Mine"); err != nil {
				t.Fatal(err)
			}
			return old
		},
		"from a backup": func(t *testing.T, s *Store, root string) []byte {
			backup := filepath.Join(t.TempDir(), "backup")
			if err := errors.Join(s.Backup(backup), addToProfile(s, "Mine")); err != nil {
				t.Fatal(err)
			}
			return readDatabase(t, backup)
		},
		"changed as often on another computer": func(t *testing.T, s *Store, root string) []byte {
			other := elsewhere(t, root, "Their")
			if err := addToProfile(s, "Mine"); err != nil {
				t.Fatal(err)
			}
			return other
		},
		"changed more often on another computer": func(t *testing.T, s *Store, root string) []byte {
			other := elsewhere(t, root, "One", "Two", "Three")
			if err := addToProfile(s, "Mine"); err != nil {
				t.Fatal(err)
			}
			return other
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			overwrite(t, root, copied(t, s, root))
			savesNothing(t, s, root)
		})
	}
}

func TestADatabaseThatIsStillTheSameIsWritten(t *testing.T) {
	t.Run("another Rolecall saved", func(t *testing.T) {
		root := databaseCopy(t)
		s, other := openCopy(t, root), openCopy(t, root)
		for _, by := range []*Store{other, s, other, other, s} {
			if err := addToProfile(by, "A line"); err != nil {
				t.Fatal(err)
			}
		}
	})
	t.Run("only its time changed", func(t *testing.T) {
		root := databaseCopy(t)
		s := openCopy(t, root)
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(root, databaseName), later, later); err != nil {
			t.Fatal(err)
		}
		if err := addToProfile(s, "A line"); err != nil {
			t.Error(err)
		}
	})
	t.Run("only SQLite's own files changed", func(t *testing.T) {
		root := databaseCopy(t)
		s := openCopy(t, root)
		if err := os.Remove(filepath.Join(root, databaseName+"-journal")); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := addToProfile(s, "A line"); err != nil {
			t.Error(err)
		}
	})
	t.Run("the disk numbers its files anew at each look", func(t *testing.T) {
		root := databaseCopy(t)
		s := openCopy(t, root)
		unstableNumbers(t)
		for range 2 {
			if err := addToProfile(s, "A line"); err != nil {
				t.Fatal(err)
			}
		}
		if s.DatabaseReplaced() {
			t.Error("DatabaseReplaced is true")
		}
	})
}

// A disk without steady file numbers still shows another database by what is in it.
func TestAReplacedDatabaseIsNoticedWithoutSteadyFileNumbers(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	other := elsewhere(t, root, "Their")
	if err := addToProfile(s, "Mine"); err != nil {
		t.Fatal(err)
	}
	swap(t, root, other)
	unstableNumbers(t)
	if err := addToProfile(s, "Lost line"); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("save: err = %v", err)
	}
}

// unstableNumbers makes each look at the database give it another file number.
func unstableNumbers(t *testing.T) {
	t.Helper()
	was := identify
	t.Cleanup(func() { identify = was })
	dir := t.TempDir()
	identify = func(path string) (os.FileInfo, error) {
		info, err := was(path)
		if err != nil || filepath.Base(path) != databaseName {
			return info, err
		}
		other, err := os.CreateTemp(dir, "")
		if err != nil {
			return nil, err
		}
		if err := errors.Join(other.Truncate(info.Size()), other.Close(), os.Chtimes(other.Name(), info.ModTime(), info.ModTime())); err != nil {
			return nil, err
		}
		return was(other.Name())
	}
}

func TestADatabaseReplacedDuringABackupStopsIt(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	other := elsewhere(t, root, "Their")
	t.Cleanup(func() { backupCopying = nil })
	backupCopying = func() { swap(t, root, other) }
	dest := filepath.Join(t.TempDir(), "backup")
	err := s.Backup(dest)
	if !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the backup is there: %v", err)
	}
}

func TestADatabaseReplacedDuringAnUpdateBackupStopsIt(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	other := elsewhere(t, root, "Their")
	t.Cleanup(func() { backupCopying = nil })
	backupCopying = func() { swap(t, root, other) }
	if _, err := s.BackupForUpdate(t.Context()); !errors.Is(err, ErrDatabaseReplaced) {
		t.Errorf("err = %v", err)
	}
	if found, _ := filepath.Glob(root + "-backup-update-*"); len(found) > 0 {
		t.Errorf("the backup is there: %v", found)
	}
}

func TestADatabaseReplacedDuringASaveIsReported(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	other := elsewhere(t, root, "Their")
	err := s.exclusively(func(*Store) error {
		swap(t, root, other)
		return nil
	})
	if !errors.Is(err, ErrDatabaseReplaced) || !strings.Contains(err.Error(), "the last change may be missing") {
		t.Errorf("err = %v", err)
	}
}

// The screens are drawn again, so that they say it.
func TestAReplacedDatabaseRefreshesTheScreens(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	done, refreshed := make(chan struct{}), make(chan struct{}, 8)
	defer close(done)
	if err := s.WatchCommits(done, 10*time.Millisecond, func() { refreshed <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	swap(t, root, elsewhere(t, root, "Their"))
	select {
	case <-refreshed:
	case <-time.After(30 * time.Second):
		t.Error("no refresh")
	}
}
