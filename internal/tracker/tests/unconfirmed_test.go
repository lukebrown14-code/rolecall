package tracker_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// unconfirmed checks that err says a change was made, and that the disk did not confirm it.
func unconfirmed(t *testing.T, what string, err error) {
	t.Helper()
	if !store.Made(err) || !strings.Contains(err.Error(), "the disk did not confirm it") {
		t.Errorf("%s: err = %v", what, err)
	}
}

// A change that the disk did not confirm is made whole, with its Undo, and says so (#704).
func TestChangesThatTheDiskDoesNotConfirmAreMadeWhole(t *testing.T) {
	b := newMoveBench(t)
	apps := []store.Application{b.add("one", store.StatusDraft, "", ready...), b.add("two", store.StatusDraft, "", ready...), b.add("three", store.StatusDraft, "", ready...)}
	testenv.LastFlushFails(t)

	moved, err := b.MoveBulk(apps, store.StatusApplied, false)
	unconfirmed(t, "the bulk move", err)
	if len(moved) != 3 || !moved[0].Wrote || !moved[2].Wrote || b.UndoCount() != 1 {
		t.Fatalf("%+v, %d undos", moved, b.UndoCount())
	}
	b.wantStatus("three", store.StatusApplied)
	res, err := b.Undo()
	unconfirmed(t, "its Undo", err)
	if len(res.Items) != 3 || b.UndoCount() != 0 {
		t.Errorf("%+v, %d undos", res, b.UndoCount())
	}
	for _, a := range apps {
		b.wantStatus(filepath.Base(a.Folder), store.StatusDraft)
		if _, err := os.Lstat(filepath.Join(a.Folder, "sent")); !os.IsNotExist(err) {
			t.Errorf("%s: sent/ is still there: %v", a.Folder, err)
		}
	}

	for _, a := range apps {
		r, err := b.Move(a, store.StatusApplied, tracker.MoveOptions{})
		unconfirmed(t, "a move", err)
		if !r.Wrote || !r.MadeSent {
			t.Errorf("%+v", r)
		}
	}
	now := b.read("one")
	recorded, err := b.RecordFollowUp(now)
	unconfirmed(t, "a follow-up", err)
	if !recorded || b.UndoCount() != 4 {
		t.Errorf("recorded %v, %d undos", recorded, b.UndoCount())
	}
	if _, err := b.MoveBulk([]store.Application{b.read("one"), b.read("two")}, store.StatusRejected, false); !store.Made(err) {
		t.Error(err)
	}
	written, err := b.SetCloseReason(apps, "No budget")
	unconfirmed(t, "a close reason", err)
	if len(written) != 2 || b.read("two").CloseReason != "No budget" {
		t.Errorf("written %v", written)
	}
}
