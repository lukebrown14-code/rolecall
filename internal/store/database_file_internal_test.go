package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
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
	staged := filepath.Join(root, databaseName+".sync")
	later := time.Now().Add(time.Second) // as in overwrite
	if err := errors.Join(os.WriteFile(staged, data, 0o600), os.Chtimes(staged, later, later)); err != nil {
		t.Fatal(err)
	}
	if !tookEffect(t, root, func(path string) error { return os.Rename(staged, path) }) {
		t.Skip("Windows did not let the open database be replaced")
	}
}

// tookEffect does replace to the database that Rolecall has open. Windows must refuse that, and then
// the file must be the one it was. Every other system must do it.
func tookEffect(t *testing.T, root string, replace func(path string) error) bool {
	t.Helper()
	path := filepath.Join(root, databaseName)
	before, err := identify(path)
	if err != nil {
		t.Fatal(err)
	}
	data := readDatabase(t, root)
	refused := replace(path)
	if refused == nil {
		return true
	}
	now, err := identify(path)
	if runtime.GOOS != "windows" || err != nil || !os.SameFile(before, now) || string(readDatabase(t, root)) != string(data) {
		t.Fatalf("the replacement was half done: %v, %v", refused, err)
	}
	t.Logf("refused: %v", refused)
	return false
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
	save := func() error { return s.SetSearchArea([]string{"Lost Town"}, "anywhere") }
	if !s.DatabaseReplaced() {
		// An overwritten database is found by the first write.
		if err := save(); !errors.Is(err, ErrDatabaseReplaced) {
			t.Errorf("save: err = %v", err)
		}
	}
	if !s.DatabaseReplaced() {
		t.Error("DatabaseReplaced is false")
	}
	if err := save(); !errors.Is(err, ErrDatabaseReplaced) {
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
	moved := filepath.Join(t.TempDir(), "moved")
	if !tookEffect(t, root, func(path string) error { return os.Rename(path, moved) }) {
		t.Skip("Windows did not let the open database be moved")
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

// changeRecords makes one change of each kind that has evidence of its own, by raw SQL as the
// methods that make them do, but for the settings.
var changeRecords = map[string]func(*Store) error{
	"an Application's next step": func(s *Store) error {
		_, err := s.db.Exec("UPDATE applications SET next_what='Call them back',revision=revision+1 WHERE id=(SELECT min(id) FROM applications)")
		return err
	},
	"an interview's next step": func(s *Store) error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.Exec("INSERT INTO application_events(id,application_id) SELECT 900,min(id) FROM applications"); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO application_event_revisions VALUES(900,1,'interview','First call','2031-01-02','','','','','','Send thanks')"); err != nil {
			return err
		}
		return tx.Commit()
	},
	"a setting":   func(s *Store) error { return s.SetSearchArea([]string{"Example Town"}, "anywhere") },
	"the Profile": func(s *Store) error { return addToProfile(s, "Mine") },
}

// Another computer changed other things, and more often, so only the record itself is missing.
func TestACopyWithoutTheLastChangeIsNoticed(t *testing.T) {
	for name, change := range changeRecords {
		for _, when := range []string{"before the next save", "before the save ends"} {
			t.Run(name+", "+when, func(t *testing.T) {
				root := databaseCopy(t)
				s := openCopy(t, root)
				other := elsewhereDo(t, root, func(s *Store) error {
					_, err := s.db.Exec("UPDATE applications SET next_what='Theirs',revision=revision+1 WHERE id=(SELECT max(id) FROM applications)")
					for range 3 {
						err = errors.Join(err, s.exclusively(func(s *Store) error {
							_, err := s.db.Exec("UPDATE onboarding SET revision=revision+1")
							return err
						}))
					}
					return err
				})
				err := s.exclusively(func(s *Store) error {
					err := change(s)
					if when == "before the save ends" {
						overwrite(t, root, other)
					}
					return err
				})
				if when == "before the save ends" {
					if !errors.Is(err, ErrReplacedMeanwhile) {
						t.Errorf("err = %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				} else {
					overwrite(t, root, other)
				}
				savesNothing(t, s, root)
			})
		}
	}
}

func elsewhereDo(t *testing.T, root string, change func(*Store) error) []byte {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	if err := os.CopyFS(other, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(other)
	if err == nil {
		err = errors.Join(change(s), s.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	return readDatabase(t, other)
}

// The save was committed, so it must not be reported as saved.
func TestTheEarlierBytesWrittenOverASaveAreNoticed(t *testing.T) {
	for name, change := range changeRecords {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			before := readDatabase(t, root)
			err := s.exclusively(func(s *Store) error {
				err := change(s)
				overwrite(t, root, before)
				return err
			})
			if !errors.Is(err, ErrReplacedMeanwhile) {
				t.Errorf("err = %v", err)
			}
			savesNothing(t, s, root)
		})
	}
}

// A sync program can give a file the time it had elsewhere.
func TestAnOlderCopyWithTheSameSizeAndTimeIsNoticed(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	save := func(place string) (os.FileInfo, []byte) {
		if err := s.SetSearchArea([]string{place}, "anywhere"); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(root, databaseName))
		if err != nil {
			t.Fatal(err)
		}
		return info, readDatabase(t, root)
	}
	_, older := save("Place 1")
	now, _ := save("Place 2")
	if int64(len(older)) != now.Size() {
		t.Fatalf("the sizes are %d and %d", len(older), now.Size())
	}
	overwrite(t, root, older)
	if err := os.Chtimes(filepath.Join(root, databaseName), now.ModTime(), now.ModTime()); err != nil {
		t.Fatal(err)
	}
	savesNothing(t, s, root)
}

// A copy from before the newest records, whatever it says its count is.
func TestADatabaseWithoutItsNewestRecordsIsRefused(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	if err := addToProfile(s, "Mine"); err != nil {
		t.Fatal(err)
	}
	other := elsewhereDo(t, root, func(s *Store) error {
		var version int64
		if err := s.db.QueryRow("SELECT max(id) FROM profile_versions").Scan(&version); err != nil {
			return err
		}
		_, err := s.db.Exec("DELETE FROM profile_versions WHERE id=?", version)
		return err
	})
	overwrite(t, root, other)
	savesNothing(t, s, root)
}

// Other programs may keep the database healthy in ways that Rolecall does not. A backup of one
// that got a write-ahead log while it was open does not read back, which is not looked at here.
func TestAHealthyDatabaseIsNotRefused(t *testing.T) {
	outside := func(t *testing.T, root string, queries ...string) (failed []error) {
		t.Helper()
		db, err := openWorkspaceDB(root, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range queries {
			if _, err := db.Exec(query); err != nil {
				failed = append(failed, fmt.Errorf("%s: %w", query, err))
			}
		}
		if err := db.Close(); err != nil {
			t.Error(err)
		}
		return failed
	}
	works := func(t *testing.T, root string, queries ...string) {
		t.Helper()
		if failed := outside(t, root, queries...); failed != nil {
			t.Error(failed)
		}
	}
	// To begin a write-ahead log, SQLite removes the rollback journal. Rolecall keeps that open once
	// it has saved, and Windows removes no open file. So the other program is refused there, with an
	// error of its own, and leaves the database without such a log.
	logs := func(t *testing.T, root string, queries ...string) {
		t.Helper()
		queries = append([]string{"PRAGMA journal_mode=WAL"}, queries...)
		if runtime.GOOS != "windows" {
			works(t, root, queries...)
			return
		}
		failed := outside(t, root, queries...)
		if len(failed) == 0 {
			t.Error("Windows let a journal that is open be removed")
		}
		for _, err := range failed {
			var refused *sqlite.Error
			if !errors.As(err, &refused) || refused.Code() != sqlite3.SQLITE_IOERR_DELETE {
				t.Error(err)
			}
		}
		if version := readDatabase(t, root)[18]; version == logged {
			t.Error("the database was left with a write-ahead log")
		}
	}
	const change = "UPDATE onboarding SET draft=draft||hex(zeroblob(20000)),revision=revision+1"
	for name, disturb := range map[string]func(t *testing.T, root string){
		"VACUUM": func(t *testing.T, root string) {
			works(t, root, change, "UPDATE onboarding SET draft=''", "VACUUM")
		},
		"left with a write-ahead log": func(t *testing.T, root string) {
			logs(t, root, change)
		},
		"a checkpoint of a write-ahead log": func(t *testing.T, root string) {
			logs(t, root, change, "PRAGMA wal_checkpoint(TRUNCATE)", change)
		},
		"a large change and nothing else": func(t *testing.T, root string) { works(t, root, change) },
	} {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			for i := range 3 {
				if err := addToProfile(s, "A line"); err != nil {
					t.Fatalf("save %d: %v", i, err)
				}
				disturb(t, root)
				if err := s.SetSearchArea([]string{fmt.Sprint("Place ", i)}, "anywhere"); err != nil {
					t.Fatalf("setting %d: %v", i, err)
				}
			}
			disturb(t, root)
			for range 2 {
				_, updateErr := s.BackupForUpdate(t.Context())
				if err := errors.Join(updateErr, s.Backup(filepath.Join(t.TempDir(), "backup"))); errors.Is(err, ErrDatabaseReplaced) || err != nil && !strings.Contains(name, "log") {
					t.Errorf("backup: %v", err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				s, name = openCopy(t, root), "opened again" // which ends the log
			}
		})
	}
	t.Run("left with a write-ahead log while Rolecall was closed", func(t *testing.T) {
		root := databaseCopy(t)
		for i := range 2 {
			works(t, root, "PRAGMA journal_mode=WAL", change)
			if readDatabase(t, root)[18] != logged {
				t.Fatal("the database has no write-ahead log")
			}
			s := openCopy(t, root)
			if err := errors.Join(addToProfile(s, fmt.Sprint("Line ", i)), addToProfile(s, "More"), s.Backup(filepath.Join(t.TempDir(), "backup")), s.Close()); err != nil {
				t.Fatal(err)
			}
		}
		if !profileHas(t, root, "Line 0\nMore\nLine 1\nMore\n") {
			t.Error("a line is missing")
		}
	})
	// Rolecall has not saved yet, so this works on Windows too.
	t.Run("a write-ahead log held open meanwhile", func(t *testing.T) {
		root := databaseCopy(t)
		s := openCopy(t, root)
		db, err := openWorkspaceDB(root, "")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		for i, query := range []string{"PRAGMA journal_mode=WAL", change, "PRAGMA wal_checkpoint(TRUNCATE)", change, "PRAGMA wal_checkpoint(TRUNCATE)"} {
			if _, err := db.Exec(query); err != nil {
				t.Fatal(err)
			}
			if err := s.SetSearchArea([]string{fmt.Sprint("Place ", i)}, "anywhere"); err != nil {
				t.Fatalf("after %s: %v", query, err)
			}
		}
	})
}

// besideWorkspace is the folder that root is in, by the name that a backup's hooks get: Windows can give
// a temporary folder a short name.
func besideWorkspace(t *testing.T, root string) string {
	t.Helper()
	beside, err := filepath.EvalSymlinks(filepath.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { HookOpening(beside, OpeningHooks{}) })
	return beside
}

// namesBeside are the names in beside that begin with prefix.
func namesBeside(t *testing.T, beside, prefix string) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(beside)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestADatabaseReplacedAsABackupIsPublishedStopsIt(t *testing.T) {
	disturbs := map[string]func(t *testing.T, root string, older []byte) bool{
		"a rename": func(t *testing.T, root string, older []byte) bool {
			staged := filepath.Join(t.TempDir(), "older")
			if err := os.WriteFile(staged, older, 0o600); err != nil {
				t.Fatal(err)
			}
			return tookEffect(t, root, func(path string) error { return os.Rename(staged, path) })
		},
		"a removal": func(t *testing.T, root string, _ []byte) bool { return tookEffect(t, root, os.Remove) },
		"an older copy written over it": func(t *testing.T, root string, older []byte) bool {
			overwrite(t, root, older)
			return true
		},
	}
	backups := map[string]func(s *Store, dest string) error{
		"Save backup": func(s *Store, dest string) error { return s.Backup(dest) },
		"update backup": func(s *Store, _ string) error {
			_, err := s.BackupForUpdate(context.Background())
			return err
		},
	}
	for how, disturb := range disturbs {
		for kind, backup := range backups {
			for _, step := range []string{stepPublishing, stepPublished} {
				t.Run(kind+", "+how+", "+step, func(t *testing.T) {
					root := databaseCopy(t)
					s := openCopy(t, root)
					older := readDatabase(t, root)
					if err := addToProfile(s, "Mine"); err != nil {
						t.Fatal(err)
					}
					beside := besideWorkspace(t, root)
					reached, replaced := false, false
					HookOpening(beside, OpeningHooks{Step: func(_, at string) error {
						if at == step && !reached {
							reached = true
							replaced = disturb(t, root, older)
						}
						return nil
					}})
					err := backup(s, filepath.Join(beside, "backup"))
					if !reached {
						t.Fatal("the test did not reach the backup")
					}
					all, aside := namesBeside(t, beside, ""), namesBeside(t, beside, asidePrefix)
					switch {
					case !replaced:
						if err != nil || len(all) != 2 || len(aside) != 0 {
							t.Errorf("a backup of the same database: %v, beside the Workspace: %q", err, all)
						}
					case !errors.Is(err, ErrDatabaseReplaced):
						t.Errorf("err = %v", err)
					case step == stepPublishing:
						if len(all) != 1 {
							t.Errorf("beside the Workspace: %q", all)
						}
					case len(all) != 2 || len(aside) != 1 || !strings.Contains(err.Error(), aside[0]):
						t.Errorf("err = %v, beside the Workspace: %q", err, all)
					default:
						// Under any name, and with all that it holds.
						good := filepath.Join(beside, "backup")
						if err := os.Rename(filepath.Join(beside, aside[0]), good); err != nil {
							t.Fatal(err)
						}
						if err := RestoreBackup(good, filepath.Join(t.TempDir(), "restored")); err == nil || !strings.Contains(err.Error(), "out of date") {
							t.Errorf("restore: err = %v", err)
						}
						if _, err := readWhole(good); err == nil {
							t.Error("it reads as a good backup")
						}
						if _, err := os.Lstat(filepath.Join(good, databaseName)); err != nil {
							t.Error(err)
						}
					}
				})
			}
		}
	}
}

// What others put in a backup, or in its place, is not Rolecall's to delete.
func TestAFailedBackupDeletesNothingOfOthers(t *testing.T) {
	theirs := func(dir string) error {
		return errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "theirs.txt"), []byte("theirs"), 0o600))
	}
	for name, c := range map[string]struct {
		step   string
		change func(beside, dest string) error
		where  string // is where the file then is, as a pattern
	}{
		"a file added to the backup": {stepPublished, func(_, dest string) error { return theirs(dest) }, asidePrefix + "*-backup"},
		"another folder with its name": {stepPublished, func(_, dest string) error {
			return errors.Join(os.Rename(dest, dest+"-moved"), theirs(dest))
		}, "backup"},
		"another folder with the staging folder's name": {stepPublishing, func(beside, _ string) error {
			found, err := filepath.Glob(filepath.Join(beside, ".rolecall-copy-*"))
			if err != nil || len(found) != 1 {
				return fmt.Errorf("staging folders: %q, %w", found, err)
			}
			return errors.Join(os.Rename(found[0], filepath.Join(beside, "moved")), theirs(found[0]))
		}, ".rolecall-copy-*"},
	} {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			older := readDatabase(t, root)
			if err := addToProfile(s, "Mine"); err != nil {
				t.Fatal(err)
			}
			beside := besideWorkspace(t, root)
			dest := filepath.Join(beside, "backup")
			var changed error
			HookOpening(beside, OpeningHooks{Step: func(_, at string) error {
				if at == c.step {
					overwrite(t, root, older)
					changed = c.change(beside, dest)
				}
				return nil
			}})
			if err := s.Backup(dest); !errors.Is(err, ErrDatabaseReplaced) || changed != nil {
				t.Errorf("err = %v, %v", err, changed)
			}
			found, _ := filepath.Glob(filepath.Join(beside, c.where, "theirs.txt"))
			if len(found) != 1 {
				t.Errorf("the other file is not there: %q", namesBeside(t, beside, ""))
			}
		})
	}
}

// A write can commit more than once, and each commit is noted.
func TestAnOlderCopyBetweenTwoCommitsIsNoticed(t *testing.T) {
	step := func(s *Store, text string) error {
		_, err := s.db.Exec("UPDATE applications SET next_what=?,revision=revision+1 WHERE id=(SELECT min(id) FROM applications)", text)
		return err
	}
	for _, saves := range []int{0, 1, 3} {
		for name, before := range map[string]bool{"before the first": true, "after the first": false} {
			t.Run(fmt.Sprint(name, ", ", saves, " saves older"), func(t *testing.T) {
				if before && saves == 0 {
					t.Skip("that is the same database")
				}
				root := databaseCopy(t)
				s := openCopy(t, root)
				older := readDatabase(t, root)
				for i := range saves {
					if err := addToProfile(s, fmt.Sprint("Line ", i)); err != nil {
						t.Fatal(err)
					}
				}
				err := s.exclusively(func(s *Store) error {
					if before {
						overwrite(t, root, older)
					}
					err := step(s, "First")
					if !before {
						overwrite(t, root, older)
					}
					_, second := s.db.Exec("UPDATE onboarding SET revision=revision+1")
					return errors.Join(err, second, addSetting(s, "Second"))
				})
				if !errors.Is(err, ErrReplacedMeanwhile) {
					t.Errorf("err = %v", err)
				}
				savesNothing(t, s, root)
			})
		}
	}
}

// addSetting adds a version to the settings history, made at one fixed time.
func addSetting(s *Store, value string) error {
	version := `{"version":1,"key":"example","value":"` + value + `","actor":"Owner","at":"2031-01-02T03:04:05Z"}]`
	_, err := s.db.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=substr(value,1,length(value)-1)||','||?",
		settingsHistoryKey, "["+version, version)
	return err
}

// What the newest rows hold counts, and not only which record they are of and when they were made.
func TestACopyWithOtherTextInTheSameRowIsNoticed(t *testing.T) {
	const event = "INSERT INTO application_events(id,application_id) SELECT 900,min(id) FROM applications"
	const revision = "INSERT INTO application_event_revisions VALUES(900,1,'interview','First call','2031-01-02','','',?,'','','')"
	exec := func(s *Store, query string, args ...any) error {
		_, err := s.db.Exec(query, args...)
		return err
	}
	for name, change := range map[string]func(s *Store, text string) error{
		"interview notes": func(s *Store, text string) error { return errors.Join(exec(s, event), exec(s, revision, text)) },
		"interview practice": func(s *Store, text string) error {
			return errors.Join(exec(s, event), exec(s, revision, ""), exec(s, "INSERT INTO interview_preparation VALUES(1,900,1,'2031-01-02T03:04:05Z',json_array(?),'[]')", text))
		},
		"the Profile": func(s *Store, text string) error {
			return exec(s, "INSERT INTO profile_versions(record,content,source,actor,application,reason,created) SELECT min(id),?,'Example','Owner','','','2031-01-02T03:04:05Z' FROM profile_records", text)
		},
		"a deleted item": func(s *Store, text string) error {
			return exec(s, "INSERT INTO deleted_items(kind,name,snapshot,actor,deleted_at) VALUES('example','Example',CAST(? AS BLOB),'Owner','2031-01-02T03:04:05Z')", text)
		},
		"a setting": addSetting,
	} {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			other := elsewhereDo(t, root, func(s *Store) error {
				return s.exclusively(func(s *Store) error {
					err := change(s, "Their")
					for range 3 {
						err = errors.Join(err, exec(s, "UPDATE onboarding SET revision=revision+1"))
					}
					return err
				})
			})
			s := openCopy(t, root)
			if err := s.exclusively(func(s *Store) error { return change(s, "Mine!") }); err != nil {
				t.Fatal(err)
			}
			overwrite(t, root, other)
			savesNothing(t, s, root)
		})
	}
}

// The change was committed, so a file that is no such database now does not hold it.
func TestADatabaseThatCannotBeReadAfterACommitIsReported(t *testing.T) {
	for name, other := range map[string]func(t *testing.T, root string) []byte{
		"of an older version": func(t *testing.T, root string) []byte {
			return elsewhereDo(t, root, func(s *Store) error {
				_, err := s.db.Exec("DROP TABLE deleted_items; PRAGMA user_version=2")
				return err
			})
		},
		"cut short":    func(t *testing.T, root string) []byte { data := readDatabase(t, root); return data[:len(data)/2] },
		"one page":     func(t *testing.T, root string) []byte { return readDatabase(t, root)[:4096] },
		"empty":        func(*testing.T, string) []byte { return nil },
		"not SQLite's": func(*testing.T, string) []byte { return []byte(strings.Repeat("Not a database. ", 1024)) },
	} {
		for _, when := range []string{"before the save ends", "before the next save"} {
			t.Run(name+", "+when, func(t *testing.T) {
				root := databaseCopy(t)
				s := openCopy(t, root)
				data := other(t, root)
				err := s.exclusively(func(s *Store) error {
					_, err := s.db.Exec("UPDATE applications SET next_what='Mine',revision=revision+1")
					if when == "before the save ends" {
						overwrite(t, root, data)
					}
					return err
				})
				if when == "before the next save" {
					overwrite(t, root, data)
				} else if !errors.Is(err, ErrReplacedMeanwhile) {
					t.Errorf("err = %v", err)
				}
				savesNothing(t, s, root)
			})
		}
	}
}

// Another program's lock says nothing about which database it is.
func TestALockAfterACommitIsNoFalseAlarm(t *testing.T) {
	for name, replaced := range map[string]bool{"the same database": false, "an older copy": true} {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			older := readDatabase(t, root)
			var held *sql.DB
			err := s.exclusively(func(s *Store) error {
				_, err := s.db.Exec("UPDATE applications SET next_what='Mine',revision=revision+1")
				if replaced {
					overwrite(t, root, older)
				}
				var opened error
				if held, opened = openWorkspaceDB(root, "&_pragma=locking_mode(EXCLUSIVE)"); opened != nil {
					return opened
				}
				_, locked := held.Exec("BEGIN EXCLUSIVE")
				return errors.Join(err, locked)
			})
			if held != nil {
				defer func() { _ = held.Close() }()
			}
			if err != nil {
				t.Fatalf("a save that was made: %v", err)
			}
			if err := addToProfile(s, "Mine"); err == nil || errors.Is(err, ErrDatabaseReplaced) || s.DatabaseReplaced() {
				t.Errorf("a save while it is locked: %v", err)
			}
			if err := held.Close(); err != nil {
				t.Fatal(err)
			}
			if err := addToProfile(s, "Mine"); replaced != errors.Is(err, ErrDatabaseReplaced) || !replaced && err != nil {
				t.Errorf("a save after it: %v", err)
			}
		})
	}
}

// The Owner can put the right file back without opening the Workspace again.
func TestTheDatabasePutBackIsWrittenAgain(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	older := readDatabase(t, root)
	if err := addToProfile(s, "Mine"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, databaseName)
	mine := readDatabase(t, root)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	overwrite(t, root, older)
	savesNothing(t, s, root)
	overwrite(t, root, mine)
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := addToProfile(s, "More"); err != nil || s.DatabaseReplaced() {
		t.Errorf("err = %v, replaced = %v", err, s.DatabaseReplaced())
	}
}
