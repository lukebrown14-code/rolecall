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

// sample covers every place. Names say where each one belongs.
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

func query(p tracker.Place) tracker.Query {
	return tracker.Query{Place: p, Env: env}
}

func check(t *testing.T, q tracker.Query, want ...string) {
	t.Helper()
	got := names(tracker.NewIndex(sample()).Rows(q))
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %v, want %v", q.Place, got, want)
	}
}

// every is all of sample, each place in its own order.
var every = []string{"lead-ageing", "lead-soon", "lead-later", "lead-open", "lead-expired", "draft", "draft-unclear", "applied-due", "applied-new",
	"offer", "interviewing", "withdrawn", "rejected", "dismissed", "filtered"}

func TestRowsOfEveryPlace(t *testing.T) {
	t.Parallel()
	check(t, query(tracker.PlaceLeads), every[:5]...)
	check(t, query(tracker.PlacePreparing), every[5:7]...)
	check(t, query(tracker.PlaceWaiting), every[7:9]...)
	check(t, query(tracker.PlaceTalking), every[9:11]...)
	check(t, query(tracker.PlaceClosed), every[11:13]...)
	check(t, query(tracker.PlaceDismissed), "dismissed")
	check(t, query(tracker.PlaceFiltered), "filtered")
	check(t, query(tracker.PlaceAll), every...)
}

func TestEachStatusHasOnePlace(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]tracker.Place{
		store.StatusLead: tracker.PlaceLeads, store.StatusShortlisted: tracker.PlacePreparing, store.StatusDraft: tracker.PlacePreparing,
		store.StatusApplied: tracker.PlaceWaiting, store.StatusInterviewing: tracker.PlaceTalking, store.StatusOffer: tracker.PlaceTalking,
		store.StatusAccepted: tracker.PlaceTalking, store.StatusRejected: tracker.PlaceClosed, store.StatusWithdrawn: tracker.PlaceClosed,
		store.StatusDismissed: tracker.PlaceDismissed, "": tracker.PlaceLeads,
	} {
		if got := tracker.PlaceOf(store.Application{Status: status}); got != want {
			t.Errorf("%q is in %q, want %q", status, got, want)
		}
	}
}

func TestTrackFilter(t *testing.T) {
	t.Parallel()
	q := query(tracker.PlaceAll)
	q.Track = tracker.OnTrack("Platform")
	check(t, q, "lead-open", "draft")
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

func TestCountLeavesOutWhatCannotBeRead(t *testing.T) {
	t.Parallel()
	apps := sample()
	apps[0].Malformed = errors.New("unreadable")
	x := tracker.NewIndex(apps)
	for _, p := range tracker.Places() {
		q := query(p)
		filtered := q
		filtered.Track, filtered.Search = tracker.OnTrack("SWE"), "lead"
		for _, q := range []tracker.Query{q, filtered} {
			readable := 0
			for _, row := range x.Rows(q) {
				if row.Malformed == nil {
					readable++
				}
			}
			if got := x.Count(q); got != readable {
				t.Errorf("%s search %q: counted %d, want %d", p, q.Search, got, readable)
			}
		}
	}
}

func TestLeadsNewestFirstMixesExpiredBackIn(t *testing.T) {
	t.Parallel()
	q := query(tracker.PlaceLeads)
	q.Sort = tracker.SortNewest
	check(t, q, "lead-expired", "lead-open", "lead-soon", "lead-later", "lead-ageing")
}

func TestSearch(t *testing.T) {
	t.Parallel()
	q := query(tracker.PlaceAll)
	q.Search = "APPLIED"
	check(t, q, "applied-due", "applied-new")
	q.Search = "example co"
	check(t, q, every...)

	// A malformed Application matches only by its folder, never its partial fields.
	broken := role("broken", store.StatusLead, "2026-06-01", func(a *store.Application) {
		a.Title, a.Malformed = "Partial Title", errors.New("bad meta.yml")
	})
	for search, want := range map[string]bool{"SWE/broken": true, "partial": false, "jobs": false} {
		q := query(tracker.PlaceLeads)
		q.Search = search
		if got := len(tracker.NewIndex([]store.Application{broken}).Rows(q)) == 1; got != want || q.Matches(broken) != want {
			t.Errorf("search %q: listed %v, Matches %v, want %v", search, got, q.Matches(broken), want)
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
		q := query(tracker.PlaceLeads)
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
