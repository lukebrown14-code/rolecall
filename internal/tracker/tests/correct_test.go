package tracker_test

import (
	"errors"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// A Status recorded by mistake days ago is taken out of the counts and dates, and the history
// still says both. The undo puts the mistake back with the date it had, however late it is.
func TestCorrectTakesAMistakeOut(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusDraft, "", ready...)
	b.move(a, store.StatusApplied)
	applied := b.now
	b.now = b.now.AddDate(0, 0, 3)
	b.move(b.read("role"), store.StatusRejected)
	rejected := b.now
	if _, err := b.SetCloseReason([]store.Application{b.read("role")}, "salary"); err != nil {
		t.Fatal(err)
	}
	b.now = b.now.AddDate(0, 0, 5)
	to, err := b.Correct(b.read("role"))
	if err != nil || to != store.StatusApplied {
		t.Fatalf("corrected to %q, %v", to, err)
	}
	now := b.read("role")
	if last := now.StatusLog[len(now.StatusLog)-1]; now.Status != store.StatusApplied || last.Corrects != store.StatusRejected || len(now.StatusLog) != 4 {
		t.Fatalf("history = %+v", now.StatusLog)
	}
	if now.CloseReason != "" || !b.exists("role", "sent/resume.md") {
		t.Errorf("close reason %q, and sent/ kept = %t", now.CloseReason, b.exists("role", "sent/resume.md"))
	}
	if change := schedule.LastChange(now); change.At != applied.Format(time.RFC3339) {
		t.Errorf("last change = %+v, want the day it was sent", change)
	}
	if got := reporting.Build([]store.Application{now}, b.now, 14); got.Funnel[2].Count != 1 {
		t.Errorf("funnel = %+v", got.Funnel)
	}

	b.now = b.now.AddDate(0, 0, 1) // long past the time an undo is read as no move at all
	if res, err := b.Undo(); err != nil || !res.Items[0].Wrote || !res.Items[0].CloseReasonRestored {
		t.Fatalf("undo: %+v %v", res, err)
	}
	now = b.read("role")
	if change := schedule.LastChange(now); now.Status != store.StatusRejected || now.CloseReason != "salary" || change.At != rejected.Format(time.RFC3339) {
		t.Errorf("after the undo: %s %q, last change %+v", now.Status, now.CloseReason, change)
	}
}

// Without the mistake the Application was never sent, so its sent/ is set aside. The undo brings
// it back, with its records.
func TestCorrectingAppliedSetsSentAside(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.move(b.add("role", store.StatusDraft, "", ready...), store.StatusApplied)
	records := b.dump("application_sent_files", "path")
	b.now = b.now.AddDate(0, 0, 1)
	if to, err := b.Correct(b.read("role")); err != nil || to != store.StatusDraft {
		t.Fatalf("corrected to %q, %v", to, err)
	}
	if b.exists("role", "sent") || !b.exists("role", "sent.undone-2026-10-02/resume.md") {
		t.Fatal("sent/ was not set aside")
	}
	if res, err := b.Undo(); err != nil || !res.Items[0].Wrote || !b.exists("role", "sent/resume.md") || b.exists("role", "sent.undone-2026-10-02") {
		t.Fatalf("undo: %+v %v", res, err)
	}
	b.wantStatus("role", store.StatusApplied)
	if got := b.dump("application_sent_files", "path"); got != records {
		t.Errorf("records of sent/ = %s, want %s", got, records)
	}
}

func TestCorrectWritesNothingItCannotPutRight(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	a := b.add("role", store.StatusLead, "")
	before := b.tree()
	if to, err := b.Correct(a); !errors.Is(err, tracker.ErrNothingToCorrect) || to != "" {
		t.Errorf("corrected a Lead to %q, %v", to, err)
	}
	var changed *tracker.ChangedError
	a.Status = store.StatusOffer
	if _, err := b.Correct(a); !errors.As(err, &changed) {
		t.Errorf("corrected from an old read: %v", err)
	}
	if b.tree() != before || b.UndoCount() != 0 {
		t.Error("a refusal changed something")
	}
	// One Status after another can be put right, back to the first.
	b.move(b.read("role"), store.StatusShortlisted)
	b.move(b.read("role"), store.StatusDraft)
	for _, want := range []string{store.StatusShortlisted, store.StatusLead} {
		if to, err := b.Correct(b.read("role")); err != nil || to != want {
			t.Errorf("corrected to %q, %v, want %s", to, err, want)
		}
	}
	if log := reporting.EffectiveLog(b.read("role").StatusLog); len(log) != 1 || log[0].Status != store.StatusLead {
		t.Errorf("effective history = %+v", log)
	}
}
