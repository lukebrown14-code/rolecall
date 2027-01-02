package tracker_test

import (
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func fit(v string) func(*store.Application) {
	return func(a *store.Application) { a.Fit = v }
}
func posted(day string) func(*store.Application) {
	return func(a *store.Application) { a.Posted = day }
}

// ordered checks one place's order. The rows are given in an order that is not the answer,
// so a rule that is dropped or reversed changes the result.
func ordered(t *testing.T, q tracker.Query, rows []store.Application, want ...string) {
	t.Helper()
	if got := names(tracker.NewIndex(rows).Rows(q)); !slices.Equal(got, want) {
		t.Errorf("%s: got %v, want %v", q.Place, got, want)
	}
}

// One deadline is settled by Fit, best first, and one Fit by posting date, newest first,
// with no posting date last. The names run against that order, so folders do not give it.
func TestLeadsOnOneDeadlineGoByFitThenPosted(t *testing.T) {
	t.Parallel()
	day := closes("2026-07-01")
	lead := func(name string, edit ...func(*store.Application)) store.Application {
		return role(name, store.StatusLead, "2026-06-01", append(edit, day)...)
	}
	ordered(t, query(tracker.PlaceLeads), []store.Application{
		lead("a-unassessed"), lead("b-poor", fit(store.FitPoor)), lead("c-marginal", fit(store.FitMarginal)),
		lead("d-good", fit(store.FitGood)), lead("e-strong", fit(store.FitStrong)),
	}, "e-strong", "d-good", "c-marginal", "b-poor", "a-unassessed")
	ordered(t, query(tracker.PlaceLeads), []store.Application{
		lead("a-undated"), lead("b-old", posted("2026-06-02")), lead("c-new", posted("2026-06-09")),
	}, "c-new", "b-old", "a-undated")
}

func TestDismissedIsNewestFirst(t *testing.T) {
	t.Parallel()
	ordered(t, query(tracker.PlaceDismissed), []store.Application{
		role("a-oldest", store.StatusDismissed, "2026-06-01"),
		role("b-newest", store.StatusDismissed, "2026-06-09"),
		role("c-middle", store.StatusDismissed, "2026-06-05"),
	}, "b-newest", "c-middle", "a-oldest")
}

func TestInterviewingPutsFollowUpsFirst(t *testing.T) {
	t.Parallel()
	ordered(t, query(tracker.PlaceTalking), []store.Application{
		role("recent", store.StatusInterviewing, "2026-06-12"),
		role("due", store.StatusInterviewing, "2026-05-20"),
		role("overdue", store.StatusInterviewing, "2026-05-01"),
	}, "overdue", "due", "recent")
}

func TestEqualDatesGoByFolder(t *testing.T) {
	t.Parallel()
	ordered(t, query(tracker.PlaceTalking), []store.Application{
		role("c", store.StatusOffer, "2026-06-01"), role("a", store.StatusOffer, "2026-06-01"), role("b", store.StatusOffer, "2026-06-01"),
	}, "a", "b", "c")
	// And by deadline: the same close date, no Fit and no posting date.
	day := closes("2026-07-01")
	ordered(t, query(tracker.PlaceLeads), []store.Application{
		role("c", store.StatusLead, "2026-06-01", day), role("a", store.StatusLead, "2026-06-01", day),
		role("b", store.StatusLead, "2026-06-01", day),
	}, "a", "b", "c")
}
