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

// ordered checks one view's order. The rows are given in an order that is not the answer,
// so a rule that is dropped or reversed changes the result.
func ordered(t *testing.T, q tracker.Query, rows []store.Application, want ...string) {
	t.Helper()
	if got := names(tracker.NewIndex(rows).Rows(q)); !slices.Equal(got, want) {
		t.Errorf("%s › %s: got %v, want %v", q.Screen, q.View, got, want)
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
	ordered(t, query(tracker.Leads, tracker.ViewLeads), []store.Application{
		lead("a-unassessed"), lead("b-poor", fit(store.FitPoor)), lead("c-marginal", fit(store.FitMarginal)),
		lead("d-good", fit(store.FitGood)), lead("e-strong", fit(store.FitStrong)),
	}, "e-strong", "d-good", "c-marginal", "b-poor", "a-unassessed")
	ordered(t, query(tracker.Leads, tracker.ViewLeads), []store.Application{
		lead("a-undated"), lead("b-old", posted("2026-06-02")), lead("c-new", posted("2026-06-09")),
	}, "c-new", "b-old", "a-undated")
}

func TestDismissedIsNewestFirst(t *testing.T) {
	t.Parallel()
	ordered(t, query(tracker.Leads, tracker.ViewDismissed), []store.Application{
		role("a-oldest", store.StatusDismissed, "2026-06-01"),
		role("b-newest", store.StatusDismissed, "2026-06-09"),
		role("c-middle", store.StatusDismissed, "2026-06-05"),
	}, "b-newest", "c-middle", "a-oldest")
}

func TestInterviewingPutsFollowUpsFirst(t *testing.T) {
	t.Parallel()
	ordered(t, query(tracker.Pipeline, tracker.ViewInterviewing), []store.Application{
		role("recent", store.StatusInterviewing, "2026-06-12"),
		role("due", store.StatusInterviewing, "2026-05-20"),
		role("overdue", store.StatusInterviewing, "2026-05-01"),
	}, "overdue", "due", "recent")
}

func TestEqualDatesGoByFolder(t *testing.T) {
	t.Parallel()
	ordered(t, query(tracker.Pipeline, tracker.ViewOffer), []store.Application{
		role("c", store.StatusOffer, "2026-06-01"), role("a", store.StatusOffer, "2026-06-01"), role("b", store.StatusOffer, "2026-06-01"),
	}, "a", "b", "c")
	// And by deadline: the same close date, no Fit and no posting date.
	day := closes("2026-07-01")
	ordered(t, query(tracker.Leads, tracker.ViewLeads), []store.Application{
		role("c", store.StatusLead, "2026-06-01", day), role("a", store.StatusLead, "2026-06-01", day),
		role("b", store.StatusLead, "2026-06-01", day),
	}, "a", "b", "c")
}

// All lists what the other Pipeline views list, so it is neither counted nor offered: not
// from another screen, and not from a view beside it. The rows are Rows, as a front end
// that lists All would pass.
func TestElsewhereDoesNotCountAll(t *testing.T) {
	t.Parallel()
	rows := func(s tracker.Screen, v tracker.View) []store.Application {
		q := query(s, v)
		q.Search = "offer"
		return tracker.NewIndex(sample()).Rows(q)
	}
	for _, c := range []struct {
		here tracker.Screen
		view tracker.View
		want tracker.Match
	}{
		{tracker.Leads, tracker.ViewLeads, tracker.Match{Screen: tracker.Pipeline, View: tracker.ViewOffer, Label: "Pipeline", Count: 1}},
		{tracker.Pipeline, tracker.ViewApplied, tracker.Match{Screen: tracker.Pipeline, View: tracker.ViewOffer, Label: "Offer", Count: 1}},
	} {
		if got := tracker.Elsewhere(c.here, c.view, rows); !slices.Equal(got, []tracker.Match{c.want}) {
			t.Errorf("from %s › %s: got %v, want %v", c.here, c.view, got, c.want)
		}
	}
}

// A Lead with a deadline is listed in Leads and, through Deadlines, under Drafts: once on
// each screen.
func TestElsewhereCountsALeadOnceOnEachScreen(t *testing.T) {
	t.Parallel()
	q := query(tracker.Pipeline, tracker.ViewAll)
	q.Search = "lead-soon"
	want := []tracker.Match{
		{Screen: tracker.Leads, View: tracker.ViewLeads, Label: "Leads", Count: 1},
		{Screen: tracker.Drafts, View: tracker.ViewDeadlines, Label: "Drafts", Count: 1},
	}
	if got := tracker.NewIndex(sample()).Elsewhere(q); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
