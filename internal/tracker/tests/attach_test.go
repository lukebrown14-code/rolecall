package tracker_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func (b *moveBench) slot(name, document string) store.Slot {
	b.t.Helper()
	slot, err := store.ApplicationSlot(filepath.Join(b.root, "jobs", "SWE", name), document)
	if err != nil {
		b.t.Fatal(err)
	}
	return slot
}

// version is that of the file in slot now.
func (b *moveBench) version(slot store.Slot) string {
	b.t.Helper()
	a, err := b.store.Attached(slot)
	if err != nil {
		b.t.Fatal(err)
	}
	return a.Version()
}

func (b *moveBench) attach(slot store.Slot, name, text string) {
	b.t.Helper()
	if _, err := b.Attach(slot, name, strings.NewReader(text), b.version(slot)); err != nil {
		b.t.Fatalf("attach %s: %v", name, err)
	}
}

// file is the slot's file as "name: text", or "" for none.
func (b *moveBench) file(slot store.Slot) string {
	b.t.Helper()
	f, a, err := b.store.OpenAttached(slot)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		b.t.Fatal(err)
	}
	defer f.Close()
	text, err := io.ReadAll(f)
	if err != nil {
		b.t.Fatal(err)
	}
	return a.Name + ": " + string(text)
}

// Each attach, replacement and removal is one undo, back to nothing attached.
func TestUndoOfAttachedFiles(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "")
	for _, slot := range []store.Slot{b.slot("role", store.AttachedResume), b.slot("role", store.AttachedCoverLetter), store.CVSlot()} {
		want := []string{""}
		step := func(do func()) { do(); want = append(want, b.file(slot)) }
		step(func() { b.attach(slot, "One.pdf", "1") })
		step(func() { b.attach(slot, "Two.pdf", "22") })
		step(func() { b.attach(slot, "Two.pdf", "33") }) // the same name
		step(func() {
			if err := b.RemoveAttached(slot, b.version(slot)); err != nil {
				t.Fatal(err)
			}
		})
		step(func() { b.attach(slot, "Last.md", "4") })
		if !slices.Equal(want, []string{"", "One.pdf: 1", "Two.pdf: 22", "Two.pdf: 33", "", "Last.md: 4"}) {
			t.Fatalf("the steps left %q", want)
		}
		for i := len(want) - 2; i >= 0; i-- {
			u := b.undo1()
			if !u.Wrote || u.Changed || u.Attached == nil || *u.Attached != slot || u.Folder != slot.Folder() || u.FollowUp || u.Status != "" {
				t.Errorf("undo %d = %+v", i, u)
			}
			if got := b.file(slot); got != want[i] {
				t.Errorf("after undo %d: %q, want %q", i, got, want[i])
			}
		}
		if n := b.UndoCount(); n != 0 {
			t.Errorf("%d undos left", n)
		}
	}
}

// undo1 is an Undo of one thing.
func (b *moveBench) undo1() tracker.Undone {
	b.t.Helper()
	res, err := b.Undo()
	if err != nil || len(res.Items) != 1 || res.Bulk != 0 {
		b.t.Fatalf("Undo = %+v, %v", res, err)
	}
	return res.Items[0]
}

// A refused file changes nothing and leaves nothing to undo.
func TestRefusedAttachLeavesNoUndo(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "")
	slot := b.slot("role", store.AttachedResume)
	for _, tc := range []struct {
		name, text, was string
		want            error
	}{
		{"a.exe", "x", "", store.ErrAttachedType},
		{"../a.pdf", "x", "", store.ErrAttachedName},
		{"a.pdf", "", "", store.ErrAttachedEmpty},
		{"a.pdf", "x", "stale", store.ErrAttachedChanged},
	} {
		if _, err := b.Attach(slot, tc.name, strings.NewReader(tc.text), tc.was); !errors.Is(err, tc.want) {
			t.Errorf("Attach(%q) = %v, want %v", tc.name, err, tc.want)
		}
	}
	if err := b.RemoveAttached(slot, ""); !os.IsNotExist(err) {
		t.Errorf("RemoveAttached = %v", err)
	}
	if b.UndoCount() != 0 || b.file(slot) != "" {
		t.Errorf("%d undos, file %q", b.UndoCount(), b.file(slot))
	}
}

// An undo never reaches over a file someone else put there, nor into a deleted folder.
func TestUndoOfAnAttachedFileThatMovedOn(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "")
	b.add("zinc", store.StatusDraft, "")
	slot := b.slot("role", store.AttachedResume)
	b.attach(slot, "Mine.pdf", "mine")
	other, err := store.OpenWorkspace(b.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	u, err := store.ReadUpload("Newer.pdf", strings.NewReader("newer"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.Attach(slot, u, b.version(slot)); err != nil {
		t.Fatal(err)
	}
	if u := b.undo1(); !u.Changed || u.Wrote || u.Attached == nil {
		t.Errorf("undo = %+v, want Changed", u)
	}
	if got := b.file(slot); got != "Newer.pdf: newer" || b.UndoCount() != 0 {
		t.Errorf("file = %q, %d undos", got, b.UndoCount())
	}
	b.attach(slot, "Mine.pdf", "mine")
	// The newest records stay: a database without them is an older copy, which refuses every write.
	if _, _, err := other.Attach(b.slot("zinc", store.AttachedResume), u, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.store.Exclusively(t.Context(), func(*store.Store) error { return nil }); err != nil { // sees them
		t.Fatal(err)
	}
	b.remove("role")
	if u := b.undo1(); !u.Gone || u.Wrote || u.Attached == nil {
		t.Errorf("undo in a deleted folder = %+v, want Gone", u)
	}
}

// An undo that fails can be tried again.
func TestUndoOfAnAttachedFileCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "")
	slot := b.slot("role", store.AttachedResume)
	b.attach(slot, "One.pdf", "1")
	b.attach(slot, "Two.pdf", "2")
	b.fail = func(string) error { return errDisk }
	if res, err := b.Undo(); !diskFull(err) || res.Items[0].Wrote || b.UndoCount() != 2 {
		t.Errorf("Undo = %+v, %v with %d left", res, err, b.UndoCount())
	}
	if got := b.file(slot); got != "Two.pdf: 2" {
		t.Errorf("after the failure: %q", got)
	}
	b.heal()
	b.undo1()
	if got := b.file(slot); got != "One.pdf: 1" {
		t.Errorf("after the retry: %q", got)
	}
}

// An undo that was made and not confirmed is used up: the next Undo reaches the change before it.
func TestAnUndoThatIsNotConfirmedIsUsedUp(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusLead, "")
	b.move(a, store.StatusDraft)
	slot := b.slot("role", store.AttachedResume)
	b.attach(slot, "One.pdf", "1")
	b.lost = "One.pdf"
	res, err := b.Undo()
	if !store.Made(err) || !res.Items[0].Wrote || b.UndoCount() != 1 {
		t.Fatalf("Undo = %+v, %v with %d left", res, err, b.UndoCount())
	}
	b.lost = ""
	b.undo1()
	b.wantStatus("role", store.StatusLead)
}

// Moves and attached files share one stack, and an undone Applied sets aside the attached
// files it froze with the rest of sent/.
func TestUndoAcrossAMoveAndAnAttachedFile(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "", ready...)
	slot := b.slot("role", store.AttachedResume)
	b.attach(slot, "Sent.pdf", "sent")
	if r, err := b.Move(b.read("role"), store.StatusApplied, tracker.MoveOptions{}); err != nil || !r.MadeSent {
		t.Fatalf("Move = %+v, %v", r, err)
	}
	b.attach(slot, "Later.pdf", "later")
	sent := filepath.Join(b.root, "jobs", "SWE", "role", "sent", "attached", "resume", "Sent.pdf")
	if text, err := os.ReadFile(sent); err != nil || string(text) != "sent" {
		t.Errorf("sent/ = %q, %v", text, err)
	}
	b.undo1()
	if got := b.file(slot); got != "Sent.pdf: sent" || b.read("role").Status != store.StatusApplied {
		t.Errorf("after one undo: %q, %s", got, b.read("role").Status)
	}
	if u := b.undo1(); !u.SentSetAside || u.Attached != nil || b.read("role").Status != store.StatusDraft {
		t.Errorf("after two: %+v", u)
	}
	aside, err := filepath.Glob(filepath.Join(b.root, "jobs", "SWE", "role", "sent.undone-*", "attached", "resume", "Sent.pdf"))
	if err != nil || len(aside) != 1 {
		t.Errorf("set aside = %v, %v", aside, err)
	}
	if got := b.file(slot); got != "Sent.pdf: sent" {
		t.Errorf("the undone move changed the attached file: %q", got)
	}
}

// The files the undo stack holds in memory are bounded: the oldest undo goes first.
func TestUndoOfAttachedFilesIsBounded(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "")
	slot := b.slot("role", store.AttachedResume)
	big := bytes.Repeat([]byte("x"), store.MaxAttachedSize)
	for i := range 8 {
		if _, err := b.Attach(slot, fmt.Sprintf("%d.pdf", i), bytes.NewReader(big), b.version(slot)); err != nil {
			t.Fatal(err)
		}
	}
	if n := b.UndoCount(); n != 5 {
		t.Errorf("%d undos kept, want 5", n)
	}
	for b.UndoCount() > 0 {
		b.undo1()
	}
	if a, err := b.store.Attached(slot); err != nil || a == nil || a.Name != "2.pdf" {
		t.Errorf("undone to %v, %v", a, err)
	}
}

// Requests at once, each from what it last read, leave one whole file, and the undos of
// those that were carried out lead back to the first.
func TestManyRequestsAttachAtOnce(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusDraft, "", ready...)
	slot := b.slot("role", store.AttachedResume)
	b.attach(slot, "First.pdf", "first")
	was := b.version(slot)
	var wg sync.WaitGroup
	var mu sync.Mutex
	attached := 0
	for i := range 8 {
		wg.Go(func() {
			_, err := b.Attach(slot, fmt.Sprintf("%d.pdf", i%2), strings.NewReader(strings.Repeat(fmt.Sprint(i), 4000)), was)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				attached++
			} else if !errors.Is(err, store.ErrAttachedChanged) {
				t.Error(err)
			}
		})
	}
	wg.Go(func() {
		if _, err := b.Move(b.read("role"), store.StatusApplied, tracker.MoveOptions{}); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if attached != 1 || b.UndoCount() != 3 {
		t.Errorf("%d attached, %d undos", attached, b.UndoCount())
	}
	frozen, err := filepath.Glob(filepath.Join(b.root, "jobs", "SWE", "role", "sent", "attached", "resume", "*"))
	if err != nil || len(frozen) != 1 {
		t.Errorf("sent/ holds %v, %v", frozen, err)
	}
	b.undo1()
	b.undo1()
	if got := b.file(slot); got != "First.pdf: first" {
		t.Errorf("undone to %q", got)
	}
}

func TestCoverage(t *testing.T) {
	t.Parallel()
	const resumePDF, letterPDF = "out/Owner Resume Role.pdf", "out/Owner Role Cover Letter.pdf"
	const resumeFile, letterFile = "attached/resume/Mine Cover Letter.pdf", "attached/cover-letter/Mine Resume.txt"
	for i, tc := range []struct {
		extra      string
		files      []string
		have, need int
		documents  string
	}{
		{"", nil, 0, 2, ""},
		{"", []string{"resume.md", "cover-letter.md"}, 0, 2, store.DocsWritten},
		{"", []string{resumePDF}, 1, 2, ""},
		{"", []string{resumePDF, letterPDF}, 2, 2, store.DocsReady},
		{"", []string{resumeFile}, 1, 2, ""},
		{"", []string{letterFile}, 1, 2, ""},
		{"", []string{resumeFile, letterFile}, 2, 2, ""},
		{"", []string{resumeFile, letterPDF}, 2, 2, ""},
		{"", []string{resumeFile, resumePDF}, 1, 2, ""},
		{"resume_only: true\n", nil, 0, 1, ""},
		{"resume_only: true\n", []string{resumeFile}, 1, 1, ""},
		{"resume_only: true\n", []string{resumePDF}, 1, 1, store.DocsReady},
		{"resume_only: true\n", []string{letterFile, letterPDF}, 0, 1, ""},
	} {
		b := newMoveBench(t)
		a := b.add(fmt.Sprintf("role%d", i), store.StatusDraft, tc.extra, tc.files...)
		c := tracker.CoverageOf(a)
		if c.Have != tc.have || c.Need() != tc.need || a.Documents != tc.documents {
			t.Errorf("%s%v: %d of %d, %q; want %d of %d, %q", tc.extra, tc.files, c.Have, c.Need(), a.Documents, tc.have, tc.need, tc.documents)
		}
		if c.Documents[0].Document != store.AttachedResume || (c.Documents[0].Attached != nil) != slices.Contains(tc.files, resumeFile) {
			t.Errorf("%v: the Resume = %+v", tc.files, c.Documents[0])
		}
		// What is attached never makes an Application Ready.
		if tracker.NeedsForce(a, store.StatusApplied) == (tc.documents == store.DocsReady) {
			t.Errorf("%v: NeedsForce = %v", tc.files, tracker.NeedsForce(a, store.StatusApplied))
		}
	}
}
