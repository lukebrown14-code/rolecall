package store_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The third review of #675: files are shown as sent only when they were recorded so by a move to
// Applied or a confirmed submission, and an Undo is neither.

const unrecordedNote = "`jobs/SWE/role/sent/` that it has no record of sending"

// notSent checks that nothing in sent/ is shown or read as sent, and that the Owner is told.
func notSent(t *testing.T, s *store.Store, root string) {
	t.Helper()
	if got, err := s.ReadText(roleIn(root), "sent/resume.md"); err == nil {
		t.Errorf("%q was read as what was sent", got)
	}
	if sent, err := s.SentCopy(roleIn(root)); err != nil || sent == nil || len(sent.Files) != 0 {
		t.Errorf("SentCopy = %+v, %v; want no files", sent, err)
	}
	if withText(s.NewPrivacyNotes(), unrecordedNote) == "" {
		t.Errorf("notes = %q", s.NewPrivacyNotes())
	}
}

func listed(t *testing.T, s *store.Store, root string) (names []string) {
	t.Helper()
	sent, err := s.SentCopy(roleIn(root))
	if err != nil || sent == nil {
		t.Fatalf("SentCopy = %+v, %v", sent, err)
	}
	for _, f := range sent.Files {
		names = append(names, f.Name)
	}
	return names
}

// The reviewer's sequence: B in sent/ is unclear, a real move sets it aside, and two Undos go back.
func TestUndoNeverMakesAnUnclearCopyOneThatWasSent(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	newRound(t, root, 0).to(store.StatusApplied)
	unclear(t, roleIn(root), sameLength, "the same")
	r := newRound(t, root, time.Minute)
	r.to(store.StatusDraft)
	rewrite(t, r.s, root, thirdResume)
	r.to(store.StatusApplied)
	r.back(store.StatusDraft)
	r.back(store.StatusApplied)
	notSent(t, r.s, root)
	s := openWorkspace(t, root)
	notSent(t, s, root)
	wantCopies(t, root, "sent: "+sameLength, "sent.undone: "+firstResume, "sent.undone: "+thirdResume)
	holdsAsFound(t, s, root, roleIn(root))
}

// The shorter one: an Applied Application whose sent/ has no records.
func TestUndoNeverRecordsWhatIsInSent(t *testing.T) {
	t.Parallel()
	for _, manifest := range []bool{true, false} {
		for name, between := range map[string]func(r round){
			"straight back": func(round) {},
			// The same documents, so the move keeps and records sent/, and its Undo takes that back.
			"through a move that kept it": func(r round) {
				r.to(store.StatusApplied)
				if got := listed(t, r.s, r.root); len(got) == 0 {
					t.Error("the Owner's own move recorded nothing")
				}
				r.back(store.StatusDraft)
			},
		} {
			t.Run(name+map[bool]string{true: ", with a manifest", false: ", without"}[manifest], func(t *testing.T) {
				t.Parallel()
				root := recoveryWorkspace(t, store.StatusDraft)
				newRound(t, root, 0).to(store.StatusApplied)
				db := sqliteDB(t, root)
				if _, err := db.Exec("DELETE FROM application_sent_files"); err != nil {
					t.Fatal(err)
				}
				_ = db.Close()
				if !manifest {
					removeFile(t, filepath.Join(roleIn(root), "sent", "manifest.yml"))
				}
				r := newRound(t, root, time.Minute)
				notSent(t, r.s, root)
				r.to(store.StatusDraft)
				between(r)
				r.back(store.StatusApplied)
				notSent(t, r.s, root)
				s := openWorkspace(t, root)
				notSent(t, s, root)
				backupWorks(t, s)
			})
		}
	}
}

// An Undo back to Applied keeps the records of what really was sent.
func TestUndoKeepsTheRecordsOfWhatWasSent(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, time.Minute)
	r.to(store.StatusApplied)
	want := listed(t, r.s, root)
	r.to(store.StatusInterviewing)
	r.back(store.StatusApplied)
	s := openWorkspace(t, root)
	sentIs(t, s, root, firstResume)
	if got := listed(t, s, root); !slices.Equal(got, want) || len(got) == 0 {
		t.Errorf("listed = %q, want %q", got, want)
	}
}

// One folder with more in it than was recorded is unclear, as is one that cannot be read in full.
func TestOneCopyWithMoreInItIsLeft(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, aside string){
		"a letter": func(t *testing.T, aside string) { putText(t, filepath.Join(aside, "cover-letter.md"), "never sent") },
		"a folder that cannot be read": func(t *testing.T, aside string) {
			if runtime.GOOS == "windows" || os.Getuid() == 0 {
				t.Skip("nothing is unreadable here")
			}
			closed := filepath.Join(aside, "closed")
			putText(t, filepath.Join(closed, "cover-letter.md"), "never sent")
			if err := os.Chmod(closed, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := recoveryWorkspace(t, store.StatusDraft)
			newRound(t, root, 0).to(store.StatusApplied)
			rename(t, root, "sent", "sent.undone-2026-10-02")
			aside := filepath.Join(roleIn(root), "sent.undone-2026-10-02")
			spoil(t, aside)
			for range 2 {
				s := openWorkspace(t, root)
				if withText(s.NewPrivacyNotes(), "`jobs/SWE/role/sent/` is missing") == "" {
					t.Errorf("notes = %q", s.NewPrivacyNotes())
				}
				wantCopies(t, root, "sent.undone: "+firstResume)
				if name == "a letter" {
					holdsAsFound(t, s, root, roleIn(root))
				}
			}
		})
	}
}

// A file put into sent/ after it was recorded is not in the list of what was sent.
func TestOnlyRecordedFilesAreListedAsSent(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	r := newRound(t, root, 0)
	r.to(store.StatusApplied)
	want := listed(t, r.s, root)
	putText(t, filepath.Join(roleIn(root), "sent", "cover-letter.md"), "never sent")
	if got := listed(t, openWorkspace(t, root), root); !slices.Equal(got, want) || len(got) == 0 {
		t.Errorf("listed = %q, want %q", got, want)
	}
}

// Once the records of missing files are under another name, nobody is told to put them into sent/.
func TestTheWarningFollowsTheRecords(t *testing.T) {
	t.Parallel()
	root := recoveryWorkspace(t, store.StatusDraft)
	newRound(t, root, 0).to(store.StatusApplied)
	if err := os.Rename(filepath.Join(roleIn(root), "sent"), filepath.Join(t.TempDir(), "taken")); err != nil {
		t.Fatal(err)
	}
	const old, now = "`jobs/SWE/role/sent/` is not as", "`jobs/SWE/role/sent.earlier-2026-10-01/` is not as"
	r := newRound(t, root, time.Minute)
	told := func(want, not string) {
		t.Helper()
		if notes := r.s.NewPrivacyNotes(); withText(notes, want) == "" || withText(notes, not) != "" {
			t.Errorf("notes = %q", notes)
		}
	}
	told(old, now)
	r.to(store.StatusDraft)
	rewrite(t, r.s, root, secondResume)
	r.to(store.StatusApplied)
	told(now, old)
	r.back(store.StatusDraft)
	told(old, now)
}
