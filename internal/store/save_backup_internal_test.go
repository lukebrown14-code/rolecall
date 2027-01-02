package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
			execAll(t, root, append(slices.Clone(newColumns), oldSkipShape, "PRAGMA user_version=3")...)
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
			if !strings.Contains(told.Earlier, c.before) || !strings.Contains(told.Backup, fmt.Sprintf("-backup-v%d-", schemaVersion)) {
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
	said, err := s.BackupReport(dest)
	note := said.String()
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

// savedWhile saves a backup of the Workspace after putting files in it, running change at the
// given point of the save and undoing it once the backup is saved.
func savedWhile(t *testing.T, s *Store, hook *func(), files []string, change, undo func() error) (note string, list backupList, err error) {
	t.Helper()
	for _, name := range files {
		path := filepath.Join(s.root, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), privateDirMode), os.WriteFile(path, []byte("mine"), privateFileMode)); err != nil {
			t.Fatal(err)
		}
	}
	done := false
	*hook = func() {
		if done {
			return
		}
		done = true
		if err := change(); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { *hook = nil })
	dest := filepath.Join(t.TempDir(), "backup")
	said, err := s.BackupReport(dest)
	note = said.String()
	if undone := undo(); undone != nil {
		t.Fatal(undone)
	}
	if err == nil {
		if list, err = readWhole(dest); err != nil {
			t.Fatal(err)
		}
		if err := RestoreBackup(dest, filepath.Join(t.TempDir(), "restored")); err != nil {
			t.Fatal(err)
		}
	}
	return note, list, err
}

// aside moves each of names out of the Workspace, and back.
func aside(t *testing.T, root string, names ...string) (move, back func() error) {
	t.Helper()
	dir := t.TempDir()
	rename := func(out bool) error {
		var failed error
		for i, name := range names {
			from, to := filepath.Join(root, filepath.FromSlash(name)), filepath.Join(dir, strconv.Itoa(i))
			if !out {
				from, to = to, from
			}
			failed = errors.Join(failed, os.Rename(from, to))
		}
		return failed
	}
	return func() error { return rename(true) }, func() error { return rename(false) }
}

func namedIn(t *testing.T, note string, list backupList, names ...string) {
	t.Helper()
	listed := map[string]bool{}
	for _, n := range list.notHeld() {
		listed[n.Path] = true
	}
	for _, name := range names {
		if !listed[name] || !strings.Contains(note, name+" (") {
			t.Errorf("%s is not named: list %v, note %q", name, listed[name], note)
		}
	}
}

func TestWhatIsMovedAsideAfterTheSnapshotIsNamed(t *testing.T) {
	s, _ := sqliteFern(t)
	move, back := aside(t, s.root, "certificate.pdf", "proof")
	note, list, err := savedWhile(t, s, &backupCopying, []string{"certificate.pdf", "proof/cert.pdf"}, move, back)
	if err != nil {
		t.Fatal(err)
	}
	namedIn(t, note, list, "certificate.pdf", "proof", "proof/cert.pdf")
}

// What a save at the same moment as another program's left is only in these folders, so a backup
// has to hold them, at the root too.
func TestSaveBackupHoldsEveryVersionOfAConflict(t *testing.T) {
	s, folder := sqliteFern(t)
	rel, err := filepath.Rel(s.root, folder)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{
		filepath.Join(previousDir, keptDir, ".gitignore-0a1b2c3d4e5f"),
		filepath.Join(rel, previousDir, keptDir, "notes-0a1b2c3d4e5f.md"),
		filepath.Join(rel, holdPrefix+"43", incomingDir, "notes.md"),
	}
	for _, name := range names {
		path := filepath.Join(s.root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), privateDirMode), os.WriteFile(path, []byte("theirs"), privateFileMode)); err != nil {
			t.Fatal(err)
		}
	}
	dest, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
	if said, err := s.BackupReport(dest); err != nil || said.String() != "" {
		t.Fatalf("note = %q, err = %v", said.String(), err)
	}
	if err := RestoreBackup(dest, restored); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if data, err := os.ReadFile(filepath.Join(restored, name)); err != nil || string(data) != "theirs" {
			t.Errorf("restored %s = %q, %v", name, data, err)
		}
	}
}

func TestAnOwnersFileNamedLikeATemporaryOneIsNamed(t *testing.T) {
	s, _ := sqliteFern(t)
	owners := []string{"mydocs/.meta-notes.txt", "mydocs/.meta-123", "sent.tmp-photos/certificate.pdf", "mydocs/sent.tmp-0a1b2c3d/page.txt", ".meta-notes"}
	move, back := aside(t, s.root, owners...)
	_, _, err := savedWhile(t, s, &backupListed, owners, move, back)
	// The last has a name that Rolecall keeps for itself, so it stops the backup.
	if err == nil || !strings.Contains(err.Error(), ".meta-notes: ") {
		t.Fatalf("err = %v", err)
	}
	move, back = aside(t, s.root, owners[:4]...)
	note, list, err := savedWhile(t, s, &backupListed, owners[:4], move, back)
	if err != nil {
		t.Fatal(err)
	}
	namedIn(t, note, list, owners[:4]...)
}

func TestOnlyRolecallsOwnLeftoversGoUnmentioned(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		want       bool
	}{
		{".meta-123", heldFile, true},
		{"profile/.meta-123", heldFile, true},
		{"jobs/SWE/fern/.meta-123", heldFile, true},
		{".rolecall-fetched/.meta-123", heldFile, true},
		{"mydocs/.meta-123", heldFile, false},
		{"profile/.meta-notes.txt", heldFile, false},
		{"profile/.meta-123", heldFolder, false},
		{"jobs/SWE/fern/sent.tmp-0a1b2c3d", heldFolder, true},
		{"jobs/SWE/fern/sent.tmp-0a1b2c3d/out/resume.pdf", heldFile, true},
		{"jobs/SWE/fern/sent.tmp-photos", heldFolder, false},
		{"jobs/SWE/fern/sent.tmp-0a1b2c3d", heldFile, false},
		{"sent.tmp-0a1b2c3d/certificate.pdf", heldFile, false},
		{"jobs/SWE/fern/photos/sent.tmp-0a1b2c3d", heldFolder, false},
		{"jobs/SWE/fern/photos/sent.tmp-0a1b2c3d/me.jpg", heldFile, false},
		{".rolecall-import-42", heldFolder, true},
		{".rolecall-import-42/workspace.json", heldFile, true},
		{".rolecall-import-mine", heldFolder, false},
		{".rolecall-lock", heldFile, true},
		{"mydocs/.rolecall-lock", heldFile, false},
		{"rolecall.sqlite-wal", heldFile, true},
		{".rolecall-original/rolecall.sqlite-journal", heldFile, true},
		{ActivityFile, heldFile, false},
		{FeedbackFile, heldFile, false},
	} {
		if got := leftover(seenEntry{name: c.name, kind: c.kind}); got != c.want {
			t.Errorf("leftover(%q, %s) = %v", c.name, c.kind, got)
		}
	}
}

func TestAFolderThatWasAFileForAMomentIsNotHeldWithoutAWord(t *testing.T) {
	s, _ := sqliteFern(t)
	proof := filepath.Join(s.root, "proof")
	move, back := aside(t, s.root, "proof")
	change := func() error { return errors.Join(move(), os.WriteFile(proof, []byte("for a moment"), privateFileMode)) }
	undo := func() error { return errors.Join(os.Remove(proof), back()) }
	note, list, err := savedWhile(t, s, &backupListed, []string{"proof/cert.pdf"}, change, undo)
	if err != nil {
		t.Fatal(err)
	}
	namedIn(t, note, list, "proof", "proof/cert.pdf")
}

// Such a backup is still known for an update backup, so that older ones are retired as before.
func TestAnUpdateBackupWithAFileUnderAFileIsStillKnown(t *testing.T) {
	s, _ := sqliteFern(t)
	proof := filepath.Join(s.root, "proof")
	if err := errors.Join(os.Mkdir(proof, privateDirMode), os.WriteFile(filepath.Join(proof, "cert.pdf"), []byte("mine"), privateFileMode)); err != nil {
		t.Fatal(err)
	}
	move, _ := aside(t, s.root, "proof")
	done := false
	backupListed = func() {
		if !done {
			done = true
			if err := errors.Join(move(), os.WriteFile(proof, []byte("for a moment"), privateFileMode)); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { backupListed = nil })
	made, err := s.BackupForUpdate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !isUpdateBackup(made.identity, made.path, made.path, false) {
		t.Error("the backup is not known")
	}
}

func TestALogMovedAsideDuringASaveBackupStopsIt(t *testing.T) {
	for _, name := range []string{ActivityFile, FeedbackFile} {
		t.Run(name, func(t *testing.T) {
			s, _ := sqliteFern(t)
			move, back := aside(t, s.root, name)
			_, _, err := savedWhile(t, s, &backupListed, []string{name}, move, back)
			if err == nil || !strings.Contains(err.Error(), name+": ") {
				t.Errorf("err = %v, want one that names %s", err, name)
			}
		})
	}
}

// An earlier backup is not used again for one of a folder that had more when the save started.
func TestAnEarlierBackupIsNotReusedWhenAFileWasMovedAside(t *testing.T) {
	beside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(beside, "workspace")
	if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "fixtures", "v0.11-workspace"))); err != nil {
		t.Fatal(err)
	}
	stopOnceAt(root, stepSaved)
	if s, err := OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("did not stop")
	}
	certificate := filepath.Join(root, "certificate.pdf")
	if err := os.WriteFile(certificate, []byte("mine"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	move, back := aside(t, root, "certificate.pdf")
	done := false
	HookOpening(beside, OpeningHooks{Step: func(_, at string) error {
		if at == stepDatabase && !done {
			done = true
			return move()
		}
		return nil
	}})
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := back(); err != nil {
		t.Fatal(err)
	}
	if got := s.FirstOpenBackup().NotHeld; len(got) != 1 || got[0].Path != "certificate.pdf" {
		t.Errorf("not held = %+v", got)
	}
}

// Rolecall writes nothing in a lock file.
func TestALockWithTextInItIsNotLeftOutSilently(t *testing.T) {
	for _, lock := range []string{lockFile, updateUseFile} {
		t.Run(lock, func(t *testing.T) {
			s, _ := sqliteFern(t)
			move, back := aside(t, s.root, lock)
			_, _, err := savedWhile(t, s, &backupListed, []string{lock}, move, back)
			if err == nil || !strings.Contains(err.Error(), lock+": it was moved") {
				t.Errorf("err = %v, want one that names %s", err, lock)
			}
		})
	}
}

// A first open with an Editor's or a sync program's temporary file, which is gone before it is
// copied, starts again, as it does for another change.
func TestAFirstOpenStartsAgainWhenATemporaryFileVanishes(t *testing.T) {
	for name, c := range map[string]struct {
		fixture, temporary string
		every              bool
	}{
		"in the Profile":    {"v0.11-workspace", "profile/.4913", false},
		"in an Application": {"v0.11-workspace", "jobs/SWE/fern/resume.md~", false},
		"in cv, at import":  {"old-releases/v0.7.4", "cv/.sync-0.tmp", false},
		// Rolecall builds sent/ only directly in an Application's folder.
		"like sent.tmp, deeper": {"v0.11-workspace", "jobs/SWE/fern/photos/sent.tmp-0a1b2c3d/me.jpg", false},
		"and another always":    {"v0.11-workspace", "profile/.4913", true},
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
			temporary := filepath.Join(root, filepath.FromSlash(c.temporary))
			write := func(path string) error {
				return errors.Join(os.MkdirAll(filepath.Dir(path), privateDirMode), os.WriteFile(path, []byte("swap"), privateFileMode))
			}
			if err := write(temporary); err != nil {
				t.Fatal(err)
			}
			tries := 0
			HookOpening(beside, OpeningHooks{Step: func(_, at string) error {
				if at != stepDatabase {
					return nil
				}
				tries++
				switch {
				case c.every:
					was := temporary
					temporary += "~"
					return errors.Join(os.Remove(was), write(temporary))
				case tries == 1:
					return os.Remove(temporary)
				}
				return nil
			}})
			s, err := OpenWorkspace(root)
			if c.every {
				if err == nil || !strings.Contains(err.Error(), "profile/.4913") || !strings.Contains(err.Error(), "Close the program") || tries != copyTries {
					t.Fatalf("tries = %d, err = %v", tries, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if told := s.FirstOpenBackup(); tries != 2 || len(told.NotHeld) != 0 {
				t.Errorf("tries = %d, not held = %+v", tries, told.NotHeld)
			}
		})
	}
}
