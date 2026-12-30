package reporting_test

import (
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Current counts the Applications at each Status now, beside the rung that counts every
// Application that ever reached it, so a screen can tell the two apart.
func TestStatsCurrentCountsBesideEverReached(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -40)
	apps := []store.Application{
		// Ever reached Lead and Applied, now at Draft.
		statsApp("back", "SWE", at(store.StatusLead, old), at(store.StatusApplied, old), at(store.StatusDraft, old)),
		// Ever reached Draft and Applied, now Rejected (not a funnel Status).
		statsApp("closed", "SWE", at(store.StatusDraft, old), at(store.StatusApplied, old), at(store.StatusRejected, old)),
		// An empty log is Lead, ever and now.
		{Track: "SWE", Status: store.StatusLead},
	}
	got := reporting.Build(apps, now, 14)
	if got.Funnel[0].Count != 2 || got.Funnel[0].Current != 1 {
		t.Errorf("Lead = %+v, want 2 ever reached and 1 now", got.Funnel[0])
	}
	if got.Funnel[1].Count != 2 || got.Funnel[1].Current != 1 {
		t.Errorf("Draft = %+v, want 2 ever reached and 1 now", got.Funnel[1])
	}
	if got.Funnel[2].Count != 2 || got.Funnel[2].Current != 0 {
		t.Errorf("Applied = %+v, want 2 ever reached and none now", got.Funnel[2])
	}
	if got.Closed != 1 || got.Rejected != 1 || got.Withdrawn != 0 {
		t.Errorf("Closed = %d, rejected %d, withdrawn %d, want 1/1/0", got.Closed, got.Rejected, got.Withdrawn)
	}
	if got.Counted != 3 || got.Malformed != 0 {
		t.Errorf("Counted = %d, malformed %d, want 3/0", got.Counted, got.Malformed)
	}
}

// Counted and Malformed reconcile the report with the lists: every Application given to
// Build is either counted or named as unreadable.
func TestStatsCountsMalformedAndCounted(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	good := statsApp("good", "SWE", at(store.StatusApplied, now.AddDate(0, 0, -40)))
	bad := statsApp("bad", "SWE", at(store.StatusApplied, now.AddDate(0, 0, -40)))
	bad.Malformed = errTest
	got := reporting.Build([]store.Application{good, bad}, now, 14)
	if got.Counted != 1 || got.Malformed != 1 {
		t.Fatalf("Counted = %d, malformed = %d, want 1/1", got.Counted, got.Malformed)
	}
	if got.Funnel[2].Current != 1 {
		t.Errorf("Applied now = %d, want 1 (a malformed record counts nowhere)", got.Funnel[2].Current)
	}
}

// SummariseWeeks is the figures the weekly chart reads: the busiest week, the average per
// week and the total. An empty series divides by nothing.
func TestSummariseWeeks(t *testing.T) {
	weeks := []reporting.Week{{Count: 0}, {Count: 3}, {Count: 1}}
	got := reporting.SummariseWeeks(weeks)
	if got.Peak != 3 || got.Total != 4 || got.Average != 4.0/3.0 {
		t.Errorf("SummariseWeeks = %+v, want peak 3, total 4, average %.4f", got, 4.0/3.0)
	}
	if empty := reporting.SummariseWeeks(nil); empty.Peak != 0 || empty.Total != 0 || empty.Average != 0 {
		t.Errorf("SummariseWeeks(nil) = %+v, want zeros", empty)
	}
}

// The summary is of the same series Stats draws, so the two never disagree.
func TestSummariseWeeksMatchesTheReport(t *testing.T) {
	s, err := store.Open("../../../fixtures/workspace")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	weeks := reporting.Build(apps, now).Weeks
	got := reporting.SummariseWeeks(weeks)
	total, peak := 0, 0
	for _, w := range weeks {
		total += w.Count
		peak = max(peak, w.Count)
	}
	if got.Total != total || got.Peak != peak {
		t.Fatalf("SummariseWeeks = %+v, want total %d and peak %d", got, total, peak)
	}
}
