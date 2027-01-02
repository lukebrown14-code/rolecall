package tracker_test

import (
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func fit(v string) func(*store.Application) {
	return func(a *store.Application) { a.Fit = v }
}
func posted(day string) func(*store.Application) {
	return func(a *store.Application) { a.Posted = day }
}

// ordered checks the order of Leads. They are given in an order that is not the answer,
// so a rule that is dropped or reversed changes the result.
func ordered(t *testing.T, rows []store.Application, want ...string) {
	t.Helper()
	if got := sorted(rows, env); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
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
	ordered(t, []store.Application{
		lead("a-unassessed"), lead("c-marginal", fit(store.FitMarginal)),
		lead("d-good", fit(store.FitGood)), lead("e-strong", fit(store.FitStrong)),
	}, "e-strong", "d-good", "c-marginal", "a-unassessed")
	ordered(t, []store.Application{
		lead("a-undated"), lead("b-old", posted("2026-06-02")), lead("c-new", posted("2026-06-09")),
	}, "c-new", "b-old", "a-undated")
}

// The same close date, no Fit and no posting date.
func TestEqualDatesGoByFolder(t *testing.T) {
	t.Parallel()
	day := closes("2026-07-01")
	ordered(t, []store.Application{
		role("c", store.StatusLead, "2026-06-01", day), role("a", store.StatusLead, "2026-06-01", day),
		role("b", store.StatusLead, "2026-06-01", day),
	}, "a", "b", "c")
}
