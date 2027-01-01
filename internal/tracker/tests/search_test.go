package tracker_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func contact(name, email string) func(*store.Application) {
	return func(a *store.Application) { a.Contacts = []store.Contact{{Name: name, Email: email}} }
}

func folders(apps []store.Application) []string {
	var out []string
	for _, a := range apps {
		out = append(out, filepath.Base(a.Folder))
	}
	return out
}

func TestSearchAllFindsEveryStatusAndItsPeople(t *testing.T) {
	t.Parallel()
	apps := sample()
	x := tracker.NewIndex(apps)
	all := x.SearchAll(tracker.Query{Env: env}, tracker.GroupAll)
	if len(all) != len(apps) {
		t.Errorf("Search all lists %d of %d", len(all), len(apps))
	}
	n := 0
	for _, g := range tracker.Groups() {
		n += len(x.SearchAll(tracker.Query{Env: env}, g))
	}
	if n != len(apps) {
		t.Errorf("the groups hold %d of %d: each Application is in just one", n, len(apps))
	}

	apps = []store.Application{
		role("one", store.StatusRejected, "2026-06-01", contact("Sam Rivera", "sam@example.test")),
		role("two", store.StatusLead, "2026-06-01"),
	}
	x = tracker.NewIndex(apps)
	for _, needle := range []string{"rivera", "SAM@EXAMPLE"} {
		if got := folders(x.SearchAll(tracker.Query{Env: env, Search: needle}, tracker.GroupAll)); !slices.Equal(got, []string{"one"}) {
			t.Errorf("search %q = %v, want the Application of that person", needle, got)
		}
		// Only Search all reads people: a screen's filter is company and title.
		if got := x.Rows(tracker.Query{Env: env, Screen: tracker.Pipeline, View: tracker.ViewAll, Search: needle}); len(got) != 0 {
			t.Errorf("Pipeline's filter %q matched a person", needle)
		}
	}
}

func TestSortsKeepUnreadableLastAndTheViewsOrderBetweenEquals(t *testing.T) {
	t.Parallel()
	broken := role("broken", store.StatusLead, "2026-06-01", func(a *store.Application) {
		a.Company, a.Malformed = "", &store.ParseError{}
	})
	apps := []store.Application{
		broken,
		role("zed", store.StatusLead, "2026-06-01", closes("2026-07-01"), func(a *store.Application) {
			a.Company, a.Fit = "Zed", "Strong"
		}),
		role("abe", store.StatusLead, "2026-06-01", closes("2026-07-02"), func(a *store.Application) {
			a.Company, a.Fit, a.ResumeBuilt = "abe", "Weak", true
		}),
		role("mid", store.StatusLead, "2026-06-01", closes("2026-06-20"), func(a *store.Application) {
			a.Company, a.Fit, a.ResumeOnly, a.AttachedResume = "Mid", "Weak", true, &store.Attached{Name: "cv.pdf"}
		}),
	}
	rows := func(s tracker.Sort) []string {
		return folders(tracker.NewIndex(apps).Rows(tracker.Query{Env: env, Screen: tracker.Leads, View: tracker.ViewLeads, Sort: s}))
	}
	for name, c := range map[string]struct {
		sort tracker.Sort
		want []string
	}{
		"company":  {tracker.SortCompany, []string{"abe", "mid", "zed", "broken"}},
		"fit":      {tracker.SortFit, []string{"zed", "mid", "abe", "broken"}},
		"coverage": {tracker.SortCoverage, []string{"mid", "abe", "zed", "broken"}},
		"soonest":  {tracker.SortSoonest, []string{"mid", "zed", "abe", "broken"}},
	} {
		if got := rows(c.sort); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestPipelineFollowUpsView(t *testing.T) {
	t.Parallel()
	x := tracker.NewIndex(sample())
	q := tracker.Query{Env: env, Screen: tracker.Pipeline, View: tracker.ViewFollowUps}
	got := folders(x.Rows(q))
	if want := []string{"applied-due"}; !slices.Equal(got, want) {
		t.Errorf("follow-ups = %v, want %v", got, want)
	}
	if x.ReadableCount(q) != len(got) {
		t.Errorf("ReadableCount = %d, want %d", x.ReadableCount(q), len(got))
	}
	if slices.Contains(tracker.Views(tracker.Pipeline), tracker.ViewFollowUps) {
		t.Error("ViewFollowUps joined Views(Pipeline)")
	}
}
