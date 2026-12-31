package store_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// A move to Applied and its Undo change a folder and the database, so Rolecall can stop
// between the two (#675). These open what each stop leaves.

const (
	firstResume  = "the resume as first sent"
	secondResume = "the resume as sent later"
)

var stopDay = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

// stopFS is the OS, copying the Workspace at root as it is before and after each change: what
// Rolecall leaves when it stops there.
type stopFS struct {
	t     *testing.T
	root  string
	stops *[]stop
}

type stop struct{ name, root string }

func (f stopFS) stop(name string) {
	f.t.Helper()
	to := filepath.Join(f.t.TempDir(), "stopped")
	copyWorkspace(f.t, f.root, to)
	*f.stops = append(*f.stops, stop{fmt.Sprintf("%02d %s", len(*f.stops), name), to})
}

func (f stopFS) around(name string, change func() error) error {
	f.stop("before " + name)
	err := change()
	f.stop("after " + name)
	return err
}

func (f stopFS) CreateTemp(dir, pattern string) (file store.AtomicFile, err error) {
	err = f.around("making a file", func() (err error) { file, err = os.CreateTemp(dir, pattern); return err })
	return file, err
}
func (f stopFS) Rename(from, to string) error {
	return f.around("naming "+filepath.Base(to), func() error { return os.Rename(from, to) })
}
func (f stopFS) Remove(p string) error {
	return f.around("removing a file", func() error { return os.Remove(p) })
}
func (f stopFS) MkdirAll(p string, mode os.FileMode) error {
	return f.around("making folders", func() error { return os.MkdirAll(p, mode) })
}
func (f stopFS) Mkdir(p string, mode os.FileMode) error {
	return f.around("making a folder", func() error { return os.Mkdir(p, mode) })
}
func (f stopFS) RemoveAll(p string) error {
	return f.around("removing a folder", func() error { return os.RemoveAll(p) })
}
func (f stopFS) SyncDir(string) error { f.stop("at a flush"); return nil }

// copyWorkspace copies the Workspace at from, with a journal that SQLite has open, to to.
func copyWorkspace(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o700)
		}
		if d.Name() == ".rolecall-lock" {
			return nil // held, and Windows lets no one read it
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// roleIn is the one Application's folder in the Workspace at root.
func roleIn(root string) string { return filepath.Join(root, "jobs", "SWE", "role") }

// recoveryWorkspace is a Workspace with an Application at status that has a resume.
func recoveryWorkspace(t *testing.T, status string) string {
	t.Helper()
	root, folder := sentWorkspace(t, map[string]string{"resume.md": firstResume})
	meta := strings.Replace(sentDraftMeta, "status: Draft", "status: "+status, 1)
	if err := os.WriteFile(filepath.Join(folder, "meta.yml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	importWorkspace(t, root)
	return root
}

func roleNow(t *testing.T, s *store.Store, root string) store.Application {
	t.Helper()
	a, err := s.Rescan(roleIn(root))
	if err != nil || a == nil || a.Malformed != nil {
		t.Fatalf("Rescan = %+v, %v", a, err)
	}
	return *a
}

// sentCopies is the resume in each folder a sent copy can be in, by that folder's name.
func sentCopies(t *testing.T, root string) map[string]string {
	t.Helper()
	copies := map[string]string{}
	for _, pattern := range []string{"sent", "sent.un*"} {
		dirs, err := filepath.Glob(filepath.Join(roleIn(root), pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range dirs {
			data, err := os.ReadFile(filepath.Join(dir, "resume.md"))
			if err != nil {
				t.Fatal(err)
			}
			copies[filepath.Base(dir)] = string(data)
		}
	}
	return copies
}

func backupWorks(t *testing.T, s *store.Store) {
	t.Helper()
	if err := s.Backup(filepath.Join(t.TempDir(), "backup")); err != nil {
		t.Errorf("Backup: %v", err)
	}
}

// sentIs checks sent/ through the Store, which refuses a copy that is not the recorded one.
func sentIs(t *testing.T, s *store.Store, root, want string) {
	t.Helper()
	if got, err := s.ReadText(roleIn(root), "sent/resume.md"); err != nil || string(got) != want {
		t.Errorf("sent/resume.md = %q, %v; want %q", got, err, want)
	}
}

// recovers opens a Workspace that Rolecall stopped in, twice, and checks that the sent copy is
// what was sent, now and after a later move to Applied, that backups work and no copy is lost.
func recovers(t *testing.T, root string) {
	t.Helper()
	before := sentCopies(t, root)
	s := openWorkspace(t, root)
	settled := sentCopies(t, root)
	for name, text := range before {
		if !slices.Contains(mapValues(settled), text) {
			t.Errorf("the copy in %s is lost: %v", name, settled)
		}
	}
	backupWorks(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openWorkspace(t, root)
	if again := sentCopies(t, root); !equalTree(again, settled) {
		t.Errorf("a second open changed %v to %v", settled, again)
	}
	if roleNow(t, s, root).Status == store.StatusApplied {
		sentIs(t, s, root, firstResume)
		return
	}
	if _, there := settled["sent"]; there {
		t.Errorf("sent/ is there and the Application is not Applied: %v", settled)
	}
	if err := s.WriteDocument(roleIn(root), "resume.md", []byte(secondResume)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sentIs(t, s, root, secondResume)
	backupWorks(t, s)
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestAMoveToAppliedAndItsUndoRecoverFromEveryStop(t *testing.T) {
	t.Parallel()
	for _, status := range []string{store.StatusDraft, store.StatusLead, store.StatusRejected} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, status)
			var stops []stop
			files := stopFS{t: t, root: root, stops: &stops}
			s, err := store.OpenWithFileSystem(root, files)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			// One time for all, as two moves can share a second.
			session := tracker.NewSession(s, func() time.Time { return stopDay })
			for range 2 {
				if r, err := session.Move(roleNow(t, s, root), store.StatusApplied, tracker.MoveOptions{Force: true}); err != nil || !r.MadeSent {
					t.Fatalf("Move = %+v, %v", r, err)
				}
				files.stop("moved")
				if r, err := session.Undo(); err != nil || !r.Items[0].SentSetAside {
					t.Fatalf("Undo = %+v, %v", r, err)
				}
				files.stop("undone")
			}
			if len(stops) < 20 {
				t.Fatalf("only %d stops", len(stops))
			}
			for _, at := range stops {
				t.Run(at.name, func(t *testing.T) { recovers(t, at.root) })
			}
		})
	}
}

// movedAndTakenBack leaves the record of a move to Applied and its Undo with sent/ still there:
// where an earlier Rolecall stopped in Undo before it renamed sent/.
func movedAndTakenBack(t *testing.T, root string) {
	t.Helper()
	s := openWorkspace(t, root)
	defer func() { _ = s.Close() }()
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendStatus(roleIn(root), store.StatusDraft, stopDay.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func renameSent(t *testing.T, root, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(roleIn(root), from), filepath.Join(roleIn(root), to)); err != nil {
		t.Fatal(err)
	}
}

// What earlier Rolecalls left, and what a power cut can: a rename lost although the record of it
// was kept.
func TestStoppedMovesAreRepairedOnOpen(t *testing.T) {
	t.Parallel()
	const undone = "sent.undone-2026-10-01"
	for name, leave := range map[string]func(t *testing.T, root string){
		"undo stopped before the rename": movedAndTakenBack,
		"undo stopped after the rename": func(t *testing.T, root string) {
			movedAndTakenBack(t, root)
			renameSent(t, root, "sent", undone)
		},
		"undo stopped, then a new Status": func(t *testing.T, root string) {
			movedAndTakenBack(t, root)
			s := openWorkspaceUnsettled(t, root)
			if _, err := s.AppendStatus(roleIn(root), store.StatusShortlisted, stopDay.Add(2*time.Minute)); err != nil {
				t.Fatal(err)
			}
		},
		"undo recorded, rename lost": func(t *testing.T, root string) {
			s := openWorkspace(t, root)
			if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.UndoMove(roleIn(root), store.StatusDraft, stopDay, true); err != nil {
				t.Fatal(err)
			}
			renameSent(t, root, undone, "sent")
		},
		"move recorded, rename lost": func(t *testing.T, root string) {
			s := openWorkspace(t, root)
			if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
				t.Fatal(err)
			}
			renameSent(t, root, "sent", "sent.tmp-0a1b2c3d")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			leave(t, root)
			recovers(t, root)
		})
	}
}

// openWorkspaceUnsettled opens a Workspace without the repair an ordinary open makes.
func openWorkspaceUnsettled(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWithFileSystem(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// An earlier Rolecall that stopped after Undo's rename then recorded the next sent/ under the
// first one's digests, so neither could be backed up nor the new one opened.
func TestASentCopyMadeAfterAStoppedUndoCanBeOpened(t *testing.T) {
	t.Parallel()
	const undone = "sent.undone-2026-10-01"
	root := recoveryWorkspace(t, store.StatusDraft)
	movedAndTakenBack(t, root)
	folder, again := roleIn(root), stopDay.Add(time.Hour)
	renameSent(t, root, "sent", undone)
	manifest := fmt.Sprintf("schema: 1\nat: %s\nfiles:\n  - {path: \"resume.md\", bytes: %d}\n", again.Format(time.RFC3339), len(secondResume))
	if err := errors.Join(os.Mkdir(filepath.Join(folder, "sent"), 0o700),
		os.WriteFile(filepath.Join(folder, "sent", "resume.md"), []byte(secondResume), 0o600),
		os.WriteFile(filepath.Join(folder, "sent", "manifest.yml"), []byte(manifest), 0o600)); err != nil {
		t.Fatal(err)
	}
	old := openWorkspaceUnsettled(t, root)
	if _, err := old.AppendStatus(folder, store.StatusApplied, again); err != nil {
		t.Fatal(err)
	}
	if _, err := old.ReadText(folder, "sent/resume.md"); err == nil {
		t.Fatal("this is not the state an earlier Rolecall left")
	}
	s := openWorkspace(t, root)
	sentIs(t, s, root, secondResume)
	backupWorks(t, s)
	if got, want := sentCopies(t, root), map[string]string{"sent": secondResume, undone: firstResume}; !equalTree(got, want) {
		t.Errorf("copies = %v, want %v", got, want)
	}
}

// The Owner is told of a copy no finished move owns, until they say they know, by any program
// that opens the Workspace; it can be read; and a repaired Workspace says nothing.
func TestTheOwnerIsToldOfACopySetAside(t *testing.T) {
	t.Parallel()
	const said = "set it aside"
	root := recoveryWorkspace(t, store.StatusDraft)
	movedAndTakenBack(t, root)
	first := openWorkspace(t, root)
	name := "sent.unfinished-" + time.Now().Format(time.DateOnly)
	for _, s := range []*store.Store{first, openWorkspace(t, root)} {
		if note := withText(s.NewPrivacyNotes(), said); !strings.Contains(note, "SWE/role/"+name) {
			t.Errorf("notes = %q", s.NewPrivacyNotes())
		}
		if got, err := s.ReadText(roleIn(root), name+"/resume.md"); err != nil || string(got) != firstResume {
			t.Errorf("the copy reads %q, %v", got, err)
		}
	}
	if err := first.DismissPrivacyNotes(); err != nil {
		t.Fatal(err)
	}
	if note := withText(openWorkspace(t, root).NewPrivacyNotes(), said); note != "" {
		t.Errorf("said again: %s", note)
	}
}

// What a finished move or the Owner's own choice left stays: a copy still owned, one from before
// manifests, and one of an Application that went on after it was sent.
func TestOpeningLeavesAnOwnedSentCopyAlone(t *testing.T) {
	t.Parallel()
	for name, statuses := range map[string][]string{
		"applied":                      {store.StatusApplied},
		"interviewing":                 {store.StatusApplied, store.StatusInterviewing},
		"back to Draft, but sent":      {store.StatusApplied, store.StatusInterviewing, store.StatusDraft},
		"taken back, then interviewed": {store.StatusApplied, store.StatusDraft, store.StatusInterviewing},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			s := openWorkspace(t, root)
			for i, status := range statuses {
				if _, err := s.Move(roleIn(root), status, stopDay.Add(time.Duration(i)*time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			s = openWorkspace(t, root)
			sentIs(t, s, root, firstResume)
			if notes := s.PrivacyNotes(); len(notes) != 0 {
				t.Errorf("notes = %q", notes)
			}
		})
	}
	root, folder := sentWorkspace(t, map[string]string{"resume.md": "new", "sent/resume.md": firstResume})
	importWorkspace(t, root)
	s := openWorkspace(t, root)
	sentIs(t, s, root, firstResume)
	if _, err := s.Move(folder, store.StatusApplied, stopDay); err != nil {
		t.Fatal(err)
	}
	sentIs(t, s, root, firstResume)
}

// The Undo of a move away from Applied brings back the copy that an open meanwhile set aside.
func TestUndoToAppliedBringsItsSentCopyBack(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	s := openWorkspace(t, root)
	now := stopDay
	session := tracker.NewSession(s, func() time.Time { now = now.Add(time.Minute); return now })
	for _, status := range []string{store.StatusApplied, store.StatusDraft} {
		if _, err := session.Move(roleNow(t, s, root), status, tracker.MoveOptions{Force: true}); err != nil {
			t.Fatal(err)
		}
	}
	if copies := sentCopies(t, openRoot(t, root)); copies["sent"] != "" {
		t.Fatalf("copies = %v", copies)
	}
	if _, err := session.Undo(); err != nil {
		t.Fatal(err)
	}
	sentIs(t, s, root, firstResume)
	backupWorks(t, s)
	sentIs(t, openWorkspace(t, root), root, firstResume)
}

func openRoot(t *testing.T, root string) string {
	t.Helper()
	openWorkspace(t, root)
	return root
}

// A stop while Rolecall runs on, in another program, is put right by the next move to Applied and
// does not stop a browser submission.
func TestALeftoverSentStopsNoMoveOrSubmission(t *testing.T) {
	t.Parallel()
	const pdf = "%PDF-1.7\nfictional\n%%EOF"
	for name, send := range map[string]func(s *store.Store, folder string) error{
		"move": func(s *store.Store, folder string) error {
			r, err := s.MoveWithID(folder, store.StatusApplied, stopDay, "REF-1")
			if err == nil && !r.MadeSent {
				err = fmt.Errorf("kept the leftover: %+v", r)
			}
			return err
		},
		"browser submission": func(s *store.Store, folder string) error {
			sub, err := s.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare", AttachedResume: true, AttachedLetter: true})
			if err == nil && sub.State != store.SubmissionPrepared {
				err = fmt.Errorf("state %q", sub.State)
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			s, folder := openWorkspace(t, root), roleIn(root)
			for _, document := range []string{store.AttachedResume, store.AttachedCoverLetter} {
				slot, err := store.ApplicationSlot(folder, document)
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err := s.Attach(slot, upload(t, document+".pdf", pdf), ""); err != nil {
					t.Fatal(err)
				}
			}
			if err := errors.Join(os.Mkdir(filepath.Join(folder, "sent"), 0o700),
				os.WriteFile(filepath.Join(folder, "sent", "resume.md"), []byte(secondResume), 0o600)); err != nil {
				t.Fatal(err)
			}
			if err := send(s, folder); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(mapValues(sentCopies(t, root)), secondResume) {
				t.Error("the leftover is lost")
			}
			if withText(s.NewPrivacyNotes(), "set it aside") == "" {
				t.Error("the Owner is not told")
			}
		})
	}
}

// Programs that open at once repair once.
func TestOpeningAtOnceRepairsOnce(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	movedAndTakenBack(t, root)
	const programs = 6
	errs := make(chan error, programs)
	for range programs {
		go func() {
			s, err := store.OpenWorkspace(root)
			if err == nil {
				err = s.Close()
			}
			errs <- err
		}()
	}
	for range programs {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if copies := sentCopies(t, root); len(copies) != 1 || copies["sent"] != "" {
		t.Errorf("copies = %v", copies)
	}
	recovers(t, root)
}

// A database that refuses the change only at the end, after the folder was renamed, leaves both
// as they were.
func TestACommitThatFailsPutsTheSentCopyBack(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	s, db := openWorkspace(t, root), sqliteDB(t, root)
	refuse := func() {
		t.Helper()
		if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS later (id INTEGER REFERENCES applications(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER refuse_commit AFTER INSERT ON status_history BEGIN INSERT INTO later VALUES(-1); END`); err != nil {
			t.Fatal(err)
		}
	}
	allow := func() {
		t.Helper()
		if _, err := db.Exec("DROP TRIGGER refuse_commit"); err != nil {
			t.Fatal(err)
		}
	}
	refuse()
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err == nil {
		t.Fatal("the commit was not refused")
	}
	if copies := sentCopies(t, root); len(copies) != 0 || roleNow(t, s, root).Status != store.StatusDraft {
		t.Errorf("copies after a refused move = %v", copies)
	}
	noStaging(t, roleIn(root))
	allow()
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
		t.Fatal(err)
	}
	refuse()
	if _, _, err := s.UndoMove(roleIn(root), store.StatusDraft, stopDay, true); err == nil {
		t.Fatal("the commit was not refused")
	}
	allow()
	if copies := sentCopies(t, root); len(copies) != 1 || roleNow(t, s, root).Status != store.StatusApplied {
		t.Errorf("copies after a refused undo = %v", copies)
	}
	sentIs(t, s, root, firstResume)
	backupWorks(t, s)
}

// An update that changes the database's format saves a backup first, which a stopped Undo
// refused, so the Workspace could not be opened at all.
func TestAStoppedUndoDoesNotStopAnUpgrade(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	movedAndTakenBack(t, root)
	renameSent(t, root, "sent", "sent.undone-2026-10-01")
	db := sqliteDB(t, root)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version=%d", version-1)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	recovers(t, root)
}
