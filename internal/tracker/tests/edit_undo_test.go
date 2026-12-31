package tracker_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// adMadeMeanwhile is a disk that cannot swap, on which another program makes jd.md while the name has no
// file.
type adMadeMeanwhile struct {
	store.OSFiles
	path, text string
}

func (adMadeMeanwhile) Swap(string, string) error { return errors.ErrUnsupported }

func (d adMadeMeanwhile) Rename(from, to string) error {
	err := d.OSFiles.Rename(from, to)
	if err == nil && from == d.path {
		err = os.WriteFile(from, []byte(d.text), 0o600)
	}
	return err
}

// reopenWith starts a new Session over the Workspace on files.
func (b *moveBench) reopenWith(files store.FileSystem) {
	b.t.Helper()
	if err := b.store.Close(); err != nil {
		b.t.Fatal(err)
	}
	s, err := store.OpenWithFileSystem(b.root, files)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = s.Close() })
	b.store, b.Session = s, tracker.NewSession(s, func() time.Time { return b.now })
}

// Undo holds only what the Edit wrote, and never another program's ad.
func TestARefusedAdIsNotUndone(t *testing.T) {
	t.Parallel()
	const theirs = "Another program's ad.\n"
	for name, c := range map[string]struct {
		theirs string
		patch  tracker.EditPatch
		undo   int
	}{
		"only the ad":      {theirs: theirs},
		"with the same ad": {theirs: "New ad.\n"},
		"another part too": {theirs, tracker.EditPatch{Scalars: map[string]string{"title": "Staff Engineer"}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newMoveBench(t)
			b.add("role", store.StatusApplied, editExtra, "jd.md")
			jd := filepath.Join(b.root, "jobs", "SWE", "role", "jd.md")
			b.write(jd, "Old ad.\n")
			meta := b.meta("role")
			b.reopenWith(adMadeMeanwhile{path: jd, text: c.theirs})
			wrote, err := b.saveEdit("role", &tracker.EditPlan{Patch: c.patch, Ad: &tracker.AdSave{Text: "New ad.", Completeness: "full"}})
			if err == nil || store.Made(err) || wrote != (c.undo > 0) || b.UndoCount() != c.undo {
				t.Fatalf("SaveEdit = %v, %v with %d to undo, want %d", wrote, err, b.UndoCount(), c.undo)
			}
			if c.undo > 0 {
				if u := b.undo1(); !u.Wrote || u.Changed {
					t.Errorf("Undone = %+v", u)
				}
			}
			if got := b.meta("role"); got != meta {
				t.Errorf("meta.yml is\n%s\nwant\n%s", got, meta)
			}
			if got, err := os.ReadFile(jd); err != nil || string(got) != c.theirs {
				t.Errorf("jd.md is %q, %v; want the other program's", got, err)
			}
		})
	}
}

// changedAttachment is a disk on which another program writes in the file at path just after Rolecall
// saved it, and which then confirms nothing.
type changedAttachment struct {
	store.OSFiles
	path    string
	changed *bool
}

func (d changedAttachment) after(to string, err error) error {
	if err == nil && to == d.path && !*d.changed {
		*d.changed = true
		return os.WriteFile(to, []byte("another program's"), 0o600)
	}
	return err
}

func (d changedAttachment) Swap(a, b string) error      { return d.after(b, d.OSFiles.Swap(a, b)) }
func (d changedAttachment) RenameNew(a, b string) error { return d.after(b, d.OSFiles.RenameNew(a, b)) }

func (d changedAttachment) SyncDir(path string) error {
	if *d.changed {
		return errors.New("injected disk failure")
	}
	return d.OSFiles.SyncDir(path)
}

// An attachment that another program changed at once is not Rolecall's to undo.
func TestAChangedAttachmentIsNotUndone(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("role", store.StatusApplied, editExtra, "jd.md")
	folder := filepath.Join(b.root, "jobs", "SWE", "role")
	slot, err := store.ApplicationSlot(folder, store.AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "attached", "resume", "Mine.pdf")
	b.reopenWith(changedAttachment{path: path, changed: new(bool)})
	_, err = b.Attach(slot, "Mine.pdf", strings.NewReader("my file"), "")
	if err == nil || store.Made(err) || !strings.Contains(err.Error(), "another program changed") || b.UndoCount() != 0 {
		t.Errorf("Attach = %v with %d to undo, want an error and none", err, b.UndoCount())
	}
	if got := b.text(path); got != "another program's" {
		t.Errorf("Mine.pdf holds %q", got)
	}
}
