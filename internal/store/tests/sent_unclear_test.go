package store_test

import (
	"errors"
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

// The second review of #675. When it is unclear which copy was sent, Rolecall chooses nothing and
// nothing is stuck: the Workspace opens, both backups hold all of it, and the next move to Applied
// makes a new copy beside the old ones.

const sameLength = "THE RESUME AS FIRST SENT" // as long as firstResume, so the manifests are the same

// holdsAsFound saves an ordinary backup and an update backup, and checks that each restores to
// the files there now and opens.
func holdsAsFound(t *testing.T, s *store.Store, root, folder string) {
	t.Helper()
	was := everyFile(t, folder)
	saved := filepath.Join(t.TempDir(), "backup")
	note, err := s.BackupReport(saved)
	if err != nil {
		t.Fatalf("Save backup: %v (%s)", err, note)
	}
	beside, err := filepath.Glob(root + "-backup-update-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BackupForUpdate(t.Context()); err != nil {
		t.Fatalf("update backup: %v", err)
	}
	after, err := filepath.Glob(root + "-backup-update-*")
	if err != nil {
		t.Fatal(err)
	}
	after = slices.DeleteFunc(after, func(path string) bool { return slices.Contains(beside, path) })
	if len(after) != 1 {
		t.Fatalf("update backups = %q", after)
	}
	for _, backup := range []string{saved, after[0]} {
		restored := filepath.Join(t.TempDir(), "restored")
		if err := store.RestoreBackup(backup, restored); err != nil {
			t.Errorf("restore: %v", err)
			continue
		}
		rel, err := filepath.Rel(root, folder)
		if err != nil {
			t.Fatal(err)
		}
		if now := everyFile(t, filepath.Join(restored, rel)); !maps.Equal(now, was) {
			t.Errorf("%s restored %q, want %q", filepath.Base(backup), slices.Sorted(maps.Keys(now)), slices.Sorted(maps.Keys(was)))
		}
		again, err := store.OpenWorkspace(restored)
		if err != nil {
			t.Errorf("open what was restored: %v", err)
			continue
		}
		_ = again.Close()
	}
}

// unclear leaves, in the Application's folder, what the records name in sent.undone-2026-10-02 and
// resume in sent/. manifest is that of the recorded copy, another one, or none.
func unclear(t *testing.T, folder, resume, manifest string) {
	t.Helper()
	aside := filepath.Join(folder, "sent.undone-2026-10-02")
	if err := errors.Join(os.Rename(filepath.Join(folder, "sent"), aside), os.CopyFS(filepath.Join(folder, "sent"), os.DirFS(aside))); err != nil {
		t.Fatal(err)
	}
	putText(t, filepath.Join(folder, "sent", "resume.md"), resume)
	switch path := filepath.Join(folder, "sent", "manifest.yml"); manifest {
	case "another":
		putText(t, path, "schema: 1\nat: 2026-10-03T00:00:00Z\nfiles: []\n")
	case "none":
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

// Blockers 1 and 2: whatever the manifests say, finding the recorded copy does not say that the
// other one was sent.
func TestAnUnclearSentCopyIsNeverChosenAndStopsNothing(t *testing.T) {
	t.Parallel()
	for _, release := range stoppedReleases {
		for _, manifest := range []string{"the same", "another", "none"} {
			t.Run(release.name+", manifest "+manifest, func(t *testing.T) {
				t.Parallel()
				root := copyOf(t, release.name)
				folder := filepath.Join(root, filepath.FromSlash(release.sent))
				unclear(t, folder, secondResume, manifest)
				was := everyFile(t, folder)
				recorded := fileText(t, filepath.Join(folder, "sent.undone-2026-10-02", "resume.md"))
				var s *store.Store
				for range 2 {
					s = openWorkspace(t, root)
					if now := everyFile(t, folder); !maps.Equal(now, was) {
						t.Fatal("opening changed files")
					}
					if got, err := s.ReadText(folder, "sent/resume.md"); err == nil {
						t.Errorf("%q was read as what was sent", got)
					}
					note := withText(s.NewPrivacyNotes(), "sent.undone-2026-10-02/`")
					if !strings.Contains(note, release.sent+"/sent/`") || !strings.Contains(note, "cannot vouch") {
						t.Errorf("notes = %q", s.NewPrivacyNotes())
					}
				}
				holdsAsFound(t, s, root, folder)
				a, err := s.Rescan(folder)
				if err != nil {
					t.Fatal(err)
				}
				if a.Status == store.StatusApplied {
					if _, err := s.Move(folder, store.StatusDraft, stopDay); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.WriteDocument(folder, "resume.md", []byte(thirdResume)); err != nil {
					t.Fatal(err)
				}
				r, err := s.Move(folder, store.StatusApplied, stopDay.Add(time.Hour))
				if err != nil || !r.MadeSent || r.SetAside == "" {
					t.Fatalf("Move = %+v, %v", r, err)
				}
				s = openWorkspace(t, root)
				if got, err := s.ReadText(folder, "sent/resume.md"); err != nil || string(got) != thirdResume {
					t.Errorf("sent/resume.md = %q, %v", got, err)
				}
				want := []string{"sent.earlier: " + secondResume, "sent.undone: " + recorded, "sent: " + thirdResume}
				slices.Sort(want)
				if got := copiesOf(t, folder); !slices.Equal(got, want) {
					t.Errorf("copies = %q, want %q", got, want)
				}
				if note := withText(s.NewPrivacyNotes(), "vouch"); note != "" {
					t.Errorf("still unclear: %s", note)
				}
				holdsAsFound(t, s, root, folder)
			})
		}
	}
}

// Blocker 1, step by step: v0.11 stopped in Undo after the rename, and again in the next move
// before its Status. The Application is Rejected, and the second resume was never sent.
func TestACopyThatWasNeverRecordedIsNotTakenAsSent(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusRejected)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	r.to(store.StatusRejected)
	unclear(t, roleIn(root), secondResume, "another")
	s := openWorkspace(t, root)
	if got, err := s.ReadText(roleIn(root), "sent/resume.md"); err == nil {
		t.Errorf("%q was read as what was sent", got)
	}
	if withText(s.NewPrivacyNotes(), "cannot vouch") == "" {
		t.Errorf("notes = %q", s.NewPrivacyNotes())
	}
	wantCopies(t, root, "sent: "+secondResume, "sent.undone: "+firstResume)
	// Also when today's documents are the ones in sent/, a new copy is made.
	rewrite(t, s, root, secondResume)
	if m, err := s.Move(roleIn(root), store.StatusApplied, stopDay.Add(time.Hour)); err != nil || !m.MadeSent || m.KeptSent {
		t.Errorf("Move = %+v, %v", m, err)
	}
	wantCopies(t, root, "sent: "+secondResume, "sent.earlier: "+secondResume, "sent.undone: "+firstResume)
	holdsAsFound(t, s, root, roleIn(root))
}

// Blocker 2, step by step: a retry in the same second with a resume of the same length, whose
// manifest is therefore the same.
func TestARetryInTheSameSecondStopsNoBackup(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	newRound(t, root, 0).to(store.StatusApplied)
	unclear(t, roleIn(root), sameLength, "the same")
	s := openWorkspace(t, root)
	wantCopies(t, root, "sent: "+sameLength, "sent.undone: "+firstResume)
	holdsAsFound(t, s, root, roleIn(root))
}

// Blocker 3: several folders with exactly the recorded files are one copy.
func TestOneOfSeveralExactCopiesIsPutBack(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		leave func(t *testing.T, r round)
		kept  []string
	}{
		"after a refused commit": {kept: []string{"sent.unfinished: " + firstResume}, leave: func(t *testing.T, r round) {
			allow := refuseCommits(t, r.root)
			if err := applyNow(r); err == nil {
				t.Fatal("the commit was not refused")
			}
			allow()
			r.to(store.StatusApplied)
		}},
		"beside a staging folder": {leave: func(t *testing.T, r round) {
			r.to(store.StatusApplied)
			if err := os.CopyFS(filepath.Join(roleIn(r.root), "sent.tmp-0a1b2c3d"), os.DirFS(filepath.Join(roleIn(r.root), "sent"))); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			tc.leave(t, newRound(t, root, 0))
			rename(t, root, "sent", "sent.undone-2026-10-01")
			s := openWorkspace(t, root)
			sentIs(t, s, root, firstResume)
			wantCopies(t, root, append(tc.kept, "sent: "+firstResume)...)
			backupWorks(t, s)
		})
	}
}

// Several copies of which one has more in it are unclear, and sent/ is missing.
func TestCopiesThatAreNotTheSameAreLeft(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, 0)
	r.to(store.StatusApplied)
	unclear(t, roleIn(root), firstResume, "the same")
	rename(t, root, "sent", "sent.saved")
	putText(t, filepath.Join(roleIn(root), "sent.saved", "more.txt"), "something else")
	s := openWorkspace(t, root)
	wantCopies(t, root, "sent.saved: "+firstResume, "sent.undone: "+firstResume)
	if withText(s.NewPrivacyNotes(), "`jobs/SWE/role/sent/` is missing") == "" {
		t.Errorf("notes = %q", s.NewPrivacyNotes())
	}
	holdsAsFound(t, s, root, roleIn(root))
	if _, err := s.Move(roleIn(root), store.StatusDraft, stopDay); err != nil {
		t.Fatal(err)
	}
	rewrite(t, s, root, secondResume)
	if _, err := s.Move(roleIn(root), store.StatusApplied, stopDay); err != nil {
		t.Fatal(err)
	}
	sentIs(t, s, root, secondResume)
	wantCopies(t, root, "sent: "+secondResume, "sent.saved: "+firstResume, "sent.undone: "+firstResume)
	backupWorks(t, s)
}

// Blocker 4: records whose files are missing neither spoil the next copy nor make a refused commit
// look like one that was made.
func TestAMoveOverMissingSentFilesIsRecordedOrRefused(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	r.to(store.StatusDraft)
	taken := filepath.Join(t.TempDir(), "taken")
	if err := os.Rename(filepath.Join(roleIn(root), "sent"), taken); err != nil {
		t.Fatal(err)
	}
	rewrite(t, r.s, root, secondResume)
	allow := refuseCommits(t, root)
	if m, err := r.Move(roleNow(t, r.s, root), store.StatusApplied, tracker.MoveOptions{Force: true}); err == nil || m.Wrote {
		t.Errorf("a refused move = %+v, %v", m, err)
	}
	allow()
	if got := roleNow(t, r.s, root).Status; got != store.StatusDraft {
		t.Errorf("Status = %s", got)
	}
	r.to(store.StatusApplied)
	s := openWorkspace(t, root)
	sentIs(t, s, root, secondResume)
	// The records of the first copy wait for its files, and the Owner is told where.
	const waits = "sent.earlier-2026-10-01"
	if withText(s.NewPrivacyNotes(), "`jobs/SWE/role/"+waits+"/` is not as Rolecall saved it") == "" {
		t.Errorf("notes = %q", s.NewPrivacyNotes())
	}
	if err := os.CopyFS(filepath.Join(roleIn(root), waits), os.DirFS(taken)); err != nil {
		t.Fatal(err)
	}
	s = openWorkspace(t, root)
	backupWorks(t, s)
	sentIs(t, s, root, secondResume)
}

// An Undo checks a copy that its move used again, and that the move was the last, also when every
// move had the same documents.
func TestAnUndoOfAReusedCopyChecksIt(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, r round) {
		t.Helper()
		was := everyFile(t, r.root)
		u, err := r.Undo()
		if err != nil || !u.Items[0].Changed || u.Items[0].Wrote {
			t.Errorf("Undo = %+v, %v", u, err)
		}
		if got := roleNow(t, r.s, r.root).Status; got != store.StatusApplied {
			t.Errorf("Status = %s", got)
		}
		if now := everyFile(t, r.root); !maps.Equal(now, was) {
			t.Error("files changed")
		}
	}
	t.Run("edited since", func(t *testing.T) {
		t.Parallel()
		root := recoveryWorkspace(t, store.StatusDraft)
		r := newRound(t, root, time.Minute)
		r.to(store.StatusApplied)
		r.to(store.StatusDraft)
		r.to(store.StatusApplied)
		putText(t, filepath.Join(roleIn(root), "sent", "resume.md"), handEdited)
		refused(t, r)
	})
	t.Run("another program's move", func(t *testing.T) {
		t.Parallel()
		root := recoveryWorkspace(t, store.StatusDraft)
		a, b := newRound(t, root, 0), newRound(t, root, 0)
		a.to(store.StatusApplied)
		b.to(store.StatusDraft)
		b.to(store.StatusApplied)
		refused(t, a)
		sentIs(t, b.s, root, firstResume)
	})
}

// stageFS fails every flush of a staging folder, or of one in it.
type stageFS struct{ sentFS }

func (stageFS) SyncDir(path string) error {
	if strings.Contains(path, "sent.tmp-") {
		return errFlush
	}
	return nil
}

// The whole staged copy is confirmed before it is published.
func TestAStagedCopyThatIsNotOnDiskIsNotPublished(t *testing.T) {
	t.Parallel()
	root, n := recoveryWorkspace(t, store.StatusDraft), 0
	s, err := store.OpenWithFileSystem(root, stageFS{sentFS{n: &n}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if r, err := s.Move(roleIn(root), store.StatusApplied, stopDay); !errors.Is(err, errFlush) || r.Wrote {
		t.Errorf("Move = %+v, %v", r, err)
	}
	wantCopies(t, root)
	noStaging(t, roleIn(root))
}
