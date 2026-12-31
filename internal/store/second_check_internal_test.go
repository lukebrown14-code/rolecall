package store

import (
	"context"
	"crypto/rand"
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests hold what the second data safety check found (#704).

var checkedAt = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

// A sync program puts the database of a moment ago back while a move renames folders.
func TestAnOlderDatabaseDuringAMoveIsNoticed(t *testing.T) {
	moves := map[string]struct {
		during  string // the rename after which it comes
		prepare func(s *Store, folder string) error
		move    func(s *Store, folder string) error
	}{
		"as sent/ gets its name": {during: sentDir},
		"as an earlier sent/ goes aside, in the transaction": {
			during: sentEarlierPrefix + "2026-10-01",
			prepare: func(s *Store, folder string) error {
				if err := s.RecordSent(folder); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(folder, resumeFile), []byte("# Another resume\n"), 0o600)
			},
		},
		"as an Undo sets sent/ aside, in the transaction": {
			during: sentUndonePrefix + "2026-10-01",
			move: func(s *Store, folder string) error {
				r, err := s.Move(folder, StatusApplied, checkedAt)
				if err != nil {
					return err
				}
				_, err = s.UndoMove(folder, StatusDraft, checkedAt, s.SentAfter(folder, r))
				return err
			},
		},
	}
	for name, m := range moves {
		for _, saves := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("%s, after %d saves by another Rolecall", name, saves), func(t *testing.T) {
				mover, folder := lockBench(t)
				root := mover.root
				if _, err := mover.AppendStatus(folder, StatusDraft, checkedAt); err != nil {
					t.Fatal(err)
				}
				if m.prepare != nil {
					if err := m.prepare(mover, folder); err != nil {
						t.Fatal(err)
					}
				}
				older := readDatabase(t, root)
				if saves == 0 {
					if err := addToProfile(mover, "Mine"); err != nil {
						t.Fatal(err)
					}
				}
				peer := openCopy(t, root)
				for i := range saves {
					if err := addToProfile(peer, fmt.Sprint("Line ", i)); err != nil {
						t.Fatal(err)
					}
				}
				replaced := false
				mover.files = brokenDisk{says: func(step, path string) error {
					if step == "renamed" && filepath.Base(path) == m.during && !replaced {
						replaced = true
						overwrite(t, root, older)
					}
					return nil
				}}
				move := m.move
				if move == nil {
					move = func(s *Store, folder string) error {
						_, err := s.Move(folder, StatusApplied, checkedAt)
						return err
					}
				}
				err := move(mover, folder)
				mover.files = nil
				if !replaced {
					t.Fatalf("the test did not reach the rename: %v", err)
				}
				if !errors.Is(err, ErrReplacedMeanwhile) {
					t.Errorf("err = %v", err)
				}
				savesNothing(t, mover, root)
			})
		}
	}
}

// A copy from another computer with as many changes as there were here, while a transaction is open.
func TestAnotherDatabaseBeforeACommitIsNotMixedWithThisOne(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	other := elsewhere(t, root, "Their")
	if err := addToProfile(s, "Mine"); err != nil {
		t.Fatal(err)
	}
	err := s.exclusively(func(s *Store) error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.Exec("UPDATE applications SET next_what='Mine',revision=revision+1"); err != nil {
			return err
		}
		overwrite(t, root, other)
		return tx.Commit()
	})
	if !errors.Is(err, ErrReplacedMeanwhile) {
		t.Errorf("err = %v", err)
	}
	if string(readDatabase(t, root)) != string(other) {
		t.Error("the other database was written to")
	}
	savesNothing(t, s, root)
}

// Nothing but the time of the file changed, or another program wrote to it as SQLite lets it.
func TestAHealthyDatabaseIsCommittedTo(t *testing.T) {
	for name, disturb := range map[string]func(t *testing.T, root string){
		"its time changed": func(t *testing.T, root string) { overwrite(t, root, readDatabase(t, root)) },
	} {
		t.Run(name, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			for i := range 3 {
				err := s.exclusively(func(s *Store) error {
					tx, err := s.db.Begin()
					if err != nil {
						return err
					}
					defer func() { _ = tx.Rollback() }()
					if _, err := tx.Exec("UPDATE applications SET next_what=?,revision=revision+1", fmt.Sprint("Step ", i)); err != nil {
						return err
					}
					disturb(t, root)
					return tx.Commit()
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := addToProfile(s, strings.Repeat("Mine ", 3)); err != nil {
				t.Error(err)
			}
		})
	}
}

// lastFlushFails is a disk on which the last flush of the commits that fail says fails: SQLite then
// gives an error for a change that is in the database.
func lastFlushFails(t *testing.T, fail func(commit int) bool) (mend func()) {
	t.Helper()
	commits := 0
	mend = SetCommitForTest(func(tx driver.Tx, wrote func() bool) error {
		err := tx.Commit()
		if err != nil || !wrote() {
			return err
		}
		if commits++; fail(commits) {
			return syscall.EIO
		}
		return nil
	})
	t.Cleanup(mend)
	return mend
}

func every(int) bool { return true }

func isNamed(t *testing.T, folder, name string) bool {
	t.Helper()
	there, err := lexists(filepath.Join(folder, name))
	if err != nil {
		t.Fatal(err)
	}
	return there
}

func statusOf(t *testing.T, s *Store, folder string) string {
	t.Helper()
	a, err := s.Rescan(folder)
	if err != nil || a == nil || a.Malformed != nil {
		t.Fatalf("%+v, %v", a, err)
	}
	return a.Status
}

// saidUnconfirmed checks that err says the change was made, and that the disk did not confirm it.
func saidUnconfirmed(t *testing.T, what string, err error) {
	t.Helper()
	if !Made(err) || !strings.Contains(err.Error(), "the disk did not confirm it") {
		t.Errorf("%s: err = %v", what, err)
	}
}

func TestAMoveWhoseLastFlushFailsIsMadeAndSaysSo(t *testing.T) {
	s, folder := lockBench(t)
	if _, err := s.AppendStatus(folder, StatusDraft, checkedAt); err != nil {
		t.Fatal(err)
	}
	lastFlushFails(t, every)
	r, err := s.Move(folder, StatusApplied, checkedAt)
	saidUnconfirmed(t, "the move", err)
	if status := statusOf(t, s, folder); !r.Wrote || !r.MadeSent || status != StatusApplied || !isNamed(t, folder, sentDir) {
		t.Errorf("%+v, %s, sent/ %v", r, status, isNamed(t, folder, sentDir))
	}
	wrote, err := s.UndoMove(folder, StatusDraft, checkedAt, s.SentAfter(folder, r))
	saidUnconfirmed(t, "its Undo", err)
	if status := statusOf(t, s, folder); !wrote || status != StatusDraft || isNamed(t, folder, sentDir) || !isNamed(t, folder, sentUndonePrefix+"2026-10-01") {
		t.Errorf("wrote %v, %s, sent/ %v", wrote, status, isNamed(t, folder, sentDir))
	}
}

// The first of a write's commits is not confirmed. What follows it is done, and the last one counts.
func TestAWriteGoesOnAfterAnUnconfirmedCommit(t *testing.T) {
	for name, fail := range map[string]func(int) bool{"the first": func(n int) bool { return n == 1 }, "every": every} {
		t.Run(name, func(t *testing.T) {
			s, folder := lockBench(t)
			lastFlushFails(t, fail)
			err := s.exclusively(func(s *Store) error {
				if _, err := s.AppendStatus(folder, StatusDraft, checkedAt); err != nil {
					return err
				}
				return addToProfile(s, "Mine")
			})
			if name == "every" {
				saidUnconfirmed(t, name, err)
			} else if err != nil {
				t.Error(err)
			}
			if statusOf(t, s, folder) != StatusDraft || !profileHas(t, s.root, "Mine") {
				t.Error("the write stopped half way")
			}
		})
	}
}

func TestSavesWhoseLastFlushFailsAreMadeAndSaySo(t *testing.T) {
	saves := map[string]func(t *testing.T, s *Store, folder string) (made bool, err error){
		"a Status": func(_ *testing.T, s *Store, folder string) (bool, error) {
			return s.AppendStatus(folder, StatusDraft, checkedAt)
		},
		"a Profile": func(t *testing.T, s *Store, _ string) (bool, error) {
			err := addToProfile(s, "Mine")
			return profileHas(t, s.root, "Mine"), err
		},
		"a Profile file": func(_ *testing.T, s *Store, _ string) (bool, error) {
			edit, err := s.WriteProfileFile("projects.md", "Shipped a parser.\n", "")
			return edit.Changed(), err
		},
		"a setting": func(_ *testing.T, s *Store, _ string) (bool, error) {
			err := s.SetSearchArea([]string{"Leeds"}, RemoteNo)
			settings, readErr := s.Settings()
			return settings.Remote == RemoteNo && readErr == nil, err
		},
	}
	for name, save := range saves {
		t.Run(name, func(t *testing.T) {
			s, folder := lockBench(t)
			mend := lastFlushFails(t, every)
			made, err := save(t, s, folder)
			saidUnconfirmed(t, name, err)
			if !made {
				t.Error("the change is not told")
			}
			// Nothing may count on it until a later commit has flushed the journal.
			if err := s.confirmRecords(); !errors.Is(err, ErrNotDurable) {
				t.Errorf("confirmRecords = %v", err)
			}
			mend()
			if _, err := s.AppendStatus(folder, StatusShortlisted, checkedAt); err != nil {
				t.Error(err)
			}
			if err := s.confirmRecords(); err != nil {
				t.Errorf("confirmRecords after a later save = %v", err)
			}
		})
	}
}

// A commit that SQLite undid is an error as before.
func TestACommitThatWasNotMadeIsNotCalledMade(t *testing.T) {
	s, folder := lockBench(t)
	if _, err := s.AppendStatus(folder, StatusDraft, checkedAt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetCommitForTest(func(tx driver.Tx, _ func() bool) error { return errors.Join(syscall.EIO, tx.Rollback()) }))
	r, err := s.Move(folder, StatusApplied, checkedAt)
	if err == nil || Made(err) || r.Wrote || statusOf(t, s, folder) != StatusDraft || isNamed(t, folder, sentDir) {
		t.Errorf("%+v, %v, %s, sent/ %v", r, err, statusOf(t, s, folder), isNamed(t, folder, sentDir))
	}
}

// A backup is complete once its last check has passed. Stopped before that, it is refused.
func TestABackupStoppedAtAnyStepIsWholeOrRefused(t *testing.T) {
	backups := map[string]func(s *Store, dest string) error{
		"Save backup": func(s *Store, dest string) error { return s.Backup(dest) },
		"update backup": func(s *Store, _ string) error {
			_, err := s.BackupForUpdate(context.Background())
			return err
		},
	}
	for kind, backup := range backups {
		t.Run(kind, func(t *testing.T) {
			root := databaseCopy(t)
			s := openCopy(t, root)
			beside, stops := besideWorkspace(t, root), t.TempDir()
			made := func() []string {
				return slices.DeleteFunc(namesBeside(t, beside, ""), func(name string) bool {
					return name == filepath.Base(root) || strings.HasPrefix(name, ".rolecall-")
				})
			}
			checked := map[string]bool{} // whether each stop came after the last check
			published := false
			stop := func(at string) {
				for _, name := range made() {
					copied := filepath.Join(stops, fmt.Sprint(len(checked), " ", at))
					if err := os.CopyFS(copied, os.DirFS(filepath.Join(beside, name))); err != nil {
						t.Error(err)
					}
					checked[copied] = published
				}
			}
			HookOpening(beside, OpeningHooks{
				Step: func(_, at string) error {
					stop(at)
					published = published || at == stepPublished
					return nil
				},
				Sync: func(path string) error { stop("flush"); return nil },
			})
			if err := backup(s, filepath.Join(beside, "backup")); err != nil {
				t.Fatal(err)
			}
			HookOpening(beside, OpeningHooks{})
			refused, whole := 0, 0
			for stopped, after := range checked {
				err := RestoreBackup(stopped, filepath.Join(t.TempDir(), "restored"))
				switch {
				case errors.Is(err, errBackupAside) && !after:
					refused++
				case err == nil && after:
					whole++
				default:
					t.Errorf("%s: restore = %v", filepath.Base(stopped), err)
				}
			}
			if refused == 0 || whole == 0 {
				t.Errorf("%d stops before the last check, %d after it", refused, whole)
			}
			names := made()
			if len(names) != 1 {
				t.Fatalf("backups: %q", names)
			}
			good := filepath.Join(beside, names[0])
			if left, _ := filepath.Glob(filepath.Join(good, backupSeal+".*")); len(left) != 0 {
				t.Errorf("left in the backup: %q", left)
			}
			if err := RestoreBackup(good, filepath.Join(t.TempDir(), "restored")); err != nil {
				t.Errorf("the backup: %v", err)
			}
			// Put aside, and stopped before its seal was written over.
			aside := filepath.Join(beside, asidePrefix+rand.Text()+"-backup")
			if err := os.Rename(good, aside); err != nil {
				t.Fatal(err)
			}
			if err := RestoreBackup(aside, filepath.Join(t.TempDir(), "restored")); !errors.Is(err, errBackupAside) {
				t.Errorf("a backup put aside: restore = %v", err)
			}
		})
	}
}

// The seal is in place, and the disk does not confirm it.
func TestABackupWhoseSealIsNotConfirmedIsPutAside(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	beside := besideWorkspace(t, root)
	dest := filepath.Join(beside, "backup")
	HookOpening(beside, OpeningHooks{Sync: func(path string) error {
		if path == dest {
			return syscall.EIO
		}
		return nil
	}})
	if err := s.Backup(dest); !errors.Is(err, syscall.EIO) || !strings.Contains(err.Error(), asidePrefix) {
		t.Errorf("err = %v", err)
	}
	aside := namesBeside(t, beside, asidePrefix)
	if len(aside) != 1 {
		t.Fatalf("beside the Workspace: %q", namesBeside(t, beside, ""))
	}
	good := filepath.Join(beside, "renamed")
	if err := os.Rename(filepath.Join(beside, aside[0]), good); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(good, filepath.Join(t.TempDir(), "restored")); !errors.Is(err, errBackupAside) {
		t.Errorf("restore = %v", err)
	}
}

// diskSays stands in for the disk of a copy: says gives what it answers for each name there.
func diskSays(t *testing.T, says func(op, name string) error) {
	t.Helper()
	storing = func(op, target string) error {
		if err := says(op, filepath.Base(target)); err != nil {
			return &os.PathError{Op: op, Path: target, Err: err}
		}
		return nil
	}
	t.Cleanup(func() { storing = nil })
}

// asExFAT is a disk that takes no "?" in a name, keeps no two names apart by capitals only and
// stores no file called film.mov.
func asExFAT(t *testing.T) {
	t.Helper()
	here := map[string]string{}
	storing = func(op, target string) error {
		name := filepath.Base(target)
		as, taken := here[strings.ToLower(target)]
		switch {
		case strings.Contains(name, "?"):
			return &os.PathError{Op: op, Path: target, Err: syscall.EINVAL}
		case op == opWrite && name == "film.mov":
			return &os.PathError{Op: op, Path: target, Err: syscall.EFBIG}
		case taken && as != target:
			return &os.PathError{Op: op, Path: target, Err: os.ErrExist}
		}
		here[strings.ToLower(target)] = target
		return nil
	}
	t.Cleanup(func() { storing = nil })
}

func TestABackupNamesWhatItsDiskCannotStore(t *testing.T) {
	unstored := map[string]string{ // and why each is not held
		"What next?.txt": noSuchName, "Ideas?": noSuchName, "Ideas?/later": noFolder, "Ideas?/later/note.md": noFolder,
		"film.mov": tooLarge, "trips": sameName, "trips/a.md": noFolder,
	}
	root := databaseCopy(t)
	for _, name := range []string{"Ideas?/later/note.md", "TRIPS/b.md", "trips/a.md", "What next?.txt", "film.mov", "plain.txt"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(name), 0o600)); err != nil {
			t.Skipf("this disk cannot store %s either: %v", name, err)
		}
	}
	if text, _ := os.ReadFile(filepath.Join(root, "TRIPS", "a.md")); text != nil {
		t.Skip("this disk does not keep TRIPS and trips apart either")
	}
	s := openCopy(t, root)
	for kind, backup := range map[string]func(dest string) (string, error){
		"Save backup": func(dest string) (string, error) {
			note, err := s.BackupReport(dest)
			for name, why := range unstored {
				if !strings.Contains(note.String(), name+" ("+why+")") {
					t.Errorf("the note does not name %s: %s", name, note)
				}
			}
			return dest, err
		},
		"update backup": func(string) (string, error) {
			made, err := s.BackupForUpdate(context.Background())
			if err == nil && !isUpdateBackup(made.identity, made.path, made.path, false) {
				t.Error("the update backup is not known as one")
			}
			return made.path, err
		},
	} {
		t.Run(kind, func(t *testing.T) {
			tries := 0
			backupListed = func() { tries++ }
			t.Cleanup(func() { backupListed = nil })
			asExFAT(t)
			dest, err := backup(filepath.Join(t.TempDir(), "backup"))
			if err != nil {
				t.Fatal(err)
			}
			storing = nil
			if tries != 1 {
				t.Errorf("copied %d times", tries)
			}
			restored := filepath.Join(t.TempDir(), "restored")
			report, err := RestoreBackupReport(dest, restored)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, n := range report.NotHeld {
				got[n.Path] = n.Why
			}
			if !maps.Equal(got, unstored) {
				t.Errorf("not held: %v", got)
			}
			for _, name := range []string{"plain.txt", "TRIPS/b.md"} {
				if text, err := os.ReadFile(filepath.Join(restored, filepath.FromSlash(name))); string(text) != name {
					t.Errorf("%s = %q, %v", name, text, err)
				}
			}
			if _, err := os.Lstat(filepath.Join(restored, "TRIPS", "a.md")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("trips/a.md came back in TRIPS: %v", err)
			}
		})
	}
}

// What Rolecall needs must be in a backup, so one that its disk cannot store stops it.
func TestABackupStopsAtARecordThatItsDiskCannotStore(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	diskSays(t, func(_, name string) error {
		if name == resumeFile {
			return syscall.EINVAL
		}
		return nil
	})
	dest := filepath.Join(t.TempDir(), "backup")
	err := s.Backup(dest)
	if err == nil || !strings.Contains(err.Error(), resumeFile+": "+noSuchName+". Save the backup on another disk") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a backup is there: %v", err)
	}
}

func TestARestoreToAFullDiskSaysSo(t *testing.T) {
	s := openCopy(t, databaseCopy(t))
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	restore := func() error { return RestoreBackup(backup, filepath.Join(t.TempDir(), "restored")) }
	says := func(t *testing.T, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "damaged") {
			t.Errorf("err = %v", err)
		}
	}
	for _, op := range []string{opMkdir, opOpen, opWrite} {
		t.Run(op, func(t *testing.T) {
			full := syscall.ENOSPC
			diskSays(t, func(at, name string) error {
				if at == op {
					return full
				}
				return nil
			})
			says(t, restore(), "is full, so nothing was restored")
			full = syscall.EDQUOT
			says(t, restore(), "is full, so nothing was restored")
			full = syscall.EIO
			says(t, restore(), "could not be written")
		})
	}
	if !diskFull(fmt.Errorf("check: %w", sqliteFull(t))) {
		t.Error("what SQLite says of a full disk is not known")
	}
	// What is wrong with the backup is still said so.
	if err := os.WriteFile(filepath.Join(backup, databaseName), []byte("cut short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restore(); err == nil || !strings.Contains(err.Error(), "damaged or incomplete") {
		t.Errorf("a damaged backup: err = %v", err)
	}
}

// The change is saved, and only the look after it fails.
func TestADiskThatFailsAfterASaveIsNotAnotherDatabase(t *testing.T) {
	root := databaseCopy(t)
	s := openCopy(t, root)
	path := filepath.Join(root, databaseName)
	save := func(then func() error) error {
		return s.exclusively(func(s *Store) error {
			_, err := s.db.Exec("UPDATE applications SET next_what='Mine',revision=revision+1")
			return errors.Join(err, then())
		})
	}
	touched := func() error { return os.Chtimes(path, checkedAt, checkedAt) }
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	err := save(func() error {
		err := errors.Join(touched(), os.Chmod(path, 0))
		if f, openErr := os.Open(path); openErr == nil {
			_ = f.Close()
			t.Skip("this user can read every file")
		}
		return err
	})
	if err != nil || s.DatabaseReplaced() {
		t.Errorf("err = %v, replaced %v", err, s.DatabaseReplaced())
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := save(touched); err != nil {
		t.Errorf("the next save: %v", err)
	}
	if notOurs(sqliteFull(t)) {
		t.Error("a full disk is taken for another database")
	}
	// Cut short, it is no longer the one that was saved to.
	if err := save(func() error { return os.Truncate(path, 5000) }); !errors.Is(err, ErrReplacedMeanwhile) {
		t.Errorf("cut short: err = %v", err)
	}
}

// Another Rolecall stopped while it saved files here, and this one has been open since before that.
func TestAMoveToAppliedFirstSettlesWhatAStoppedProgramLeft(t *testing.T) {
	for name, freeze := range map[string]func(s *Store, folder string) error{
		"a move": func(s *Store, folder string) error {
			_, err := s.Move(folder, StatusApplied, checkedAt)
			return err
		},
		"a copy of what was sent": func(s *Store, folder string) error { return s.RecordSent(folder) },
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := lockBench(t)
			if _, err := s.AppendStatus(folder, StatusDraft, checkedAt); err != nil {
				t.Fatal(err)
			}
			const hold, resume, attached = holdPrefix + "7/", "# My resume\n", attachedDir + "/resume/"
			if err := os.RemoveAll(filepath.Join(folder, resumeFile)); err != nil {
				t.Fatal(err)
			}
			writeUnder(t, folder, map[string]string{
				hold + resumeFile: resume, hold + "incoming/" + resumeFile: "# Not saved\n",
				attached + hold + "Mine.pdf": "a PDF", attached + hold + "incoming/Mine.pdf": "another PDF",
			})
			if err := freeze(s, folder); err != nil {
				t.Fatal(err)
			}
			holdsText(t, filepath.Join(folder, resumeFile), resume)
			holdsText(t, filepath.Join(folder, sentDir, resumeFile), resume)
			holdsText(t, filepath.Join(folder, sentDir, filepath.FromSlash(attached), "Mine.pdf"), "a PDF")
			if notes := s.NewPrivacyNotes(); !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, keptDir) }) {
				t.Errorf("the Owner is told %q", notes)
			}
		})
	}
}
