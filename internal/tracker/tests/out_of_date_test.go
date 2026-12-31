package tracker_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// at sets when a file of name's folder was written, and returns the Application as it then is.
func (b *moveBench) at(name, path string, at time.Time) store.Application {
	b.t.Helper()
	if err := os.Chtimes(filepath.Join(b.root, "jobs", "SWE", name, path), at, at); err != nil {
		b.t.Fatal(err)
	}
	return b.read(name)
}

// A move to Applied never freezes new text beside a PDF of the old unasked.
func TestAMoveToAppliedRefusesAnOutOfDatePDF(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	written := b.now.Add(-time.Hour)
	add := func(name, extra string) {
		t.Helper()
		b.add(name, store.StatusDraft, extra, ready...)
		for _, path := range ready {
			b.at(name, path, written)
		}
	}
	later := written.Add(time.Minute)

	for name, tc := range map[string]struct {
		rewritten []string
		unbuilt   string
		why       string
	}{
		"one":  {rewritten: []string{"resume.md"}, why: "Resume PDF out of date, so the AI client should build it again"},
		"both": {rewritten: []string{"resume.md", "cover-letter.md"}, why: "Resume PDF and Cover Letter PDF out of date, so the AI client should build them again"},
		"one-unbuilt": {rewritten: []string{"resume.md"}, unbuilt: "out/Owner Role Cover Letter.pdf",
			why: "Cover Letter PDF not built; Resume PDF out of date, so the AI client should build it again"},
	} {
		add(name, "")
		if tc.unbuilt != "" {
			if err := os.Remove(filepath.Join(b.root, "jobs", "SWE", name, tc.unbuilt)); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range tc.rewritten {
			b.at(name, path, later)
		}
		a := b.read(name)
		if !tracker.NeedsForce(a, store.StatusApplied) {
			t.Errorf("%s: moves to Applied unasked", name)
		}
		before := b.tree()
		_, err := b.Move(a, store.StatusApplied, tracker.MoveOptions{})
		var notReady *tracker.NotReadyError
		if !errors.As(err, &notReady) || notReady.Missing != tc.why {
			t.Errorf("%s: %v, want %q", name, err, tc.why)
		}
		if b.tree() != before {
			t.Errorf("%s: a refused move wrote", name)
		}
		if r, err := b.Move(a, store.StatusApplied, tracker.MoveOptions{Force: true}); err != nil || !r.MadeSent {
			t.Errorf("%s: forced: %+v %v", name, r, err)
		}
	}

	// Rewritten after the row was read: the Session looks again.
	add("since", "")
	stale := b.read("since")
	b.at("since", "resume.md", later)
	if _, err := b.Move(stale, store.StatusApplied, tracker.MoveOptions{}); err == nil {
		t.Error("moved on a row read before the resume was rewritten")
	}
	plan := tracker.PlanBulk([]store.Application{b.read("since")}, store.StatusApplied)
	if plan.NotReady != 1 {
		t.Errorf("bulk plan = %+v, want it counted as not Ready", plan)
	}
	if _, err := b.MoveBulk([]store.Application{b.read("since")}, store.StatusApplied, false); err == nil {
		t.Error("a bulk move froze an out of date PDF unasked")
	}

	// Built again, it moves.
	b.at("since", "out/Owner Resume Role.pdf", later.Add(time.Minute))
	b.move(b.read("since"), store.StatusApplied)

	// A Resume only Application sends no letter, so an old one of those does not matter.
	add("resume-only", "resume_only: true\n")
	b.move(b.at("resume-only", "cover-letter.md", later), store.StatusApplied)

	// An attached file leaves the rule as it was: it makes nothing Ready, nor less so.
	add("attached", "")
	b.write(filepath.Join(b.root, "jobs", "SWE", "attached", "attached", "resume", "Own.pdf"), "the Owner's file")
	if !tracker.NeedsForce(b.at("attached", "resume.md", later), store.StatusApplied) {
		t.Error("attached: an out of date PDF moves unasked")
	}
}
