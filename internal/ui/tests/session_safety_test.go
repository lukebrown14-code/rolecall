package ui_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/ui"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// These tests change files behind the model's back, or make a write fail, and hold the
// feedback line to what is really on disk.

// failFS is the OS with renames that fail where fail says so.
type failFS struct{ fail func(to string) bool }

func (failFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (f failFS) Rename(from, to string) error {
	if f.fail != nil && f.fail(to) {
		return errors.New("disk full")
	}
	return os.Rename(from, to)
}
func (failFS) Remove(p string) error                     { return os.Remove(p) }
func (failFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (failFS) Mkdir(p string, mode os.FileMode) error    { return os.Mkdir(p, mode) }
func (failFS) RemoveAll(p string) error                  { return os.RemoveAll(p) }
func (failFS) SyncDir(string) error                      { return nil }

// safetyBench is a model over a Workspace holding only Applications safe-1, safe-2… of one
// Status, newest title first in no order that matters, opened on their screen.
type safetyBench struct {
	t     *testing.T
	root  string
	store *store.Store
	fs    *failFS
	m     tea.Model
}

func newSafetyBench(t *testing.T, n int, status, screen string) *safetyBench {
	t.Helper()
	b := &safetyBench{t: t, root: t.TempDir(), fs: &failFS{}}
	for i := range n {
		folder := b.folder(i + 1)
		if err := os.MkdirAll(filepath.Join(folder, "out"), 0o700); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{
			"meta.yml": "schema: 1\ntitle: Role " + string(rune('1'+i)) + "\ncompany: Fictional Labs\ntrack: SWE\n" +
				"status_log:\n  - {status: " + status + ", at: 2026-09-20T01:00:00Z}\n",
			"resume.md": "resume", "cover-letter.md": "letter",
			"out/Owner Resume Role.pdf": "%PDF", "out/Owner Role Cover Letter.pdf": "%PDF",
		} {
			if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	s, err := store.OpenWithFileSystem(b.root, failFS{func(to string) bool { return b.fs.fail != nil && b.fs.fail(to) }})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ui.New(s, fixtureClock, ui.WithExternalRunner(fakeExternal(t)), ui.WithTicker(heldTick))
	if err != nil {
		t.Fatal(err)
	}
	b.store, b.m = s, runMsg(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	b.keys(screen)
	return b
}

func (b *safetyBench) folder(i int) string {
	return filepath.Join(b.root, "jobs", "SWE", "safe-"+string(rune('0'+i)))
}

func (b *safetyBench) keys(keys ...string) { b.t.Helper(); b.m = driveModel(b.t, b.m, keys...) }

// setStatus is another program moving an Application.
func (b *safetyBench) setStatus(i int, status string) {
	b.t.Helper()
	if wrote, err := b.store.AppendStatus(b.folder(i), status, fixtureNow); err != nil || !wrote {
		b.t.Fatal(wrote, err)
	}
}

func (b *safetyBench) meta(i int) string {
	b.t.Helper()
	text, err := os.ReadFile(filepath.Join(b.folder(i), "meta.yml"))
	if err != nil {
		b.t.Fatal(err)
	}
	return string(text)
}

func (b *safetyBench) says(want string) {
	b.t.Helper()
	if view := chipped(b.m.View().Content); !strings.Contains(view, want) {
		b.t.Errorf("want %q:\n%s", want, view)
	}
}

func (b *safetyBench) saysNot(unwanted string) {
	b.t.Helper()
	if view := chipped(b.m.View().Content); strings.Contains(view, unwanted) {
		b.t.Errorf("says %q:\n%s", unwanted, view)
	}
}

func (b *safetyBench) remove(path string) {
	b.t.Helper()
	if err := os.RemoveAll(path); err != nil {
		b.t.Fatal(err)
	}
}

// A key on a row that another program moved writes nothing, says where the Application is
// now and shows it there.
func TestAStaleRowIsNotChanged(t *testing.T) {
	for _, tc := range []struct{ status, screen, now, keys, want string }{
		{store.StatusDraft, "2", store.StatusApplied, "x", "Not dismissed · changed to Applied elsewhere · Role 1 (Fictional Labs)"},
		{store.StatusDraft, "2", store.StatusDismissed, "ma", "Not moved · changed to Dismissed elsewhere · Role 1 (Fictional Labs)"},
		{store.StatusApplied, "3", store.StatusRejected, "l", "Follow-up not recorded · changed to Rejected elsewhere · Role 1 (Fictional Labs)"},
	} {
		b := newSafetyBench(t, 1, tc.status, tc.screen)
		b.setStatus(1, tc.now)
		before := b.meta(1)
		b.keys(tc.keys)
		b.says(tc.want)
		if b.meta(1) != before {
			t.Errorf("%q wrote to a changed Application:\n%s", tc.keys, b.meta(1))
		}
		b.saysNot("u undo")
	}

	b := newSafetyBench(t, 1, store.StatusDraft, "2")
	b.remove(b.folder(1))
	b.keys("enter", "ma") // from the detail, which closes with it
	b.says("Not moved · its folder is gone · Role 1 (Fictional Labs)")
	b.says("Drafts 0")
}

// A bulk move counts apart those that changed elsewhere.
func TestABulkMoveCountsThoseThatChanged(t *testing.T) {
	b := newSafetyBench(t, 3, store.StatusLead, "1")
	b.setStatus(2, store.StatusDraft)
	b.keys("V", "x", "y")
	b.says("Dismissed · 2 Applications · 1 changed elsewhere")
	if strings.Contains(b.meta(2), "Dismissed") {
		t.Errorf("a Draft it did not name was dismissed:\n%s", b.meta(2))
	}

	b = newSafetyBench(t, 2, store.StatusLead, "1")
	b.keys("V", "m")
	b.setStatus(1, store.StatusApplied)
	b.remove(b.folder(2))
	b.keys("d")
	b.says("Not moved · 2 Applications changed elsewhere")
	b.saysNot("u undo")
}

// PDFs deleted since the row was read are missed: the move asks, for one and for several.
func TestAppliedAsksWhenThePDFsWereDeletedSince(t *testing.T) {
	b := newSafetyBench(t, 1, store.StatusDraft, "2")
	b.remove(filepath.Join(b.folder(1), "out"))
	b.keys("ma")
	b.says("Docs not Ready")
	b.says("2 of 4 Document steps")
	if strings.Contains(b.meta(1), "Applied") {
		t.Fatal("moved before asking")
	}
	b.keys("y")
	b.says("Moved to Applied · Role 1 (Fictional Labs)")

	b = newSafetyBench(t, 3, store.StatusDraft, "2")
	b.remove(filepath.Join(b.folder(2), "out"))
	b.keys("V", "ma")
	b.says("Move 3 Applications to Applied?")
	b.says("⚠ 1 without Ready Documents.")
	if strings.Contains(b.meta(1)+b.meta(2)+b.meta(3), "Applied") {
		t.Fatal("moved before asking")
	}
	b.keys("y")
	b.says("Moved to Applied · 3 Applications")
}

// A close reason that could not be saved is an error, never a saved reason.
func TestAFailedCloseReasonIsShown(t *testing.T) {
	for _, tc := range []struct {
		name    string
		n, fail int // how many Applications, and which one's write fails
		want    string
	}{
		{"one", 1, 1, "✘ Close reason not saved: disk full"},
		{"several", 3, 1, "✘ Close reason not saved: disk full"},
		{"some", 3, 3, "✘ Close reason saved for 2 of 3 Applications: disk full"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSafetyBench(t, tc.n, store.StatusApplied, "3")
			if tc.n > 1 {
				b.keys("V")
			}
			b.keys("mr")
			b.fs.fail = func(to string) bool { return to == filepath.Join(b.folder(tc.fail), "meta.yml") }
			b.keys("4")
			b.says(tc.want)
			b.saysNot("Salary")
			if strings.Contains(b.meta(tc.fail), "close_reason") {
				t.Errorf("saved after all:\n%s", b.meta(tc.fail))
			}
		})
	}
}

// One reopened while the pop-up was open takes no close reason, and the toast says so.
func TestACloseReasonSkipsOneReopenedElsewhere(t *testing.T) {
	b := newSafetyBench(t, 1, store.StatusApplied, "3")
	b.keys("mr")
	b.setStatus(1, store.StatusInterviewing)
	b.keys("4")
	b.says("Close reason not saved · changed to Interviewing elsewhere · Role 1 (Fictional Labs)")
	if strings.Contains(b.meta(1), "close_reason") {
		t.Errorf("an Interviewing Application has a close reason:\n%s", b.meta(1))
	}

	b = newSafetyBench(t, 3, store.StatusApplied, "3")
	b.keys("V", "mr")
	b.setStatus(2, store.StatusInterviewing)
	b.keys("4")
	b.says("Moved to Rejected · 3 Applications · Salary · 1 changed elsewhere")
}

// u says when the Application's folder is gone, and the next u reaches the move before it.
func TestUndoSaysTheFolderIsGone(t *testing.T) {
	b := newSafetyBench(t, 2, store.StatusLead, "1")
	b.keys("*", "x", "x") // Role 1 or 2, then the other
	first, second := 1, 2
	b.remove(b.folder(second))
	b.keys("u")
	b.says("Not undone · its folder is gone · Role 2 (Fictional Labs)")
	b.keys("u")
	b.says("Undone · back to Lead · on Leads · Role 1 (Fictional Labs)")
	if !strings.HasSuffix(strings.TrimSpace(b.meta(first)), "{status: Lead, at: 2026-10-01T00:00:00Z}") {
		t.Errorf("not put back:\n%s", b.meta(first))
	}
}

// A bulk undo counts only what moved back.
func TestABulkUndoCountsWhatMovedBack(t *testing.T) {
	b := newSafetyBench(t, 4, store.StatusLead, "1")
	b.keys("V", "x", "y")
	b.setStatus(1, store.StatusApplied)
	b.remove(b.folder(3))
	b.keys("u")
	b.says("Undone · 2 Applications moved back · 1 changed since · 1 gone")
}

// An undo that failed on its way is finished by the next u.
func TestUndoCanBeTriedAgain(t *testing.T) {
	b := newSafetyBench(t, 1, store.StatusDraft, "2")
	b.keys("ma")
	b.fs.fail = func(to string) bool { return strings.Contains(to, "sent.undone") }
	b.keys("u")
	b.says("disk full")
	b.fs.fail = nil
	b.keys("esc", "u")
	b.says("Undone · back to Draft · on Drafts · Role 1 (Fictional Labs) · its sent copy set aside")
	if _, err := os.Stat(filepath.Join(b.folder(1), "sent")); !os.IsNotExist(err) {
		t.Errorf("sent/ stayed: %v", err)
	}
}

// u leaves a follow-up recorded since by another program, and says so.
func TestUndoKeepsANewerFollowUp(t *testing.T) {
	b := newSafetyBench(t, 1, store.StatusApplied, "3")
	b.keys("l")
	if err := b.store.SetFollowedUp(b.folder(1), "2026-10-03"); err != nil {
		t.Fatal(err)
	}
	b.keys("u")
	b.says("Not undone · follow-up changed since · Role 1 (Fictional Labs)")
	if !strings.Contains(b.meta(1), "2026-10-03") {
		t.Errorf("overwritten:\n%s", b.meta(1))
	}
}

// An undo is never silent: one whose row had dropped off the list, as it does while
// meta.yml is being replaced, still says what it did and brings the row back.
func TestUndoSaysWhatItDidToARowThatIsMissing(t *testing.T) {
	for _, tc := range []struct{ status, screen, keys, missing, want string }{
		{store.StatusLead, "1", "md", "Drafts 0", "Undone · back to Lead · on Leads · Role 1 (Fictional Labs)"},
		{store.StatusApplied, "3", "l", "Pipeline 0", "Undone · follow-up not recorded · Role 1 (Fictional Labs)"},
	} {
		b := newSafetyBench(t, 1, tc.status, tc.screen)
		b.keys(tc.keys)
		path := filepath.Join(b.folder(1), "meta.yml")
		if err := os.Rename(path, path+".bak"); err != nil {
			t.Fatal(err)
		}
		b.m = runMsg(t, b.m, watch.Changed{Folders: []string{b.folder(1)}})
		if err := os.Rename(path+".bak", path); err != nil {
			t.Fatal(err)
		}
		b.says(tc.missing)
		b.keys("u")
		b.says(tc.want)
	}
}
