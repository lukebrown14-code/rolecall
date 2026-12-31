package store_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

const lastResume = "the resume of a move after the stop"

// texts are the resumes of the copies, whatever their folders are called.
func texts(copies []string) []string {
	var out []string
	for _, c := range copies {
		_, text, _ := strings.Cut(c, ": ")
		out = append(out, text)
	}
	slices.Sort(out)
	return out
}

// recovers opens a Workspace that Rolecall stopped in, twice, and checks that it still has each
// copy once, that an Applied Application has the one with applied, that backups work and that a
// later move to Applied makes its own.
func recovers(t *testing.T, root, applied string) {
	t.Helper()
	before := copiesOf(t, roleIn(root))
	s := openWorkspace(t, root)
	settled := copiesOf(t, roleIn(root))
	if !slices.Equal(texts(settled), texts(before)) {
		t.Errorf("copies were %q, now %q", before, settled)
	}
	backupWorks(t, s)
	was := everyFile(t, root)
	s = openWorkspace(t, root)
	if now := everyFile(t, root); !maps.Equal(now, was) {
		t.Error("a second open changed files")
	}
	if roleNow(t, s, root).Status == store.StatusApplied {
		sentIs(t, s, root, applied)
		return
	}
	rewrite(t, s, root, lastResume)
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sentIs(t, s, root, lastResume)
	want := append(texts(before), lastResume)
	slices.Sort(want)
	if got := texts(copiesOf(t, roleIn(root))); !slices.Equal(got, want) {
		t.Errorf("copies = %q, want %q", got, want)
	}
	backupWorks(t, s)
}

func TestAMoveToAppliedAndItsUndoRecoverFromEveryStop(t *testing.T) {
	t.Parallel()
	for name, step := range map[string]time.Duration{"a minute apart": time.Minute, "in one second": 0} {
		t.Run(name, func(t *testing.T) {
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
			r := round{tracker.NewSession(s, func() time.Time { now = now.Add(step); return now }), t, s, root}
			applied := map[string]string{} // the copy an Applied Application has, by the Workspace stopped in
			does := func(resume string, change func()) {
				from := len(stops)
				change()
				files.stop("done")
				for _, at := range stops[from:] {
					applied[at.root] = resume
				}
			}
			does(firstResume, func() { r.to(store.StatusApplied) })
			does(firstResume, func() { r.back(store.StatusDraft) })
			rewrite(t, s, root, secondResume)
			does(secondResume, func() { r.to(store.StatusApplied) })
			does(secondResume, func() { r.to(store.StatusDraft) })
			rewrite(t, s, root, thirdResume)
			does(thirdResume, func() { r.to(store.StatusApplied) }) // sets the second aside
			does(thirdResume, func() { r.back(store.StatusDraft) }) // and brings it back
			does(secondResume, func() { r.back(store.StatusApplied) })
			does(secondResume, func() { r.back(store.StatusDraft) })
			wantCopies(t, root, "sent.undone: "+firstResume, "sent.undone: "+secondResume, "sent.undone: "+thirdResume)
			if len(applied) < 30 {
				t.Fatalf("only %d stops", len(applied))
			}
			for _, at := range stops {
				if resume := applied[at.root]; resume != "" {
					t.Run(at.name, func(t *testing.T) { recovers(t, at.root, resume) })
				}
			}
		})
	}
}

// flushFS is the OS with a disk that fails the failAt-th flush of the Application's folder.
type flushFS struct {
	sentFS
	folder string
	left   *int
}

var errFlush = errors.New("injected flush failure")

func (f flushFS) SyncDir(path string) error {
	if path == f.folder {
		if *f.left--; *f.left == 0 {
			return errFlush
		}
	}
	return nil
}

// A flush that fails is reported, leaves the Status and sent/ as they were and loses no copy, and
// the same can be done again.
func TestAFailedFlushIsReportedAndTakenBack(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		flushes int // how many the change makes
		start   func(r round)
		change  func(r round) error
		status  string
		sent    string
		after   []string
	}{
		"move to Applied": {flushes: 1, start: func(round) {}, status: store.StatusDraft, change: applyNow,
			after: []string{"sent: " + firstResume, "sent.unfinished: " + firstResume}},
		"move that sets a copy aside": {flushes: 2, status: store.StatusDraft, sent: firstResume, change: applyNow,
			start: func(r round) {
				r.to(store.StatusApplied)
				r.to(store.StatusDraft)
				rewrite(r.t, r.s, r.root, secondResume)
			}},
		"Undo": {flushes: 1, start: func(r round) { r.to(store.StatusApplied) }, status: store.StatusApplied, sent: firstResume, change: undoNow,
			after: []string{"sent.undone: " + firstResume}},
		"Undo that brings a copy back": {flushes: 1, status: store.StatusApplied, sent: secondResume, change: undoNow,
			start: func(r round) {
				r.to(store.StatusApplied)
				r.to(store.StatusDraft)
				rewrite(r.t, r.s, r.root, secondResume)
				r.to(store.StatusApplied)
			}, after: []string{"sent: " + firstResume, "sent.undone: " + secondResume}},
	} {
		for at := 1; at <= tc.flushes; at++ {
			t.Run(fmt.Sprintf("%s, flush %d", name, at), func(t *testing.T) {
				t.Parallel()
				root := recoveryWorkspace(t, store.StatusDraft)
				n, left := 0, 0
				s, err := store.OpenWithFileSystem(root, flushFS{sentFS{n: &n}, roleIn(root), &left})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Close() })
				now := stopDay
				r := round{tracker.NewSession(s, func() time.Time { now = now.Add(time.Minute); return now }), t, s, root}
				tc.start(r)
				before := texts(copiesOf(t, roleIn(root)))
				left = at
				if err := tc.change(r); !errors.Is(err, errFlush) {
					t.Fatalf("err = %v, want the flush failure", err)
				}
				if got := roleNow(t, s, root).Status; got != tc.status {
					t.Errorf("Status = %s, want %s", got, tc.status)
				}
				if tc.sent != "" {
					sentIs(t, s, root, tc.sent)
				}
				now2 := texts(copiesOf(t, roleIn(root)))
				for _, text := range before {
					if !slices.Contains(now2, text) {
						t.Errorf("lost %q: %q", text, now2)
					}
				}
				backupWorks(t, s)
				if err := tc.change(r); err != nil {
					t.Fatalf("again: %v", err)
				}
				if tc.after != nil {
					wantCopies(t, root, tc.after...)
				}
				backupWorks(t, openWorkspace(t, root))
			})
		}
	}
}

func applyNow(r round) error {
	_, err := r.Move(roleNow(r.t, r.s, r.root), store.StatusApplied, tracker.MoveOptions{Force: true})
	return err
}

func undoNow(r round) error {
	u, err := r.Undo()
	if err == nil && !u.Items[0].Wrote {
		err = fmt.Errorf("not undone: %+v", u)
	}
	return err
}

// The same for a commit that fails: both folders are back, and the Undo can be tried again.
func TestAFailedCommitPutsBothCopiesBack(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	r.to(store.StatusDraft)
	rewrite(t, r.s, root, secondResume)
	allow := refuseCommits(t, root)
	if err := applyNow(r); err == nil {
		t.Fatal("the commit was not refused")
	}
	allow()
	sentIs(t, r.s, root, firstResume)
	wantCopies(t, root, "sent: "+firstResume, "sent.unfinished: "+secondResume)
	r.to(store.StatusApplied)
	allow = refuseCommits(t, root)
	if err := undoNow(r); err == nil {
		t.Fatal("the commit was not refused")
	}
	allow()
	sentIs(t, r.s, root, secondResume)
	wantCopies(t, root, "sent: "+secondResume, "sent.earlier: "+firstResume, "sent.unfinished: "+secondResume)
	backupWorks(t, r.s)
	r.back(store.StatusDraft)
	r.back(store.StatusApplied)
	sentIs(t, r.s, root, firstResume)
	wantCopies(t, root, "sent: "+firstResume, "sent.undone: "+secondResume, "sent.unfinished: "+secondResume)
}

// An Undo that needs a copy the Owner has changed since is refused, and changes nothing.
func TestAnUndoIsRefusedWhenItsCopyChanged(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		file string
		to   []string
	}{
		"the copy it made":             {"sent/resume.md", []string{store.StatusApplied}},
		"the copy it goes back to":     {"sent/resume.md", []string{store.StatusApplied, store.StatusDraft}},
		"the copy that move set aside": {"sent.earlier-2026-10-01/resume.md", []string{store.StatusApplied, store.StatusDraft, store.StatusApplied}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			r := newRound(t, root, time.Minute)
			for i, status := range tc.to {
				rewrite(t, r.s, root, fmt.Sprintf("round %d %s", i, firstResume))
				r.to(status)
			}
			putText(t, filepath.Join(roleIn(root), filepath.FromSlash(tc.file)), handEdited)
			was := everyFile(t, root)
			u, err := r.Undo()
			if err != nil || !u.Items[0].Changed || u.Items[0].Wrote {
				t.Errorf("Undo = %+v, %v", u, err)
			}
			if got := roleNow(t, r.s, root).Status; got != tc.to[len(tc.to)-1] {
				t.Errorf("Status = %s", got)
			}
			if now := everyFile(t, root); !maps.Equal(now, was) {
				t.Error("files changed")
			}
		})
	}
}

// A move to Applied keeps a sent/ with the same documents, unless it has an application ID to
// record, and the Undo of either gives back what was there.
func TestAMoveKeepsASentCopyWithTheSameDocuments(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	r.to(store.StatusDraft)
	was := everyFile(t, root)
	m, err := r.Move(roleNow(t, r.s, root), store.StatusApplied, tracker.MoveOptions{Force: true})
	if err != nil || !m.KeptSent || m.MadeSent || m.SetAside != "" {
		t.Fatalf("Move = %+v, %v", m, err)
	}
	if now := everyFile(t, root); !maps.Equal(now, was) {
		t.Error("files changed")
	}
	r.back(store.StatusDraft)
	m, err = r.Move(roleNow(t, r.s, root), store.StatusApplied, tracker.MoveOptions{Force: true, ApplicationID: "REF-9"})
	if err != nil || m.KeptSent || !m.MadeSent || m.SetAside != "sent.earlier-2026-10-01" {
		t.Fatalf("Move = %+v, %v", m, err)
	}
	if !strings.Contains(readManifest(t, roleIn(root)), `application_id: "REF-9"`) {
		t.Error("the application ID is lost")
	}
	r.back(store.StatusDraft)
	r.back(store.StatusApplied)
	if strings.Contains(readManifest(t, roleIn(root)), "REF-9") {
		t.Error("sent/ is not the first copy")
	}
	wantCopies(t, root, "sent: "+firstResume, "sent.undone: "+firstResume)
	backupWorks(t, r.s)
}

func rename(t *testing.T, root, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(roleIn(root), from), filepath.Join(roleIn(root), to)); err != nil {
		t.Fatal(err)
	}
}

// A power cut can lose a rename although the record of it was kept.
func TestALostRenameIsPutRight(t *testing.T) {
	t.Parallel()
	const undone = "sent.undone-2026-10-01"
	t.Run("of the Undo", func(t *testing.T) {
		t.Parallel()
		root := recoveryWorkspace(t, store.StatusDraft)
		r := newRound(t, root, time.Minute)
		r.to(store.StatusApplied)
		r.back(store.StatusDraft)
		rename(t, root, undone, "sent")
		s := openWorkspace(t, root)
		wantCopies(t, root, "sent.undone: "+firstResume)
		backupWorks(t, s)
	})
	t.Run("of the move", func(t *testing.T) {
		t.Parallel()
		root := recoveryWorkspace(t, store.StatusDraft)
		newRound(t, root, 0).to(store.StatusApplied)
		rename(t, root, "sent", "sent.tmp-0a1b2c3d")
		s := openWorkspace(t, root)
		sentIs(t, s, root, firstResume)
		backupWorks(t, s)
	})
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

// An earlier Rolecall that stopped after Undo's rename then let the next move make sent/ under the
// first one's digests, so neither could be backed up nor the new one opened.
func TestASentCopyMadeAfterAStoppedUndoCanBeOpened(t *testing.T) {
	t.Parallel()
	const undone = "sent.undone-2026-10-01"
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	r.to(store.StatusDraft)
	folder, again := roleIn(root), stopDay.Add(time.Hour)
	rename(t, root, "sent", undone)
	putText(t, filepath.Join(folder, "sent", "resume.md"), secondResume)
	putText(t, filepath.Join(folder, "sent", "manifest.yml"),
		fmt.Sprintf("schema: 1\nat: %s\nfiles:\n  - {path: \"resume.md\", bytes: %d}\n", again.Format(time.RFC3339), len(secondResume)))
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
	wantCopies(t, root, "sent: "+secondResume, "sent.undone: "+firstResume)
	if notes := s.NewPrivacyNotes(); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
}

// The Owner is told of each copy a move set aside, by any program that opens the Workspace, until
// they say they know or the copy is gone from there.
func TestTheOwnerIsToldOfACopySetAside(t *testing.T) {
	t.Parallel()
	const said = "`jobs/SWE/role/sent.earlier-2026-10-01/`"
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	r.to(store.StatusDraft)
	rewrite(t, r.s, root, secondResume)
	r.to(store.StatusApplied)
	for _, s := range []*store.Store{r.s, openWorkspace(t, root)} {
		if withText(s.NewPrivacyNotes(), said) == "" {
			t.Errorf("notes = %q", s.NewPrivacyNotes())
		}
		if got, err := s.ReadText(roleIn(root), "sent.earlier-2026-10-01/resume.md"); err != nil || string(got) != firstResume {
			t.Errorf("the copy reads %q, %v", got, err)
		}
	}
	r.back(store.StatusDraft)
	if note := withText(r.s.NewPrivacyNotes(), said); note != "" {
		t.Errorf("said after the copy was put back: %s", note)
	}
	r.to(store.StatusApplied)
	if err := r.s.DismissPrivacyNotes(); err != nil {
		t.Fatal(err)
	}
	if note := withText(openWorkspace(t, root).NewPrivacyNotes(), said); note != "" {
		t.Errorf("said again: %s", note)
	}
}

// A stop while Rolecall runs on, in another program, leaves a sent/ with no record. It is said on
// open, and neither the next move to Applied nor a browser submission reuses or loses it.
func TestAnUnrecordedSentStopsNoMoveOrSubmission(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		send  func(s *store.Store, folder string) error
		aside string
	}{
		"move": {aside: "sent.earlier", send: func(s *store.Store, folder string) error {
			r, err := s.MoveWithID(folder, store.StatusApplied, stopDay, "REF-1")
			if err == nil && (!r.MadeSent || r.SetAside == "") {
				err = fmt.Errorf("kept it: %+v", r)
			}
			return err
		}},
		"browser submission": {aside: "sent.unfinished", send: func(s *store.Store, folder string) error {
			sub, err := s.BrowserSubmission(folder, store.SubmissionRequest{Action: "prepare", AttachedResume: true, AttachedLetter: true})
			if err == nil && (sub.State != store.SubmissionPrepared || sub.SetAside == "") {
				err = fmt.Errorf("submission = %+v", sub)
			}
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			attachPDFs(t, openWorkspace(t, root), roleIn(root))
			putText(t, filepath.Join(roleIn(root), "sent", "resume.md"), secondResume)
			s := openWorkspace(t, root)
			const said = "`jobs/SWE/role/sent/` that it has no record of"
			if withText(s.NewPrivacyNotes(), said) == "" {
				t.Errorf("notes = %q", s.NewPrivacyNotes())
			}
			if err := tc.send(s, roleIn(root)); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(copiesOf(t, roleIn(root)), tc.aside+": "+secondResume) {
				t.Errorf("copies = %q", copiesOf(t, roleIn(root)))
			}
			if notes := s.NewPrivacyNotes(); withText(notes, said) != "" || withText(notes, "jobs/SWE/role/"+tc.aside) == "" {
				t.Errorf("notes = %q", notes)
			}
			backupWorks(t, s)
		})
	}
}

// Programs that open at once repair once.
func TestOpeningAtOnceRepairsOnce(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	newRound(t, root, 0).to(store.StatusApplied)
	rename(t, root, "sent", "sent.undone-2026-10-01")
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
	wantCopies(t, root, "sent: "+firstResume)
	recovers(t, root, firstResume)
}
