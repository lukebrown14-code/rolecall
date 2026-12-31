package tracker_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// editExtra is what a save must give back as it was: a key the save does not touch.
const editExtra = "jd_completeness: summary\n"

// saveEdit saves plan over name through the Session, as the desktop Edit does.
func (b *moveBench) saveEdit(name string, plan *tracker.EditPlan) (bool, error) {
	b.t.Helper()
	return b.SaveEdit(b.t.Context(), filepath.Join(b.root, "jobs", "SWE", name), func(*store.Store) *tracker.EditPlan { return plan })
}

func titled(title string) *tracker.EditPlan {
	return &tracker.EditPlan{Patch: tracker.EditPatch{Scalars: map[string]string{"title": title}}}
}

func TestEditIsUndoneByteForByte(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusApplied, editExtra, "jd.md", "sent/jd.md", "out/Resume.pdf")
	meta, files := b.meta("role"), b.files()
	if wrote, err := b.saveEdit("role", titled("Staff Engineer")); !wrote || err != nil {
		t.Fatalf("SaveEdit = %v, %v", wrote, err)
	}
	if b.meta("role") == meta {
		t.Fatal("the edit changed nothing")
	}
	if u := b.undo1(); !u.Edit || !u.Wrote || u.Changed {
		t.Errorf("Undone = %+v", u)
	}
	if got := b.meta("role"); got != meta {
		t.Errorf("meta.yml is\n%s\nwant\n%s", got, meta)
	}
	if got := b.files(); got != files {
		t.Errorf("the undo changed another file:\n%s\nwant\n%s", got, files)
	}
	if b.UndoCount() != 0 {
		t.Error("the undo stayed on the stack")
	}
}

func TestEditOfTheAdIsUndone(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusApplied, editExtra, "jd.md")
	jd := filepath.Join(b.root, "jobs", "SWE", "role", "jd.md")
	b.write(jd, "Old ad.\r\n")
	meta := b.meta("role")
	plan := &tracker.EditPlan{Patch: tracker.EditPatch{Scalars: map[string]string{"fit": "Good"}}, Ad: &tracker.AdSave{Text: "New ad.", Completeness: "full"}}
	if wrote, err := b.saveEdit("role", plan); !wrote || err != nil {
		t.Fatalf("SaveEdit = %v, %v", wrote, err)
	}
	if got := b.text(jd); got != "New ad.\n" {
		t.Fatalf("jd.md is %q", got)
	}
	if u := b.undo1(); !u.Wrote {
		t.Errorf("Undone = %+v", u)
	}
	if b.text(jd) != "Old ad.\r\n" || b.meta("role") != meta {
		t.Errorf("after the undo jd.md is %q and meta.yml\n%s", b.text(jd), b.meta("role"))
	}
}

// A file changed since the edit is not written over: the undo is refused, said, and
// dropped, so the next Undo reaches the change before it.
func TestEditUndoRefusedWhenChangedSince(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusLead, editExtra)
	b.move(a, store.StatusDraft)
	if _, err := b.saveEdit("role", titled("Staff Engineer")); err != nil {
		t.Fatal(err)
	}
	// Another writer changes the record after the edit.
	if err := b.store.Patch(filepath.Join(b.root, "jobs", "SWE", "role"), map[string]string{"fit": "Good"}); err != nil {
		t.Fatal(err)
	}
	mine := b.meta("role")
	if u := b.undo1(); !u.Changed || u.ChangedFile != "meta.yml" || u.Wrote {
		t.Errorf("Undone = %+v", u)
	}
	if b.meta("role") != mine {
		t.Error("a refused undo wrote meta.yml")
	}
	if u := b.undo1(); u.Edit || !u.Wrote {
		t.Errorf("the next Undo = %+v, want the move", u)
	}
	b.wantStatus("role", store.StatusLead)
}

// An undo that fails part way stays on the stack, and the next one finishes it.
func TestEditUndoThatFailsCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusApplied, editExtra, "jd.md")
	jd := filepath.Join(b.root, "jobs", "SWE", "role", "jd.md")
	was, meta := b.text(jd), b.meta("role")
	if _, err := b.saveEdit("role", &tracker.EditPlan{Ad: &tracker.AdSave{Text: "New ad.", Completeness: "full"}}); err != nil {
		t.Fatal(err)
	}
	b.failOn("role", "jd.md")
	if _, err := b.Undo(); !diskFull(err) {
		t.Fatalf("Undo = %v, want the disk error", err)
	}
	if b.UndoCount() != 1 {
		t.Fatal("the failed undo was dropped")
	}
	b.heal()
	if u := b.undo1(); !u.Wrote {
		t.Errorf("Undone = %+v", u)
	}
	if b.text(jd) != was || b.meta("role") != meta {
		t.Errorf("after the second try jd.md is %q and meta.yml\n%s", b.text(jd), b.meta("role"))
	}
}

// A save that wrote meta.yml and then failed on jd.md says it wrote, and Undo takes that
// part back.
func TestEditThatPartlyFailedCanBeUndone(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusApplied, editExtra, "jd.md")
	meta := b.meta("role")
	b.failOn("role", "jd.md")
	plan := &tracker.EditPlan{Patch: tracker.EditPatch{Scalars: map[string]string{"title": "Staff"}}, Ad: &tracker.AdSave{Text: "New ad."}}
	wrote, err := b.saveEdit("role", plan)
	if !wrote || !diskFull(err) {
		t.Fatalf("SaveEdit = %v, %v", wrote, err)
	}
	b.heal()
	b.undo1()
	if b.meta("role") != meta {
		t.Errorf("meta.yml is\n%s\nwant\n%s", b.meta("role"), meta)
	}
}

func TestEditThatWritesNothingLeavesNoUndo(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusApplied, editExtra)
	if wrote, err := b.saveEdit("role", nil); wrote || err != nil {
		t.Fatalf("SaveEdit = %v, %v", wrote, err)
	}
	if wrote, err := b.saveEdit("role", &tracker.EditPlan{}); wrote || err != nil {
		t.Fatalf("SaveEdit of an empty plan = %v, %v", wrote, err)
	}
	if b.UndoCount() != 0 {
		t.Error("a save that wrote nothing can be undone")
	}
}

func (b *moveBench) text(path string) string {
	b.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		b.t.Fatal(err)
	}
	return string(data)
}
