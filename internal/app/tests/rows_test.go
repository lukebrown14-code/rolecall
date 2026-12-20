package app_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

var (
	now  = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	root = filepath.FromSlash("/workspace")
	env  = app.Env{Root: root, Now: now, FollowUpDays: 14,
		Rules: store.SearchRules{MaxPostingAgeDays: 30, ExpiryWarningDays: 5}}
)

// role is a fictional Application whose one Status entry is at.
func role(name, status, at string, edit ...func(*store.Application)) store.Application {
	a := store.Application{Folder: filepath.Join(root, "jobs", "SWE", name), Title: name,
		Company: "Example Co", Track: "SWE", Status: status,
		StatusLog: []store.StatusEntry{{Status: status, At: at}}}
	a.LastChange = &a.StatusLog[0]
	if status != store.StatusLead && status != store.StatusDraft && status != store.StatusDismissed {
		a.AppliedDate = &a.StatusLog[0]
	}
	for _, e := range edit {
		e(&a)
	}
	return a
}

func closes(day string) func(*store.Application) {
	return func(a *store.Application) { a.Closes = day }
}
func track(name string) func(*store.Application) {
	return func(a *store.Application) { a.Track = name }
}

// sample covers every view. Names say where each one belongs.
func sample() []store.Application {
	return []store.Application{
		role("lead-later", store.StatusLead, "2026-06-01", closes("2026-07-30")),
		role("lead-soon", store.StatusLead, "2026-06-02", closes("2026-06-18")),
		role("lead-expired", store.StatusLead, "2026-06-14", closes("2026-06-01")),
		role("lead-open", store.StatusLead, "2026-06-10", track("Platform")),
		role("lead-ageing", store.StatusLead, "2026-05-01", func(a *store.Application) { a.Posted = "2026-05-18" }),
		role("dismissed", store.StatusDismissed, "2026-06-03"),
		role("filtered", store.StatusDismissed, "2026-06-04", func(a *store.Application) { a.FilterReason = store.FilterExpired }),
		role("draft", store.StatusDraft, "2026-06-05", closes("2026-06-20"), track("Platform")),
		role("draft-unclear", store.StatusDraft, "2026-06-05", func(a *store.Application) { a.ClosesUnclear = true }),
		role("applied-new", store.StatusApplied, "2026-06-12"),
		role("applied-due", store.StatusApplied, "2026-05-01"),
		role("interviewing", store.StatusInterviewing, "2026-06-10"),
		role("offer", store.StatusOffer, "2026-06-11"),
		role("rejected", store.StatusRejected, "2026-05-20"),
		role("withdrawn", store.StatusWithdrawn, "2026-06-09", track("")),
	}
}

func names(rows []store.Application) []string {
	out := []string{}
	for _, a := range rows {
		out = append(out, filepath.Base(a.Folder))
	}
	return out
}

func query(s app.Screen, v app.View) app.Query { return app.Query{Screen: s, View: v, Env: env} }

func check(t *testing.T, q app.Query, want ...string) {
	t.Helper()
	got := names(app.Rows(sample(), q))
	if !slices.Equal(got, want) {
		t.Errorf("%s › %s: got %v, want %v", q.Screen, q.View, got, want)
	}
	if n := app.NewIndex(sample()).Count(q); n != len(want) {
		t.Errorf("%s › %s: Count %d, want %d", q.Screen, q.View, n, len(want))
	}
}

func TestRowsOfEveryView(t *testing.T) {
	check(t, query(app.Leads, app.ViewLeads), "lead-ageing", "lead-soon", "lead-later", "lead-open", "lead-expired")
	check(t, query(app.Leads, app.ViewDismissed), "dismissed")
	check(t, query(app.Leads, app.ViewFiltered), "filtered")
	check(t, query(app.Drafts, app.ViewDrafts), "draft", "draft-unclear")
	check(t, query(app.Drafts, app.ViewDeadlines),
		"lead-ageing", "lead-soon", "draft", "lead-later", "lead-expired", "draft-unclear")
	check(t, query(app.Pipeline, app.ViewApplied), "applied-due", "applied-new")
	check(t, query(app.Pipeline, app.ViewInterviewing), "interviewing")
	check(t, query(app.Pipeline, app.ViewOffer), "offer")
	check(t, query(app.Pipeline, app.ViewClosed), "withdrawn", "rejected")
	check(t, query(app.Pipeline, app.ViewAll),
		"applied-due", "applied-new", "interviewing", "offer", "withdrawn", "rejected")
}

func TestAViewOfAnotherScreenHasNoRows(t *testing.T) {
	check(t, query(app.Leads, app.ViewAll))
	check(t, query(app.Pipeline, app.ViewDeadlines))
}

func TestLeadsNewestFirstMixesExpiredBackIn(t *testing.T) {
	q := query(app.Leads, app.ViewLeads)
	q.Sort = app.SortNewest
	check(t, q, "lead-expired", "lead-open", "lead-soon", "lead-later", "lead-ageing")
}

func TestTrackFilter(t *testing.T) {
	q := query(app.Drafts, app.ViewDeadlines)
	q.Track = app.OnTrack("Platform")
	check(t, q, "draft")
	q = query(app.Pipeline, app.ViewAll)
	q.Track = app.OnTrack("") // the Applications with no Track, not All
	check(t, q, "withdrawn")

	got := app.Tracks(sample(), []string{"Platform"})
	if want := []string{"Platform", "", "SWE"}; !slices.Equal(got, want) {
		t.Errorf("Tracks: got %q, want %q", got, want)
	}
	if app.TrackLabel("") != app.NoTrack || app.TrackLabel("SWE") != "SWE" {
		t.Error("TrackLabel does not name the empty Track")
	}
}

func TestSearch(t *testing.T) {
	q := query(app.Pipeline, app.ViewAll)
	q.Search = "APPLIED"
	check(t, q, "applied-due", "applied-new")
	q.Search = "example co"
	check(t, q, "applied-due", "applied-new", "interviewing", "offer", "withdrawn", "rejected")

	// A malformed Application matches only by its folder, never its partial fields.
	broken := role("broken", store.StatusLead, "2026-06-01", func(a *store.Application) {
		a.Title, a.Malformed = "Partial Title", errors.New("bad meta.yml")
	})
	for search, want := range map[string]bool{"SWE/broken": true, "partial": false, "jobs": false} {
		q := query(app.Leads, app.ViewLeads)
		q.Search = search
		if got := len(app.Rows([]store.Application{broken}, q)) == 1; got != want || q.Matches(broken) != want {
			t.Errorf("search %q: listed %v, Matches %v, want %v", search, got, q.Matches(broken), want)
		}
	}
}

func TestViewCounts(t *testing.T) {
	q := query(app.Leads, "")
	q.Track = app.OnTrack("Platform")
	got := app.NewIndex(sample()).ViewCounts(q)
	want := []app.ViewCount{
		{View: app.ViewLeads, Shown: 1, Total: 5},
		{View: app.ViewDismissed, Total: 1},
		{View: app.ViewFiltered, Total: 1},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestElsewhere(t *testing.T) {
	x := app.NewIndex(sample())
	q := query(app.Leads, app.ViewLeads)
	q.Search = "draft"
	got := x.Elsewhere(q)
	// Both Drafts are in the Drafts view and in Deadlines, and each counts once.
	want := []app.Match{{Screen: app.Drafts, View: app.ViewDrafts, Label: "Drafts", Count: 2}}
	if !slices.Equal(got, want) {
		t.Errorf("another screen: got %v, want %v", got, want)
	}
	q.Search = "dismissed"
	want = []app.Match{{Screen: app.Leads, View: app.ViewDismissed, Label: "Dismissed", Count: 1}}
	if got := x.Elsewhere(q); !slices.Equal(got, want) {
		t.Errorf("another view: got %v, want %v", got, want)
	}
	q = query(app.Pipeline, app.ViewAll)
	q.Search = "offer"
	if got := x.Elsewhere(q); got != nil {
		t.Errorf("All already shows its parts: got %v", got)
	}
}

func TestLocation(t *testing.T) {
	for _, a := range sample() {
		s, v := app.Location(a)
		if !slices.Contains(app.Views(s), v) {
			t.Errorf("%s is listed in %s › %s, which is not a view", a.Title, s, v)
		}
	}
}

func TestCloseDate(t *testing.T) {
	for _, c := range []struct {
		closes, words string
		urgency       app.Urgency
	}{
		{"", "", app.UrgencyNone},
		{"soonish", "closes soonish", app.UrgencyLater},
		{"2026-06-14", "expired 14 Jun", app.UrgencyPast},
		{"2025-12-31", "expired 31 Dec 2025", app.UrgencyPast},
		{"2026-06-15", "closes today", app.UrgencyUrgent},
		{"2026-06-17", "closes in 2d", app.UrgencyUrgent},
		{"2026-06-18", "closes in 3d (soon)", app.UrgencySoon},
		{"2026-06-22", "closes in 7d (soon)", app.UrgencySoon},
		{"2026-06-23", "closes in 8d", app.UrgencyLater},
	} {
		words, urgency := app.CloseDate(c.closes, now)
		if words != c.words || urgency != c.urgency {
			t.Errorf("%q: got %q %v, want %q %v", c.closes, words, urgency, c.words, c.urgency)
		}
	}
}

func TestAges(t *testing.T) {
	for n, want := range map[int]string{13: "13d", 14: "2w", 60: "2mo", 729: "24mo", 730: "2y"} {
		if got := app.Span(n); got != want {
			t.Errorf("Span(%d) = %q, want %q", n, got, want)
		}
	}
	for date, want := range map[string]string{
		"2026-06-15": "today", "2026-06-19": "in 4d", "2026-06-12": "3d ago", "2026-01-02": "Jan 2026",
	} {
		if got, _ := app.Ago(date, now); got != want {
			t.Errorf("Ago(%s) = %q, want %q", date, got, want)
		}
	}
	a := role("aged", store.StatusLead, "2026-06-01", func(a *store.Application) { a.Posted = "2026-05-18" })
	if got := app.PostedAge(a, now); got != "28d" {
		t.Errorf("PostedAge = %q", got)
	}
	for posted, want := range map[string]string{
		"2026-05-18": "expires in 2 days", "2026-05-17": "expires in 1 day", "2026-05-16": "past the age limit",
	} {
		a.Posted = posted
		if got := app.AgeWarning(a, env.Rules, now); got != want {
			t.Errorf("AgeWarning of an ad posted %s = %q, want %q", posted, got, want)
		}
	}
	if app.FollowUpLate(7) || !app.FollowUpLate(8) {
		t.Error("FollowUpLate turns after a week")
	}
}

func TestReadableCountsMatchDisplayedRows(t *testing.T) {
	apps := sample()
	apps[0].Malformed = errors.New("unreadable")
	x := app.NewIndex(apps)
	for _, screen := range app.Screens() {
		views := app.Views(screen)
		if screen == app.Pipeline {
			views = append(views, app.ViewFollowUps)
		}
		for _, view := range views {
			q := query(screen, view)
			filtered := q
			filtered.Track, filtered.Search = app.OnTrack("SWE"), "lead"
			for _, query := range []app.Query{q, filtered} {
				rows := x.Rows(query)
				readable := 0
				for _, row := range rows {
					if row.Malformed == nil {
						readable++
					}
				}
				if got := x.ReadableCount(query); got != readable || x.Count(query) != len(rows) {
					t.Errorf("%s %s search %q: got %d readable of %d, want %d of %d", screen, view, query.Search, got, x.Count(query), readable, len(rows))
				}
			}
		}
	}
}

func TestCountingDoesNotAllocateListsAsMatchesGrow(t *testing.T) {
	q := query(app.Pipeline, app.ViewIncludingInactive)
	allocations := func(n int) float64 {
		x := app.NewIndex(make([]store.Application, n))
		return testing.AllocsPerRun(10, func() {
			if x.ReadableCount(q) != n || x.Count(q) != n {
				t.Fatal("missing rows")
			}
		})
	}
	if one, many := allocations(1), allocations(500); many > one {
		t.Fatalf("count allocations grew from %v to %v", one, many)
	}
}
