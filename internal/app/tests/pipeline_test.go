package app_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestPipelineStages(t *testing.T) {
	var apps []store.Application
	for _, tc := range []struct {
		status, docs, stage string
		sent                bool
	}{
		{"Shortlisted", "", "Shortlisted", false},
		{"Draft", "", "Preparing", false},
		{"Draft", "Ready", "Ready", false},
		{"Applied", "Ready", "Applied", true},
		{"Interviewing", "", "Interview", true},
		{"Accepted", "", "Accepted", true},
		{"Rejected", "", "Closed", true},
		{"Dismissed", "", "Dismissed", false},
	} {
		a := role(tc.status, tc.status, "2025-01-01")
		a.Documents = tc.docs
		if app.Stage(a) != tc.stage || a.EverSent() != tc.sent {
			t.Errorf("%s: %s sent %v", tc.status, app.Stage(a), a.EverSent())
		}
		apps = append(apps, a)
	}
	if n := reporting.Build(apps, now).Response.Applied; n != 4 {
		t.Fatalf("sent %d", n)
	}
}

func TestPipelineSortUsesCurrentAssessment(t *testing.T) {
	low := role("A", "Lead", "2026-01-01", fit("Strong"))
	low.Assessment.Fit = store.RatingLow
	high := role("B", "Lead", "2026-01-01")
	high.Assessment.Fit = store.RatingHigh
	q := query(app.Pipeline, app.ViewCombined)
	q.Sort = app.SortFit
	ordered(t, q, []store.Application{low, high}, "B", "A")
}

func TestPipelineCloseRequiresSent(t *testing.T) {
	b := newMoveBench(t)
	a := b.add("lead", store.StatusShortlisted, "")
	if _, err := b.Move(a, store.StatusRejected, app.MoveOptions{}); err == nil {
		t.Fatal("unsent application counted as rejected")
	}
	if p := app.PlanBulk([]store.Application{a}, store.StatusWithdrawn); p.Skipped != 1 {
		t.Fatal("unsent application counted as withdrawn")
	}
}
