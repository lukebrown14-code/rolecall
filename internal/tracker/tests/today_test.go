package tracker_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func step(at string) func(*store.Application) {
	return func(a *store.Application) { a.NextStep = &store.NextStep{At: at, What: "call"} }
}

func todayNames(items []tracker.TodayItem) []string {
	var out []string
	for _, i := range items {
		out = append(out, i.App.Title)
	}
	return out
}

// DESIGN.md: follow-ups due first, then dated work through day six, and the expired unsent
// apart. now is 15 June, so day six is 21 June.
func TestTodayFor(t *testing.T) {
	t.Parallel()
	apps := []store.Application{
		role("closes-day-six", store.StatusLead, "2026-06-10", closes("2026-06-21")),
		role("closes-day-seven", store.StatusLead, "2026-06-10", closes("2026-06-22")),
		role("closes-today", store.StatusDraft, "2026-06-10", closes("2026-06-15")),
		role("step-tomorrow", store.StatusInterviewing, "2026-06-10", step("2026-06-16 10:00")),
		role("step-past", store.StatusInterviewing, "2026-06-10", step("2026-06-14")),
		role("applied-overdue", store.StatusApplied, "2026-05-01"),
		role("applied-older", store.StatusApplied, "2026-04-01"),
		role("applied-new", store.StatusApplied, "2026-06-12"),
		role("sent-closing", store.StatusApplied, "2026-06-12", closes("2026-06-16")),
		role("expired-recently", store.StatusLead, "2026-06-01", closes("2026-06-14")),
		role("expired-long-ago", store.StatusDraft, "2026-06-01", closes("2026-06-02")),
		role("expired-with-step", store.StatusLead, "2026-06-01", closes("2026-06-02"), step("2026-06-17")),
		role("dismissed-closing", store.StatusDismissed, "2026-06-01", closes("2026-06-16"), step("2026-06-16")),
		role("rejected-with-step", store.StatusRejected, "2026-06-01", step("2026-06-18")),
		role("unreadable", store.StatusLead, "2026-06-01", closes("2026-06-15"), func(a *store.Application) {
			a.Malformed = &store.ParseError{Reason: errors.New("bad")}
		}),
	}
	got := tracker.TodayFor(apps, env)
	want := []string{"applied-older", "applied-overdue", "closes-today", "step-tomorrow", "expired-with-step", "rejected-with-step", "closes-day-six"}
	if names := todayNames(got.Due); !slices.Equal(names, want) {
		t.Errorf("due = %v, want %v", names, want)
	}
	if names, want := todayNames(got.Expired), []string{"expired-recently", "expired-long-ago"}; !slices.Equal(names, want) {
		t.Errorf("expired = %v, want %v", names, want)
	}
	if kind := got.Due[0].Kind; kind != tracker.TodayFollowUp {
		t.Errorf("first due is kind %v, want a follow-up", kind)
	}
}

func TestTodayForWithNoFollowUpPeriodListsNoFollowUps(t *testing.T) {
	t.Parallel()
	off := env
	off.FollowUpDays = 0
	if got := tracker.TodayFor([]store.Application{role("applied", store.StatusApplied, "2026-01-01")}, off); len(got.Due) != 0 {
		t.Errorf("due = %v, want none", todayNames(got.Due))
	}
}
