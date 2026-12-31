package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Owner's files and the activity log may change while a Save backup copies, which must not
// stop it: only Rolecall's records have to match the database.
func TestOtherFilesMayChangeWhileABackupIsSaved(t *testing.T) {
	s, _ := sqliteFern(t)
	owners := filepath.Join(s.root, "mine.txt")
	if err := os.WriteFile(owners, []byte("before"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	withBackupCopying(t, func() {
		for name, text := range map[string]string{"mine.txt": "after", "new.txt": "new", ActivityFile: "{}\n"} {
			if err := os.WriteFile(filepath.Join(s.root, name), []byte(text), privateFileMode); err != nil {
				t.Fatal(err)
			}
		}
	})
	dest := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(dest); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"mine.txt": "after", "new.txt": "new", ActivityFile: "{}\n"} {
		if got, err := os.ReadFile(filepath.Join(dest, name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
}

// fullDisk makes every copy of a database fail as one to a full disk does.
func fullDisk(t *testing.T) {
	t.Helper()
	snapshotOptions = "&_pragma=max_page_count(2)"
	t.Cleanup(func() { snapshotOptions = "" })
}

// sqliteFull is the error SQLite gives when there is no room to write.
func sqliteFull(t *testing.T) error {
	t.Helper()
	db, err := sql.Open("sqlite", DatabaseURL(filepath.ToSlash(filepath.Join(t.TempDir(), "full.db")), "_pragma=max_page_count(1)"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec("CREATE TABLE a(b)")
	if err == nil {
		t.Fatal("SQLite made a table with no room for it")
	}
	return err
}

func TestAFullDiskIsNotReportedAsADamagedDatabase(t *testing.T) {
	saysFull := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "the disk is full") || strings.Contains(err.Error(), "damaged") {
			t.Errorf("err = %v, want a full disk", err)
		}
	}
	// While the database is copied, and while the copy is checked.
	for name, fill := range map[string]func(*testing.T){
		"copying": fullDisk,
		"checking": func(t *testing.T) {
			full := sqliteFull(t)
			checkCopiedDatabase = func(*sql.DB) error { return full }
			t.Cleanup(func() { checkCopiedDatabase = checkIntegrity })
		},
	} {
		t.Run(name+"/update", func(t *testing.T) {
			s, _ := sqliteFern(t)
			fill(t)
			_, err := s.BackupForUpdate(t.Context())
			saysFull(t, err)
		})
		t.Run(name+"/first open", func(t *testing.T) {
			root := currentDatabase(t)
			execAll(t, root, oldSkipShape, "PRAGMA user_version=3")
			if err := Unopen(root, 3); err != nil {
				t.Fatal(err)
			}
			fill(t)
			s, err := OpenWorkspace(root)
			if err == nil {
				_ = s.Close()
			}
			saysFull(t, err)
		})
	}
	t.Run("copying/save", func(t *testing.T) {
		s, _ := sqliteFern(t)
		fullDisk(t)
		saysFull(t, s.Backup(filepath.Join(t.TempDir(), "backup")))
	})
}

// A damaged database is still told apart from a computer that could not read or write.
func TestNotDamage(t *testing.T) {
	if err := notDamage(sqliteFull(t)); !errors.Is(err, errDiskFull) {
		t.Errorf("full = %v", err)
	}
	if err := notDamage(errDatabaseCheck); err != nil {
		t.Errorf("a failed check = %v, want damage", err)
	}
	if err := notDamage(os.ErrPermission); !errors.Is(err, os.ErrPermission) {
		t.Errorf("another error = %v", err)
	}
}

// stopOnceAt fails the first open of root at step, once.
func stopOnceAt(root, step string) {
	stopped := false
	HookOpening(filepath.Dir(root), OpeningHooks{Step: func(_, at string) error {
		if at != step || stopped {
			return nil
		}
		stopped = true
		return errors.New("stopped for the test")
	}})
}

// After an open that upgraded the database and then stopped, the next one saves a backup that
// older releases cannot read, so it names the one from before too.
func TestAStoppedUpgradeNamesTheBackupFromBeforeIt(t *testing.T) {
	for name, c := range map[string]struct {
		fixture, step, before string
	}{
		"an upgrade": {"v0.11-workspace", stepUpgraded, "-backup-v3-"},
		"an import":  {"old-releases/v0.7.4", stepImported, "-backup-v0-"},
	} {
		t.Run(name, func(t *testing.T) {
			beside, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(beside, "workspace")
			if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "fixtures", filepath.FromSlash(c.fixture)))); err != nil {
				t.Fatal(err)
			}
			stopOnceAt(root, c.step)
			if s, err := OpenWorkspace(root); err == nil {
				_ = s.Close()
				t.Fatal("did not stop")
			}
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			told := s.FirstOpenBackup()
			if !strings.Contains(told.Earlier, c.before) || !strings.Contains(told.Backup, "-backup-v4-") {
				t.Fatalf("earlier = %q, backup = %q", told.Earlier, told.Backup)
			}
			if _, err := os.Stat(filepath.Join(told.Earlier, backupListName)); err != nil {
				t.Error(err)
			}
			// One that is gone is not named.
			if err := os.RemoveAll(told.Earlier); err != nil {
				t.Fatal(err)
			}
			if got := s.FirstOpenBackup().Earlier; got != "" {
				t.Errorf("earlier = %q, want none", got)
			}
		})
	}
}

func TestAnUpgradeThatDidNotStopNamesOneBackup(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "fixtures", "v0.11-workspace"))); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if told := s.FirstOpenBackup(); told.Earlier != "" || !strings.Contains(told.Backup, "-backup-v3-") {
		t.Errorf("earlier = %q, backup = %q", told.Earlier, told.Backup)
	}
}

// A file that one reading of the folder had and the backup does not is named, though it may be
// back by the time the Owner looks.
func TestAFileMovedAsideDuringASaveBackupIsNamed(t *testing.T) {
	s, _ := sqliteFern(t)
	certificate := filepath.Join(s.root, "certificate.pdf")
	aside := filepath.Join(t.TempDir(), "certificate.pdf")
	for _, path := range []string{certificate, filepath.Join(s.root, ".meta-123")} {
		if err := os.WriteFile(path, []byte("mine"), privateFileMode); err != nil {
			t.Fatal(err)
		}
	}
	moved := false
	backupListed = func() {
		if moved {
			return
		}
		moved = true
		// The second is a temporary file of Rolecall's, which the Owner is not told of.
		if err := errors.Join(os.Rename(certificate, aside), os.Remove(filepath.Join(s.root, ".meta-123"))); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { backupListed = nil })
	dest := filepath.Join(t.TempDir(), "backup")
	note, err := s.BackupReport(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, certificate); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, "certificate.pdf (it was moved or removed") || strings.Contains(note, ".meta-") {
		t.Errorf("note = %q", note)
	}
	list, err := readWhole(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := list.notHeld(); len(got) != 1 || got[0].Path != "certificate.pdf" {
		t.Errorf("not held = %+v", got)
	}
}
