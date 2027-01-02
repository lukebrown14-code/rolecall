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
	env  = tracker.Env{Now: now, FollowUpDays: 14,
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

// sorted is the Leads among apps, in the order they want a decision.
func sorted(apps []store.Application, env tracker.Env) []string {
	var leads []tracker.Entry
	for _, e := range tracker.Entries(apps, nil, env) {
		if e.On(tracker.PlaceLeads, env.Now) {
			leads = append(leads, e)
		}
	}
	tracker.SortLeads(leads, env)
	out := []string{}
	for _, e := range leads {
		out = append(out, filepath.Base(e.App.Folder))
	}
	return out
}

func TestLeadsGoByDeadline(t *testing.T) {
	t.Parallel()
	if got, want := sorted(sample(), env), []string{"lead-ageing", "lead-soon", "lead-later", "lead-open", "lead-expired"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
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

func TestTracksAddUpToEveryApplication(t *testing.T) {
	t.Parallel()
	got := tracker.Tracks(sample(), []string{"Platform"})
	if want := []string{"Platform", "", "SWE"}; !slices.Equal(got, want) {
		t.Errorf("Tracks: got %q, want %q", got, want)
	}
	if tracker.TrackLabel("") != tracker.NoTrack || tracker.TrackLabel("SWE") != "SWE" {
		t.Error("TrackLabel does not name the empty Track")
	}
}

func TestMatches(t *testing.T) {
	t.Parallel()
	for _, a := range sample() {
		if !tracker.Matches(root, "", a) || !tracker.Matches(root, "EXAMPLE co", a) || tracker.Matches(root, "nowhere", a) {
			t.Errorf("%s is not matched by its company and title", a.Folder)
		}
	}
	// One that cannot be read matches only by its folder, never its partial fields.
	broken := role("broken", store.StatusLead, "2026-06-01", func(a *store.Application) {
		a.Title, a.Malformed = "Partial Title", errors.New("bad meta.yml")
	})
	for search, want := range map[string]bool{"SWE/broken": true, "partial": false, "jobs": false} {
		if got := tracker.Matches(root, search, broken); got != want {
			t.Errorf("search %q: %v, want %v", search, got, want)
		}
	}
}

func TestAgeWarning(t *testing.T) {
	t.Parallel()
	a := role("aged", store.StatusLead, "2026-06-01", func(a *store.Application) { a.Posted = "2026-05-18" })
	for posted, want := range map[string]string{
		"2026-05-18": "Reaches your age limit in 2 days", "2026-05-17": "Reaches your age limit in 1 day", "2026-05-16": "Past your age limit",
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
	for preferred, want := range map[string][]string{
		"":       {"sooner-away", "same-away", "same-home", "later-home", "open-away", "open-home"},
		"Sydney": {"sooner-away", "same-home", "same-away", "later-home", "open-home", "open-away"},
	} {
		env := env
		env.PreferredPlace = preferred
		if got := sorted(apps, env); !slices.Equal(got, want) {
			t.Errorf("preferred %q: got %v, want %v", preferred, got, want)
		}
	}
}
