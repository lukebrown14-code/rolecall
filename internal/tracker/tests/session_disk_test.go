package tracker_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// These tests hold a Session to the files on disk, whatever its caller read before.

// setStatus is another writer moving name on.
func (b *moveBench) setStatus(name, status string) {
	b.t.Helper()
	if wrote, err := b.store.AppendStatus(b.read(name).Folder, status, b.now); err != nil || !wrote {
		b.t.Fatalf("%s to %s: %v %v", name, status, wrote, err)
	}
}

func (b *moveBench) remove(name string, path ...string) {
	b.t.Helper()
	if err := os.RemoveAll(filepath.Join(append([]string{b.root, "jobs", "SWE", name}, path...)...)); err != nil {
		b.t.Fatal(err)
	}
}

// Every change refuses an Application that is not where its caller read it, says where it
// is now, writes nothing and leaves nothing to undo.
func TestAChangeFromAStaleReadIsRefused(t *testing.T) {
	move := func(status string, force bool) func(*moveBench, store.Application) error {
		return func(b *moveBench, a store.Application) error {
			_, err := b.Move(a, status, tracker.MoveOptions{Force: force})
			return err
		}
	}
	dismiss := func(b *moveBench, a store.Application) error { _, err := b.Dismiss(a); return err }
	followUp := func(b *moveBench, a store.Application) error { _, err := b.RecordFollowUp(a); return err }
	for _, tc := range []struct {
		name, was, now string // now "" deletes the folder
		change         func(*moveBench, store.Application) error
	}{
		{"dismiss a sent one", store.StatusDraft, store.StatusApplied, dismiss},
		{"dismiss a gone one", store.StatusDraft, "", dismiss},
		{"apply a dismissed one", store.StatusDraft, store.StatusDismissed, move(store.StatusApplied, true)},
		{"apply a dismissed one, unforced", store.StatusDraft, store.StatusDismissed, move(store.StatusApplied, false)},
		{"move where it already went", store.StatusLead, store.StatusDraft, move(store.StatusDraft, false)},
		{"move a gone one", store.StatusApplied, "", move(store.StatusOffer, false)},
		{"follow up a closed one", store.StatusApplied, store.StatusRejected, followUp},
		{"follow up a gone one", store.StatusApplied, "", followUp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newMoveBench(t)
			a := b.add("role", tc.was, "", ready...)
			if tc.now == "" {
				b.remove("role")
			} else {
				b.setStatus("role", tc.now)
			}
			before := b.tree()
			err := tc.change(b, a)
			var changed *tracker.ChangedError
			if !errors.As(err, &changed) || changed.Folder != a.Folder || changed.Status != tc.now {
				t.Errorf("%v, want a ChangedError at %q", err, tc.now)
			}
			if b.tree() != before || b.UndoCount() != 0 {
				t.Errorf("a refused change wrote or can be undone")
			}
		})
	}
}

// Two requests made from one read of a Draft: one is carried out and the other refused,
// whichever comes first. Run it with -race -count=50.
func TestTwoRequestsFromOneReadMoveOnce(t *testing.T) {
	b := newMoveBench(t)
	const each = 6
	var drafts []store.Application
	for i := range each {
		drafts = append(drafts, b.add(fmt.Sprintf("draft-%d", i), store.StatusDraft, "", ready...))
	}
	errs := make([][3]error, each)
	var wg sync.WaitGroup
	for i, a := range drafts {
		wg.Go(func() { _, errs[i][0] = b.Move(a, store.StatusApplied, tracker.MoveOptions{}) })
		wg.Go(func() { _, errs[i][1] = b.Dismiss(a) })
		wg.Go(func() {
			moved, err := b.MoveBulk([]store.Application{a}, store.StatusLead, false)
			if err == nil && len(moved) == 1 && moved[0].Changed {
				err = &tracker.ChangedError{}
			}
			errs[i][2] = err
		})
	}
	wg.Wait()
	for i, a := range drafts {
		refused := 0
		for _, err := range errs[i] {
			var changed *tracker.ChangedError
			if errors.As(err, &changed) {
				refused++
			} else if err != nil {
				t.Errorf("%s: %v", a.Title, err)
			}
		}
		if now := b.read(a.Title); refused != 2 || len(now.StatusLog) != 2 {
			t.Errorf("%s: %d refused, want 2:\n%s", a.Title, refused, b.meta(a.Title))
		}
	}
	if b.UndoCount() != each {
		t.Errorf("%d undos, want %d", b.UndoCount(), each)
	}
}

// Ready is worked out again before a move to Applied: PDFs deleted since the caller looked
// are missed.
func TestMoveToAppliedLooksForThePDFsAgain(t *testing.T) {
	b := newMoveBench(t)
	one, two := b.add("one", store.StatusDraft, "", ready...), b.add("two", store.StatusDraft, "", ready...)
	b.remove("two", "out")
	before := b.tree()
	var nr *tracker.NotReadyError
	if _, err := b.Move(two, store.StatusApplied, tracker.MoveOptions{}); !errors.As(err, &nr) || nr.Missing != "Resume PDF and Cover Letter PDF not built" {
		t.Errorf("one: %v", err)
	}
	if moved, err := b.MoveBulk([]store.Application{one, two}, store.StatusApplied, false); !errors.As(err, &nr) || len(moved) != 0 {
		t.Errorf("bulk: %+v %v", moved, err)
	}
	if b.tree() != before || b.UndoCount() != 0 {
		t.Error("a refused move wrote or can be undone")
	}
}

// What an undo puts back is what the move found on disk, not what its caller had read.
func TestUndoPutsBackWhatWasOnDisk(t *testing.T) {
	b := newMoveBench(t)
	a := b.add("ended", store.StatusRejected, "")
	if err := b.store.SetCloseReason(a.Folder, "salary"); err != nil {
		t.Fatal(err)
	}
	b.move(a, store.StatusInterviewing)
	if res, err := b.Undo(); err != nil || !res.Items[0].CloseReasonRestored || b.read("ended").CloseReason != "salary" {
		t.Errorf("the reason the move removed was lost: %+v %v\n%s", res, err, b.meta("ended"))
	}

	sent := b.add("sent", store.StatusApplied, "followed_up: 2026-09-21\n")
	if err := b.store.SetFollowedUp(sent.Folder, "2026-09-25"); err != nil {
		t.Fatal(err)
	}
	if recorded, err := b.RecordFollowUp(sent); err != nil || !recorded {
		t.Fatal(recorded, err)
	}
	if _, err := b.Undo(); err != nil || b.read("sent").FollowedUp != "2026-09-25" {
		t.Errorf("the undo put back %q: %v", b.read("sent").FollowedUp, err)
	}
}

// A close reason is only for an Application that is Rejected or Withdrawn on disk. apps are
// as they were before the move that closed them.
func TestSetCloseReasonSkipsWhatIsNotClosed(t *testing.T) {
	b := newMoveBench(t)
	var apps []store.Application
	for _, name := range []string{"closed", "reopened", "gone", "withdrawn"} {
		apps = append(apps, b.add(name, store.StatusApplied, ""))
	}
	if _, err := b.MoveBulk(apps, store.StatusRejected, false); err != nil {
		t.Fatal(err)
	}
	b.setStatus("reopened", store.StatusApplied)
	b.setStatus("withdrawn", store.StatusWithdrawn)
	b.remove("gone")
	written, err := b.SetCloseReason(apps, "salary")
	if err != nil || !slices.Equal(written, []string{apps[0].Folder, apps[3].Folder}) {
		t.Errorf("written %v, %v", written, err)
	}
	if strings.Contains(b.meta("reopened"), "close_reason") {
		t.Errorf("an Applied Application has a close reason:\n%s", b.meta("reopened"))
	}
	if b.read("closed").CloseReason != "salary" || b.read("withdrawn").CloseReason != "salary" {
		t.Error("a closed one has no reason")
	}
}

// A bulk move passes over those that changed since they were read, marks them, and moves
// the rest.
func TestMoveBulkPassesOverThoseThatChanged(t *testing.T) {
	b := newMoveBench(t)
	var apps []store.Application
	for _, name := range []string{"a", "b", "c", "d"} {
		apps = append(apps, b.add(name, store.StatusLead, ""))
	}
	b.setStatus("a", store.StatusApplied)
	b.remove("c")
	moved, err := b.MoveBulk(apps, store.StatusDismissed, false)
	if err != nil || len(moved) != 4 || b.UndoCount() != 1 {
		t.Fatalf("%+v %v, %d undos", moved, err, b.UndoCount())
	}
	for i, changed := range []bool{true, false, true, false} {
		if moved[i].Changed != changed || moved[i].Wrote == changed || moved[i].App.Folder != apps[i].Folder {
			t.Errorf("%s: %+v", apps[i].Title, moved[i])
		}
	}
	b.wantStatus("a", store.StatusApplied)
	if res, err := b.Undo(); err != nil || res.Bulk != 2 {
		t.Errorf("undo: %+v %v", res, err)
	}
}

// An undo whose folder was deleted or renamed says so and is dropped, so the one before it
// can be reached; a bulk undo goes past it and puts back the rest.
func TestUndoDropsAFolderThatIsGone(t *testing.T) {
	b := newMoveBench(t)
	b.move(b.add("older", store.StatusLead, ""), store.StatusDraft)
	b.move(b.add("renamed", store.StatusLead, ""), store.StatusDraft)
	if recorded, err := b.RecordFollowUp(b.add("deleted", store.StatusApplied, "")); err != nil || !recorded {
		t.Fatal(recorded, err)
	}
	b.remove("deleted")
	if err := os.Rename(filepath.Join(b.root, "jobs", "SWE", "renamed"), filepath.Join(b.root, "jobs", "SWE", "new-name")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if res, err := b.Undo(); err != nil || !res.Items[0].Gone || res.Items[0].Wrote || res.Items[0].Changed {
			t.Fatalf("%+v %v", res, err)
		}
	}
	if res, err := b.Undo(); err != nil || !res.Items[0].Wrote {
		t.Fatalf("%+v %v", res, err)
	}
	b.wantStatus("older", store.StatusLead)
	b.wantStatus("new-name", store.StatusDraft)

	apps := []store.Application{b.add("a", store.StatusLead, ""), b.add("b", store.StatusLead, ""), b.add("c", store.StatusLead, "")}
	if _, err := b.MoveBulk(apps, store.StatusDraft, false); err != nil {
		t.Fatal(err)
	}
	b.remove("b")
	res, err := b.Undo()
	if err != nil || res.Bulk != 3 || len(res.Items) != 3 || !res.Items[0].Wrote || !res.Items[1].Gone || !res.Items[2].Wrote || b.UndoCount() != 0 {
		t.Fatalf("%+v %v, %d left", res, err, b.UndoCount())
	}
	b.wantStatus("a", store.StatusLead)
	b.wantStatus("c", store.StatusLead)
}

// failAfter lets n writes to name's path through, then fails the rest.
func (b *moveBench) failAfter(n int, name, path string) {
	want := filepath.Join(b.root, "jobs", "SWE", name, path)
	b.fail = func(p string) error {
		if p != want {
			return nil
		}
		if n--; n < 0 {
			return errDisk
		}
		return nil
	}
}

// An undo that fails after the Status went back stays on the stack, and trying again does
// the step that failed without repeating the ones before it.
func TestUndoCanBeTriedAgainFromTheStepThatFailed(t *testing.T) {
	for _, tc := range []struct {
		name, from, extra, to string
		fail                  func(b *moveBench)
		restored              func(b *moveBench, u tracker.Undone) bool
	}{
		{"sent/", store.StatusDraft, "", store.StatusApplied,
			func(b *moveBench) { b.failAfter(0, "role", "sent.undone-2026-10-01") },
			func(b *moveBench, u tracker.Undone) bool { return u.SentSetAside && !b.exists("role", "sent") }},
		{"close reason", store.StatusRejected, "close_reason: salary\n", store.StatusInterviewing,
			func(b *moveBench) { b.failAfter(1, "role", "meta.yml") },
			func(b *moveBench, u tracker.Undone) bool {
				return u.CloseReasonRestored && b.read("role").CloseReason == "salary"
			}},
		{"Search rule", store.StatusDismissed, "filter_reason: expired\nfilter_note: old\n", store.StatusLead,
			func(b *moveBench) { b.failAfter(1, "role", "meta.yml") },
			func(b *moveBench, u tracker.Undone) bool {
				return u.FilterRestored && b.read("role").FilterNote == "old"
			}},
		{"Search rule, half written", store.StatusDismissed, "filter_reason: expired\nfilter_note: old\n", store.StatusLead,
			func(b *moveBench) { b.failAfter(2, "role", "meta.yml") },
			func(b *moveBench, u tracker.Undone) bool { return u.FilterRestored && b.read("role").Filtered() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newMoveBench(t)
			a := b.add("role", tc.from, tc.extra, ready...)
			b.move(a, tc.to)
			tc.fail(b)
			for range 2 { // a second failure loses nothing either
				res, err := b.Undo()
				if !errors.Is(err, errDisk) || !res.Items[0].Wrote || tc.restored(b, res.Items[0]) || b.UndoCount() != 1 {
					t.Fatalf("%+v %v, %d left", res, err, b.UndoCount())
				}
				b.wantStatus("role", tc.from)
			}
			b.fail = nil
			res, err := b.Undo()
			if err != nil || !res.Items[0].Wrote || !tc.restored(b, res.Items[0]) || b.UndoCount() != 0 {
				t.Fatalf("%+v %v, %d left\n%s", res, err, b.UndoCount(), b.meta("role"))
			}
			if n := len(b.read("role").StatusLog); n != 3 {
				t.Errorf("the Status was put back %d times:\n%s", n-2, b.meta("role"))
			}
		})
	}
}

// Trying again leaves alone what changed after the try that failed: another Status, a
// newer close reason, or a sent/ no longer there to set aside.
func TestUndoTriedAgainOverwritesNothingNewer(t *testing.T) {
	b := newMoveBench(t)
	apply := func(name string) {
		t.Helper()
		b.move(b.add(name, store.StatusDraft, "", ready...), store.StatusApplied)
		b.failOn(name, "sent.undone-2026-10-01")
		if _, err := b.Undo(); !errors.Is(err, errDisk) {
			t.Fatal(err)
		}
		b.fail = nil
	}
	apply("applied-again")
	b.setStatus("applied-again", store.StatusApplied)
	if res, err := b.Undo(); err != nil || !res.Items[0].Changed || !b.exists("applied-again", "sent") || b.UndoCount() != 0 {
		t.Errorf("the sent/ of an Applied Application was set aside: %+v %v", res, err)
	}

	apply("sent-deleted")
	b.remove("sent-deleted", "sent")
	if res, err := b.Undo(); err != nil || res.Items[0].SentSetAside || b.UndoCount() != 0 {
		t.Errorf("the undo is stuck on a sent/ that is gone: %+v %v", res, err)
	}

	b.move(b.add("ended", store.StatusRejected, "close_reason: salary\n"), store.StatusInterviewing)
	b.failAfter(1, "ended", "meta.yml")
	if _, err := b.Undo(); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	b.fail = nil
	if err := b.store.SetCloseReason(b.read("ended").Folder, "role-closed"); err != nil {
		t.Fatal(err)
	}
	if res, err := b.Undo(); err != nil || res.Items[0].CloseReasonRestored || b.read("ended").CloseReason != "role-closed" {
		t.Errorf("a newer close reason was overwritten: %+v %v", res, err)
	}
}

// An undo of a malformed Application waits for the Owner to fix it.
func TestUndoKeepsAMalformedApplication(t *testing.T) {
	b := newMoveBench(t)
	a := b.add("role", store.StatusLead, "")
	b.move(a, store.StatusDraft)
	good := b.meta("role")
	b.write(filepath.Join(a.Folder, "meta.yml"), good+"not yaml\n")
	var pe *store.ParseError
	if _, err := b.Undo(); !errors.As(err, &pe) || b.UndoCount() != 1 {
		t.Fatalf("%v, %d left", err, b.UndoCount())
	}
	b.write(filepath.Join(a.Folder, "meta.yml"), good)
	if res, err := b.Undo(); err != nil || !res.Items[0].Wrote {
		t.Fatalf("%+v %v", res, err)
	}
}

// Undoing a follow-up leaves a newer one, or one taken out since, as it is; and says it
// wrote when it did.
func TestUndoOfAFollowUpKeepsANewerOne(t *testing.T) {
	b := newMoveBench(t)
	for _, since := range []string{"2026-10-03", ""} {
		a := b.add("role", store.StatusApplied, "followed_up: 2026-09-25\n")
		if recorded, err := b.RecordFollowUp(a); err != nil || !recorded {
			t.Fatal(recorded, err)
		}
		if err := b.store.SetFollowedUp(a.Folder, since); err != nil {
			t.Fatal(err)
		}
		before := b.tree()
		res, err := b.Undo()
		want := tracker.Undone{Folder: a.Folder, FollowUp: true, Changed: true}
		if err != nil || !slices.Equal(res.Items, []tracker.Undone{want}) || b.tree() != before || b.UndoCount() != 0 {
			t.Errorf("a follow-up now %q was overwritten: %+v %v\n%s", since, res, err, b.meta("role"))
		}
	}
	a := b.add("role", store.StatusApplied, "")
	if _, err := b.RecordFollowUp(a); err != nil {
		t.Fatal(err)
	}
	res, err := b.Undo()
	if want := (tracker.Undone{Folder: a.Folder, FollowUp: true, Wrote: true}); err != nil || !slices.Equal(res.Items, []tracker.Undone{want}) {
		t.Errorf("%+v %v, want %+v", res, err, want)
	}
}

// The Desktop app's tabs share one Session, so its requests move and undo at once. Each undo
// takes back a move no other undo did, and between them they leave nothing half done. Run it
// with -race -count=50.
func TestOneSessionSharedByManyRequests(t *testing.T) {
	b := newMoveBench(t)
	const tabs = 4
	var single, bulk [tabs][]store.Application
	for i := range tabs {
		for j := range 3 {
			single[i] = append(single[i], b.add(fmt.Sprintf("single-%d-%d", i, j), store.StatusLead, ""))
			bulk[i] = append(bulk[i], b.add(fmt.Sprintf("bulk-%d-%d", i, j), store.StatusLead, ""))
		}
	}
	var mu sync.Mutex
	undone := map[string]int{} // how often each folder was put back
	undo := func() {
		res, err := b.Undo()
		if err != nil && !errors.Is(err, tracker.ErrNothingToUndo) {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, u := range res.Items {
			if !u.Wrote || u.Changed || u.Gone {
				t.Errorf("not undone: %+v", u)
			}
			undone[u.Folder]++
		}
	}
	var wg sync.WaitGroup
	for i := range tabs {
		for _, a := range single[i] {
			wg.Go(func() {
				if _, err := b.Move(a, store.StatusDraft, tracker.MoveOptions{}); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Go(func() {
			if moved, err := b.MoveBulk(bulk[i], store.StatusDismissed, false); err != nil || len(moved) != len(bulk[i]) {
				t.Error(moved, err)
			}
		})
		wg.Go(undo)
		wg.Go(undo)
	}
	wg.Wait()
	// Twice as many undos at once as there is left to undo: the extra ones find nothing.
	for range 2 * b.UndoCount() {
		wg.Go(undo)
	}
	wg.Wait()
	for i := range tabs {
		for _, a := range slices.Concat(single[i], bulk[i]) {
			if now := b.read(a.Title); undone[a.Folder] != 1 || now.Status != store.StatusLead || len(now.StatusLog) != 3 {
				t.Errorf("%s undone %d times:\n%s", a.Title, undone[a.Folder], b.meta(a.Title))
			}
		}
	}
	if b.UndoCount() != 0 {
		t.Errorf("%d undos left", b.UndoCount())
	}
}
