package tracker_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

var (
	now  = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	root = filepath.FromSlash("/workspace")
	env  = tracker.Env{Root: root, Now: now, FollowUpDays: 14,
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

func query(s tracker.Screen, v tracker.View) tracker.Query {
	return tracker.Query{Screen: s, View: v, Env: env}
}

func check(t *testing.T, q tracker.Query, want ...string) {
	t.Helper()
	got := names(tracker.NewIndex(sample()).Rows(q))
	if !slices.Equal(got, want) {
		t.Errorf("%s › %s: got %v, want %v", q.Screen, q.View, got, want)
	}
}

func TestRowsOfEveryView(t *testing.T) {
	t.Parallel()
	check(t, query(tracker.Leads, tracker.ViewLeads), "lead-ageing", "lead-soon", "lead-later", "lead-open", "lead-expired")
	check(t, query(tracker.Leads, tracker.ViewDismissed), "dismissed")
	check(t, query(tracker.Leads, tracker.ViewFiltered), "filtered")
	check(t, query(tracker.Drafts, tracker.ViewDrafts), "draft", "draft-unclear")
	check(t, query(tracker.Drafts, tracker.ViewDeadlines),
		"lead-ageing", "lead-soon", "draft", "lead-later", "lead-expired", "draft-unclear")
	check(t, query(tracker.Pipeline, tracker.ViewApplied), "applied-due", "applied-new")
	check(t, query(tracker.Pipeline, tracker.ViewInterviewing), "interviewing")
	check(t, query(tracker.Pipeline, tracker.ViewOffer), "offer")
	check(t, query(tracker.Pipeline, tracker.ViewClosed), "withdrawn", "rejected")
	check(t, query(tracker.Pipeline, tracker.ViewAll),
		"applied-due", "applied-new", "interviewing", "offer", "withdrawn", "rejected")
}

func TestAViewOfAnotherScreenHasNoRows(t *testing.T) {
	t.Parallel()
	check(t, query(tracker.Leads, tracker.ViewAll))
	check(t, query(tracker.Pipeline, tracker.ViewDeadlines))
}

func TestLeadsNewestFirstMixesExpiredBackIn(t *testing.T) {
	t.Parallel()
	q := query(tracker.Leads, tracker.ViewLeads)
	q.Sort = tracker.SortNewest
	check(t, q, "lead-expired", "lead-open", "lead-soon", "lead-later", "lead-ageing")
}

func TestTrackFilter(t *testing.T) {
	t.Parallel()
	q := query(tracker.Drafts, tracker.ViewDeadlines)
	q.Track = tracker.OnTrack("Platform")
	check(t, q, "draft")
	q = query(tracker.Pipeline, tracker.ViewAll)
	q.Track = tracker.OnTrack("") // the Applications with no Track, not All
	check(t, q, "withdrawn")

	got := tracker.Tracks(sample(), []string{"Platform"})
	if want := []string{"Platform", "", "SWE"}; !slices.Equal(got, want) {
		t.Errorf("Tracks: got %q, want %q", got, want)
	}
	if tracker.TrackLabel("") != tracker.NoTrack || tracker.TrackLabel("SWE") != "SWE" {
		t.Error("TrackLabel does not name the empty Track")
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()
	q := query(tracker.Pipeline, tracker.ViewAll)
	q.Search = "APPLIED"
	check(t, q, "applied-due", "applied-new")
	q.Search = "example co"
	check(t, q, "applied-due", "applied-new", "interviewing", "offer", "withdrawn", "rejected")

	// A malformed Application matches only by its folder, never its partial fields.
	broken := role("broken", store.StatusLead, "2026-06-01", func(a *store.Application) {
		a.Title, a.Malformed = "Partial Title", errors.New("bad meta.yml")
	})
	for search, want := range map[string]bool{"SWE/broken": true, "partial": false, "jobs": false} {
		q := query(tracker.Leads, tracker.ViewLeads)
		q.Search = search
		if got := len(tracker.NewIndex([]store.Application{broken}).Rows(q)) == 1; got != want || q.Matches(broken) != want {
			t.Errorf("search %q: listed %v, Matches %v, want %v", search, got, q.Matches(broken), want)
		}
	}
}

func TestElsewhere(t *testing.T) {
	t.Parallel()
	x := tracker.NewIndex(sample())
	q := query(tracker.Leads, tracker.ViewLeads)
	q.Search = "draft"
	got := x.Elsewhere(q)
	// Both Drafts are in the Drafts view and in Deadlines, and each counts once.
	want := []tracker.Match{{Screen: tracker.Drafts, View: tracker.ViewDrafts, Label: "Drafts", Count: 2}}
	if !slices.Equal(got, want) {
		t.Errorf("another screen: got %v, want %v", got, want)
	}
	q.Search = "dismissed"
	want = []tracker.Match{{Screen: tracker.Leads, View: tracker.ViewDismissed, Label: "Dismissed", Count: 1}}
	if got := x.Elsewhere(q); !slices.Equal(got, want) {
		t.Errorf("another view: got %v, want %v", got, want)
	}
	q = query(tracker.Pipeline, tracker.ViewAll)
	q.Search = "offer"
	if got := x.Elsewhere(q); got != nil {
		t.Errorf("All already shows its parts: got %v", got)
	}
}

func TestLocation(t *testing.T) {
	t.Parallel()
	for _, a := range sample() {
		s, v := tracker.Location(a)
		if !slices.Contains(tracker.Views(s), v) {
			t.Errorf("%s is listed in %s › %s, which is not a view", a.Title, s, v)
		}
	}
}

func TestPostingAgeAndWarning(t *testing.T) {
	t.Parallel()
	a := role("aged", store.StatusLead, "2026-06-01", func(a *store.Application) { a.Posted = "2026-05-18" })
	if got := tracker.PostedAge(a, now); got != "28d" {
		t.Errorf("PostedAge = %q", got)
	}
	for posted, want := range map[string]string{
		"2026-05-18": "expires in 2 days", "2026-05-17": "expires in 1 day", "2026-05-16": "past the age limit",
	} {
		a.Posted = posted
		if got := tracker.AgeWarning(a, env.Rules, now); got != want {
			t.Errorf("AgeWarning of an ad posted %s = %q, want %q", posted, got, want)
		}
	}
}

func TestReadableCountsMatchDisplayedRows(t *testing.T) {
	t.Parallel()
	apps := sample()
	apps[0].Malformed = errors.New("unreadable")
	x := tracker.NewIndex(apps)
	for _, screen := range tracker.Screens() {
		views := tracker.Views(screen)
		if screen == tracker.Pipeline {
			views = append(views, tracker.ViewFollowUps)
		}
		for _, view := range views {
			q := query(screen, view)
			filtered := q
			filtered.Track, filtered.Search = tracker.OnTrack("SWE"), "lead"
			for _, query := range []tracker.Query{q, filtered} {
				rows := x.Rows(query)
				readable := 0
				for _, row := range rows {
					if row.Malformed == nil {
						readable++
					}
				}
				if got := x.ReadableCount(query); got != readable {
					t.Errorf("%s %s search %q: got %d readable, want %d of %d", screen, view, query.Search, got, readable, len(rows))
				}
			}
		}
	}
}

func TestCountingDoesNotAllocateListsAsMatchesGrow(t *testing.T) {
	q := query(tracker.Pipeline, tracker.ViewIncludingInactive)
	allocations := func(n int) float64 {
		x := tracker.NewIndex(make([]store.Application, n))
		return testing.AllocsPerRun(10, func() {
			if x.ReadableCount(q) != n {
				t.Fatal("missing rows")
			}
		})
	}
	if one, many := allocations(1), allocations(500); many > one {
		t.Fatalf("count allocations grew from %v to %v", one, many)
	}
}

func TestLeadsPreferredPlaceBreaksDeadlineTies(t *testing.T) {
	t.Parallel()
	in := func(place, fit string) func(*store.Application) {
		return func(a *store.Application) { a.Location, a.Fit = place, fit }
	}
	apps := []store.Application{
		role("sooner-away", store.StatusLead, "2026-06-01", closes("2026-06-18"), in("Melbourne", "")),
		role("later-home", store.StatusLead, "2026-06-02", closes("2026-06-30"), in("Sydney", store.FitStrong)),
		role("same-away", store.StatusLead, "2026-06-03", closes("2026-06-25"), in("Sydneyham", store.FitStrong)),
		role("same-home", store.StatusLead, "2026-06-04", closes("2026-06-25"), in("sydney NSW", store.FitPoor)),
		role("open-away", store.StatusLead, "2026-06-05", in("Melbourne", store.FitStrong)),
		role("open-home", store.StatusLead, "2026-06-06", in("Sydney", store.FitPoor)),
	}
	rows := func(preferred string, s tracker.Sort) []string {
		q := query(tracker.Leads, tracker.ViewLeads)
		q.Env.PreferredPlace, q.Sort = preferred, s
		return names(tracker.NewIndex(apps).Rows(q))
	}
	for _, c := range []struct {
		preferred string
		sort      tracker.Sort
		want      []string
	}{
		{"", tracker.SortDeadline, []string{"sooner-away", "same-away", "same-home", "later-home", "open-away", "open-home"}},
		{"Sydney", tracker.SortDeadline, []string{"sooner-away", "same-home", "same-away", "later-home", "open-home", "open-away"}},
		{"Sydney", tracker.SortNewest, []string{"open-home", "open-away", "same-home", "same-away", "later-home", "sooner-away"}},
	} {
		if got := rows(c.preferred, c.sort); !slices.Equal(got, c.want) {
			t.Errorf("preferred %q sort %d: got %v, want %v", c.preferred, c.sort, got, c.want)
		}
	}
}
