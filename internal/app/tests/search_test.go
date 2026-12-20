package app_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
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
	apps := sample()
	x := app.NewIndex(apps)
	all := x.SearchAll(app.Query{Env: env}, app.GroupAll)
	if len(all) != len(apps) {
		t.Errorf("Search all lists %d of %d", len(all), len(apps))
	}
	n := 0
	for _, g := range app.Groups() {
		n += len(x.SearchAll(app.Query{Env: env}, g))
	}
	if n != len(apps) {
		t.Errorf("the groups hold %d of %d: each Application is in just one", n, len(apps))
	}

	apps = []store.Application{
		role("one", store.StatusRejected, "2026-06-01", contact("Sam Rivera", "sam@example.test")),
		role("two", store.StatusLead, "2026-06-01"),
	}
	x = app.NewIndex(apps)
	for _, needle := range []string{"rivera", "SAM@EXAMPLE"} {
		if got := folders(x.SearchAll(app.Query{Env: env, Search: needle}, app.GroupAll)); !slices.Equal(got, []string{"one"}) {
			t.Errorf("search %q = %v, want the Application of that person", needle, got)
		}
		// Only Search all reads people: a screen's filter is company and title.
		if got := x.Rows(app.Query{Env: env, Screen: app.Pipeline, View: app.ViewAll, Search: needle}); len(got) != 0 {
			t.Errorf("Pipeline's filter %q matched a person", needle)
		}
	}
}

func TestSortsKeepUnreadableLastAndTheViewsOrderBetweenEquals(t *testing.T) {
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
	rows := func(s app.Sort) []string {
		return folders(app.NewIndex(apps).Rows(app.Query{Env: env, Screen: app.Leads, View: app.ViewLeads, Sort: s}))
	}
	for name, c := range map[string]struct {
		sort app.Sort
		want []string
	}{
		"company":  {app.SortCompany, []string{"abe", "mid", "zed", "broken"}},
		"fit":      {app.SortFit, []string{"zed", "mid", "abe", "broken"}},
		"coverage": {app.SortCoverage, []string{"mid", "abe", "zed", "broken"}},
		"soonest":  {app.SortSoonest, []string{"mid", "zed", "abe", "broken"}},
	} {
		if got := rows(c.sort); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestPipelineFollowUpsView(t *testing.T) {
	x := app.NewIndex(sample())
	q := app.Query{Env: env, Screen: app.Pipeline, View: app.ViewFollowUps}
	got := folders(x.Rows(q))
	if want := []string{"applied-due"}; !slices.Equal(got, want) {
		t.Errorf("follow-ups = %v, want %v", got, want)
	}
	if x.ReadableCount(q) != len(got) {
		t.Errorf("ReadableCount = %d, want %d", x.ReadableCount(q), len(got))
	}
	if slices.Contains(app.Views(app.Pipeline), app.ViewFollowUps) {
		t.Error("ViewFollowUps joined Views(Pipeline)")
	}
}
