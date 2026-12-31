package store_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// A move to Applied and its Undo change a folder and the database, so Rolecall can stop between
// the two (#675). Each test here gives every round other documents, and checks which copy is where
// and how many there are.

const (
	firstResume  = "the resume as first sent"
	secondResume = "the resume as sent later, which is longer"
	thirdResume  = "a third resume"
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
func (f stopFS) RenameNew(from, to string) error {
	return f.around("naming "+filepath.Base(to), func() error { return store.OSFiles{}.RenameNew(from, to) })
}
func (f stopFS) Swap(a, b string) error {
	return f.around("swapping "+filepath.Base(b), func() error { return store.OSFiles{}.Swap(a, b) })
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

// kindOf is the name of a sent copy's folder without its day.
func kindOf(dir string) string {
	kind, _, _ := strings.Cut(dir, "-")
	return kind
}

// copiesOf is "kind: resume" for each sent copy of the Application in folder, sorted.
func copiesOf(t *testing.T, folder string) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(folder, "sent*"))
	if err != nil {
		t.Fatal(err)
	}
	copies := []string{}
	for _, dir := range dirs {
		if strings.HasPrefix(filepath.Base(dir), "sent.tmp-") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "resume.md"))
		if err != nil {
			t.Fatal(err)
		}
		copies = append(copies, kindOf(filepath.Base(dir))+": "+string(data))
	}
	slices.Sort(copies)
	return copies
}

func wantCopies(t *testing.T, root string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := copiesOf(t, roleIn(root)); !slices.Equal(got, want) {
		t.Errorf("copies = %q, want %q", got, want)
	}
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

func rewrite(t *testing.T, s *store.Store, root, resume string) {
	t.Helper()
	if err := s.WriteDocument(roleIn(root), "resume.md", []byte(resume)); err != nil {
		t.Fatal(err)
	}
}

// round is one program's Session on the Workspace at root.
type round struct {
	*tracker.Session
	t    *testing.T
	s    *store.Store
	root string
}

func newRound(t *testing.T, root string, step time.Duration) round {
	t.Helper()
	s, now := openWorkspace(t, root), stopDay
	return round{tracker.NewSession(s, func() time.Time { now = now.Add(step); return now }), t, s, root}
}

func (r round) to(status string) {
	r.t.Helper()
	if m, err := r.Move(roleNow(r.t, r.s, r.root), status, tracker.MoveOptions{Force: true}); err != nil || !m.Wrote {
		r.t.Fatalf("Move to %s = %+v, %v", status, m, err)
	}
}

func (r round) back(status string) {
	r.t.Helper()
	if u, err := r.Undo(); err != nil || !u.Items[0].Wrote {
		r.t.Fatalf("Undo = %+v, %v", u, err)
	}
	if got := roleNow(r.t, r.s, r.root).Status; got != status {
		r.t.Fatalf("Status = %s, want %s", got, status)
	}
}

// Finding 1: each Undo gives back the copy of its own move, also when all of them share a second.
func TestEachUndoGivesBackItsOwnCopy(t *testing.T) {
	t.Parallel()
	for name, step := range map[string]time.Duration{"a minute apart": time.Minute, "in one second": 0} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			r := newRound(t, root, step)
			r.to(store.StatusApplied)
			r.to(store.StatusDraft)
			rewrite(t, r.s, root, secondResume)
			r.to(store.StatusApplied)
			sentIs(t, r.s, root, secondResume)
			r.back(store.StatusDraft)
			r.back(store.StatusApplied)
			for _, s := range []*store.Store{r.s, openWorkspace(t, root)} {
				sentIs(t, s, root, firstResume)
				wantCopies(t, root, "sent: "+firstResume, "sent.undone: "+secondResume)
				backupWorks(t, s)
			}
			r.back(store.StatusDraft)
			wantCopies(t, root, "sent.undone: "+firstResume, "sent.undone: "+secondResume)
		})
		t.Run(name+", undone first", func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			r := newRound(t, root, step)
			r.to(store.StatusApplied)
			r.back(store.StatusDraft)
			rewrite(t, r.s, root, secondResume)
			r.to(store.StatusApplied)
			r.to(store.StatusDraft)
			openWorkspace(t, root)
			r.back(store.StatusApplied)
			sentIs(t, r.s, root, secondResume)
			wantCopies(t, root, "sent: "+secondResume, "sent.undone: "+firstResume)
			backupWorks(t, r.s)
		})
	}
}

// Finding 2: an Undo that stops anywhere, after an earlier one, leaves an Applied Application
// with its copy.
func TestAStoppedSecondUndoLeavesAppliedWithItsCopy(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	var stops []stop
	files := stopFS{t: t, root: root, stops: &stops}
	s, err := store.OpenWithFileSystem(root, files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := stopDay
	r := round{tracker.NewSession(s, func() time.Time { now = now.Add(time.Minute); return now }), t, s, root}
	r.to(store.StatusApplied)
	r.to(store.StatusDraft)
	openWorkspace(t, root)
	r.back(store.StatusApplied)
	stops = stops[:0]
	r.back(store.StatusDraft)
	if len(stops) < 3 {
		t.Fatalf("only %d stops", len(stops))
	}
	for _, at := range stops {
		t.Run(at.name, func(t *testing.T) {
			s := openWorkspace(t, at.root)
			if roleNow(t, s, at.root).Status != store.StatusApplied {
				t.Fatal("the Undo was not finished, but its Status was kept")
			}
			sentIs(t, s, at.root, firstResume)
			wantCopies(t, at.root, "sent: "+firstResume)
			backupWorks(t, s)
		})
	}
}

// everyFile is the text of each file under root but the database and the lock.
func everyFile(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), "rolecall.sqlite") || strings.HasPrefix(d.Name(), ".rolecall-") {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err == nil && d.Type().IsRegular() {
			files[rel] = fileText(t, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Finding 3: when the backup before an upgrade fails, nothing was changed, as the error says. The
// Workspace is an old one that V1 has opened before, so its backup is the ordinary one.
func TestAnUpgradeWithoutABackupChangesNothing(t *testing.T) {
	t.Parallel()
	root := copyOf(t, stoppedReleases[0].name)
	folder := filepath.Join(root, filepath.FromSlash(stoppedReleases[0].sent))
	takenBack(t, root, stoppedReleases[0])
	openedBefore(t, root)
	// This is no fault of the sent files, and an ordinary backup is refused for it.
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(folder, "out", "link.pdf")); err != nil {
		t.Skip("no links here:", err)
	}
	was := everyFile(t, root)
	s, err := store.OpenWorkspace(root)
	if err == nil {
		_ = s.Close()
		t.Fatal("opened without a backup")
	}
	if !strings.Contains(err.Error(), "Nothing was changed") {
		t.Errorf("err = %v", err)
	}
	if now := everyFile(t, root); !maps.Equal(now, was) {
		t.Errorf("files are now %v, were %v", slices.Sorted(maps.Keys(now)), slices.Sorted(maps.Keys(was)))
	}
}

// oldRelease is a fixture Workspace with an Application that was sent and one that is a Draft.
type oldRelease struct{ name, sent, draft string }

var stoppedReleases = []oldRelease{
	{"old-releases/v0.10.1", "jobs/Platform/marrowdyke-foods-lubrication-engineer-2026-12-30", "jobs/Platform/thornwick-rail-maintenance-planner-2026-12-30"},
	{"v0.11-workspace", "jobs/SWE/ironbark-energy-software-engineer-grid-systems-2026-09-29", "jobs/SWE/bluegum-health-full-stack-engineer-2026-11-10"},
	{"v0.12-workspace", "jobs/SWE/ironbark-energy-software-engineer-grid-systems-2026-09-29", "jobs/SWE/bluegum-health-full-stack-engineer-2026-11-10"},
}

// oldStops are what those left when they stopped in a move to Applied or in its Undo. Each
// returns the folder of the Application it was in.
var oldStops = map[string]func(t *testing.T, root string, r oldRelease) string{
	"Undo stopped after the rename": func(t *testing.T, root string, r oldRelease) string {
		t.Helper()
		folder := takenBack(t, root, r)
		if err := os.Rename(filepath.Join(folder, "sent"), filepath.Join(folder, "sent.undone-2026-10-02")); err != nil {
			t.Fatal(err)
		}
		return folder
	},
	"Undo stopped before the rename": takenBack,
	"move stopped before its record": func(t *testing.T, root string, r oldRelease) string {
		t.Helper()
		folder := filepath.Join(root, filepath.FromSlash(r.draft))
		putText(t, filepath.Join(folder, "sent", "resume.md"), secondResume)
		putText(t, filepath.Join(folder, "sent", "manifest.yml"),
			fmt.Sprintf("schema: 1\nat: 2026-10-02T00:00:00Z\nfiles:\n  - {path: \"resume.md\", bytes: %d}\n", len(secondResume)))
		return folder
	},
}

func takenBack(t *testing.T, root string, r oldRelease) string {
	t.Helper()
	db := sqliteDB(t, root)
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`INSERT INTO status_history(application_id,seq,status,at,approx)
 SELECT id,(SELECT max(seq)+1 FROM status_history WHERE application_id=applications.id),'Draft','2026-10-02T00:00:00Z',0 FROM applications WHERE folder=?`,
		r.sent); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, filepath.FromSlash(r.sent))
}

// openedBefore marks the Workspace at root as one that V1 has opened.
func openedBefore(t *testing.T, root string) {
	t.Helper()
	db := sqliteDB(t, root)
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("PRAGMA application_id=0x526C6330"); err != nil {
		t.Fatal(err)
	}
}

// Finding 3: a Workspace that v0.11 or v0.12 stopped in opens. Its backup has it as it was, and
// only then is it put right.
func TestAnOldStopIsBackedUpAsItIsThenRepaired(t *testing.T) {
	t.Parallel()
	for _, release := range stoppedReleases {
		for name, stop := range oldStops {
			for _, opened := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %s, opened by V1 before %v", release.name, name, opened), func(t *testing.T) {
					t.Parallel()
					root := copyOf(t, release.name)
					folder := stop(t, root, release)
					if opened {
						openedBefore(t, root)
					}
					was := everyFile(t, folder)
					sent := fileText(t, filepath.Join(folder, "resume.md"))
					copies := len(copiesOf(t, folder))
					s, err := store.OpenWorkspace(root)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = s.Close() }()
					if release.name != "v0.12-workspace" || !opened {
						held := onlyBackup(t, root)
						in := filepath.Join(held, strings.TrimPrefix(folder, root))
						if now := everyFile(t, in); !maps.Equal(now, was) {
							t.Errorf("the backup has %v, not %v", slices.Sorted(maps.Keys(now)), slices.Sorted(maps.Keys(was)))
						}
						restored := filepath.Join(t.TempDir(), "restored")
						if err := store.RestoreBackup(held, restored); err != nil {
							t.Errorf("restore: %v", err)
						} else if again, err := store.OpenWorkspace(restored); err != nil {
							t.Errorf("open what was restored: %v", err)
						} else {
							backupWorks(t, again)
							_ = again.Close()
						}
					}
					if fileText(t, filepath.Join(folder, "sent", "resume.md")) == "" || len(copiesOf(t, folder)) != copies {
						t.Errorf("copies = %q", copiesOf(t, folder))
					}
					backupWorks(t, s)
					if err := s.WriteDocument(folder, "resume.md", []byte(sent+"\nand more")); err != nil {
						t.Fatal(err)
					}
					if _, err := s.Move(folder, store.StatusApplied, stopDay); err != nil {
						t.Fatal(err)
					}
					if got, err := s.ReadText(folder, "sent/resume.md"); err != nil || string(got) != sent+"\nand more" {
						t.Errorf("sent/resume.md = %q, %v", got, err)
					}
					if n := len(copiesOf(t, folder)); n != copies+1 {
						t.Errorf("%d copies, want %d", n, copies+1)
					}
					backupWorks(t, s)
				})
			}
		}
	}
}

// #673: a sent file that is missing, or that the Owner edited, still stops an upgrade, whatever
// else a stopped Undo left.
func TestAnEditedSentFileStillStopsAnUpgrade(t *testing.T) {
	t.Parallel()
	sent := filepath.FromSlash(stoppedReleases[1].sent)
	for name, spoil := range map[string]func(t *testing.T, root, folder string){
		"edited": func(t *testing.T, _, folder string) {
			putText(t, filepath.Join(folder, "sent", "resume.md"), handEdited)
		},
		"missing": func(t *testing.T, _, folder string) { removeFile(t, filepath.Join(folder, "sent", "resume.md")) },
		"edited after a stopped Undo": func(t *testing.T, root, folder string) {
			oldStops["Undo stopped after the rename"](t, root, stoppedReleases[1])
			putText(t, filepath.Join(folder, "sent.undone-2026-10-02", "resume.md"), handEdited)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := copyOf(t, "v0.11-workspace")
			folder := filepath.Join(root, sent)
			spoil(t, root, folder)
			was := everyFile(t, root)
			s, err := store.OpenWorkspace(root)
			if err == nil {
				_ = s.Close()
				t.Fatal("opened")
			}
			if !strings.Contains(err.Error(), "Nothing was changed") || !strings.Contains(err.Error(), "missing or damaged submitted file") {
				t.Errorf("err = %v", err)
			}
			if now := everyFile(t, root); !maps.Equal(now, was) {
				t.Error("files changed")
			}
		})
	}
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// attachPDFs makes the Application ready for a browser submission.
func attachPDFs(t *testing.T, s *store.Store, folder string) {
	t.Helper()
	for _, document := range []string{store.AttachedResume, store.AttachedCoverLetter} {
		slot, err := store.ApplicationSlot(folder, document)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Attach(slot, upload(t, document+".pdf", "%PDF-1.7\nfictional\n%%EOF"), ""); err != nil {
			t.Fatal(err)
		}
	}
}

// Finding 4: opening never sets aside a copy because of a Status. Each of these was really sent.
func TestOpeningLeavesAGenuineSubmissionAlone(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		send func(t *testing.T, s *store.Store, root string)
		told bool
	}{
		"moved back to Draft by hand": {send: func(t *testing.T, s *store.Store, root string) {
			for _, status := range []string{store.StatusApplied, store.StatusDraft} {
				if _, err := s.Move(roleIn(root), status, stopDay); err != nil {
					t.Fatal(err)
				}
			}
		}},
		"confirmed in the browser, then moved back": {send: func(t *testing.T, s *store.Store, root string) {
			attachPDFs(t, s, roleIn(root))
			testenv.AllowGuardrails(t, s)
			sub, err := s.BrowserSubmission(roleIn(root), store.SubmissionRequest{Action: "prepare", AttachedResume: true, AttachedLetter: true})
			if err != nil {
				t.Fatal(err)
			}
			form := testenv.ReviewedForm(t, s, roleIn(root))
			for _, next := range []store.SubmissionRequest{{Action: "approve", Approved: true, FormRevision: form}, {Action: "confirm", Confirmed: true, Receipt: "SIM-42"}} {
				if err == nil {
					next.Attempt = sub.Attempt
					_, err = s.BrowserSubmission(roleIn(root), next)
				}
			}
			if err == nil {
				_, err = s.Move(roleIn(root), store.StatusDraft, stopDay)
			}
			if err != nil {
				t.Fatal(err)
			}
		}},
		"sent, with no record of its files": {told: true, send: func(t *testing.T, s *store.Store, root string) {
			if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
				t.Fatal(err)
			}
			db := sqliteDB(t, root)
			if _, err := db.Exec("DELETE FROM application_sent_files"); err != nil {
				t.Fatal(err)
			}
			_ = db.Close()
			removeFile(t, filepath.Join(roleIn(root), "sent", "manifest.yml"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			tc.send(t, openWorkspace(t, root), root)
			was := everyFile(t, root)
			for range 2 {
				s := openWorkspace(t, root)
				if now := everyFile(t, root); !maps.Equal(now, was) {
					t.Errorf("files are now %v, were %v", slices.Sorted(maps.Keys(now)), slices.Sorted(maps.Keys(was)))
				}
				if note := withText(s.NewPrivacyNotes(), "jobs/SWE/role/sent"); (note != "") != tc.told {
					t.Errorf("notes = %q", s.NewPrivacyNotes())
				}
				backupWorks(t, s)
			}
		})
	}
}

// refuseCommits makes the database refuse a new Status only at the commit, after the folders were
// renamed. The returned function stops that.
func refuseCommits(t *testing.T, root string) (allow func()) {
	t.Helper()
	db := sqliteDB(t, root)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS later (id INTEGER REFERENCES applications(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER refuse_commit AFTER INSERT ON status_history BEGIN INSERT INTO later VALUES(-1); END`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := db.Exec("DROP TRIGGER refuse_commit"); err != nil {
			t.Fatal(err)
		}
	}
}

// Finding 5: a copy that was published stays, whole, when the commit after it fails, and through
// all that the Owner does next.
func TestAFailedCommitKeepsThePublishedCopy(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	s := openWorkspace(t, root)
	allow := refuseCommits(t, root)
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err == nil {
		t.Fatal("the commit was not refused")
	}
	allow()
	if got := roleNow(t, s, root).Status; got != store.StatusDraft {
		t.Fatalf("Status = %s", got)
	}
	noStaging(t, roleIn(root))
	wantCopies(t, root, "sent.unfinished: "+firstResume)
	if withText(s.NewPrivacyNotes(), "`jobs/SWE/role/sent.unfinished-2026-10-01/`") == "" {
		t.Errorf("notes = %q", s.NewPrivacyNotes())
	}
	kept := filepath.Join(roleIn(root), "sent.unfinished-2026-10-01")
	was := everyFile(t, kept)
	s = openWorkspace(t, root)
	rewrite(t, s, root, secondResume)
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s = openWorkspace(t, root)
	sentIs(t, s, root, secondResume)
	wantCopies(t, root, "sent: "+secondResume, "sent.unfinished: "+firstResume)
	if now := everyFile(t, kept); !maps.Equal(now, was) || len(now) != 2 {
		t.Errorf("the copy is now %v, was %v", now, was)
	}
	backupWorks(t, s)
}

// Finding 6: an Undo is refused once another program made its own submission.
func TestAStaleUndoLeavesAnotherSubmissionAlone(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	a, b := newRound(t, root, time.Minute), newRound(t, root, time.Minute)
	a.to(store.StatusApplied)
	b.to(store.StatusDraft)
	rewrite(t, b.s, root, secondResume)
	b.to(store.StatusApplied)
	was := everyFile(t, root)
	u, err := a.Undo()
	if err != nil || !u.Items[0].Changed || u.Items[0].Wrote {
		t.Errorf("Undo = %+v, %v", u, err)
	}
	if got := roleNow(t, b.s, root).Status; got != store.StatusApplied {
		t.Errorf("Status = %s", got)
	}
	sentIs(t, b.s, root, secondResume)
	if now := everyFile(t, root); !maps.Equal(now, was) {
		t.Error("files changed")
	}
	// The other program's own still works, and gives the first copy back.
	b.back(store.StatusDraft)
	wantCopies(t, root, "sent: "+firstResume, "sent.undone: "+secondResume)
}

// An earlier Rolecall that stopped in Undo before it renamed sent/ left that copy there, whatever
// the Status before the move was. The next move to Applied must not pass it off as its own.
func TestANewMoveNeverReusesAnOldCopy(t *testing.T) {
	t.Parallel()
	for _, status := range []string{store.StatusLead, store.StatusShortlisted, store.StatusDraft, store.StatusRejected, store.StatusWithdrawn,
		store.StatusInterviewing, store.StatusOffer, store.StatusAccepted, store.StatusDismissed} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, status)
			s := openWorkspace(t, root)
			if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AppendStatus(roleIn(root), status, stopDay); err != nil {
				t.Fatal(err)
			}
			s = openWorkspace(t, root)
			rewrite(t, s, root, secondResume)
			if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			sentIs(t, s, root, secondResume)
			copies := copiesOf(t, roleIn(root))
			if len(copies) != 2 || !slices.ContainsFunc(copies, func(c string) bool { return strings.HasSuffix(c, ": "+firstResume) }) {
				t.Errorf("copies = %q", copies)
			}
			if withText(s.NewPrivacyNotes(), "jobs/SWE/role/sent.") == "" {
				t.Errorf("the Owner is not told: %q", s.NewPrivacyNotes())
			}
			backupWorks(t, s)
		})
	}
}

// A sent copy that is not as recorded is said on open, with the folder's name, and left alone.
func TestOpeningWarnsOfASentCopyItCannotPutRight(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, folder string){
		"edited":         func(t *testing.T, folder string) { putText(t, filepath.Join(folder, "sent", "resume.md"), handEdited) },
		"a file missing": func(t *testing.T, folder string) { removeFile(t, filepath.Join(folder, "sent", "resume.md")) },
		"gone": func(t *testing.T, folder string) {
			if err := os.Rename(filepath.Join(folder, "sent"), filepath.Join(t.TempDir(), "sent")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			s := openWorkspace(t, root)
			if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
				t.Fatal(err)
			}
			spoil(t, roleIn(root))
			was := everyFile(t, root)
			s = openWorkspace(t, root)
			if withText(s.NewPrivacyNotes(), "`jobs/SWE/role/sent/` is not as Rolecall saved it") == "" {
				t.Errorf("notes = %q", s.NewPrivacyNotes())
			}
			if now := everyFile(t, root); !maps.Equal(now, was) {
				t.Error("files changed")
			}
		})
	}
}
