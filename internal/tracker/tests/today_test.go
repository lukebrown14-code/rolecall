package tracker_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func step(at string) func(*store.Application) {
	return func(a *store.Application) { a.NextStep = &store.NextStep{At: at, What: "call"} }
}

func datedNames(items []tracker.Dated) []string {
	var out []string
	for _, i := range items {
		out = append(out, i.App.Title)
	}
	return out
}

func titles(apps []store.Application) []string {
	var out []string
	for _, a := range apps {
		out = append(out, a.Title)
	}
	return out
}

// now is 15 June in every test here.
func TestTodayFor(t *testing.T) {
	t.Parallel()
	apps := []store.Application{
		role("closes-later", store.StatusLead, "2026-06-10", closes("2026-06-22")),
		role("closes-today", store.StatusDraft, "2026-06-10", closes("2026-06-15")),
		role("step-tomorrow", store.StatusInterviewing, "2026-06-10", step("2026-06-16T10:00")),
		role("step-yesterday", store.StatusInterviewing, "2026-06-10", step("2026-06-14")),
		role("step-long-past", store.StatusInterviewing, "2026-06-10", step("2026-05-20")),
		role("applied-overdue", store.StatusApplied, "2026-05-01"),
		role("applied-older", store.StatusApplied, "2026-04-01"),
		role("applied-new", store.StatusApplied, "2026-06-12"),
		role("sent-closing", store.StatusApplied, "2026-06-12", closes("2026-06-16")),
		role("missed-recently", store.StatusLead, "2026-06-01", closes("2026-06-14")),
		role("missed-long-ago", store.StatusDraft, "2026-06-01", closes("2026-06-02")),
		role("dismissed", store.StatusDismissed, "2026-06-01", closes("2026-06-16"), step("2026-06-16")),
		role("rejected-with-step", store.StatusRejected, "2026-06-01", step("2026-06-18")),
		role("offer-undated", store.StatusOffer, "2026-06-10"),
		role("offer-dated", store.StatusOffer, "2026-06-10", step("2026-06-19")),
		role("unreadable", store.StatusLead, "2026-06-01", closes("2026-06-15"), func(a *store.Application) {
			a.Malformed = &store.ParseError{Reason: errors.New("bad")}
		}),
	}
	got := tracker.TodayFor(apps, nil, env)
	for _, c := range []struct {
		what      string
		got, want []string
	}{
		{"dated", datedNames(got.Dated), []string{"step-yesterday", "closes-today", "step-tomorrow", "offer-dated", "closes-later"}},
		{"missed", datedNames(got.Missed), []string{"missed-recently", "missed-long-ago"}},
		{"offers", titles(got.Offers), []string{"offer-dated", "offer-undated"}},
		{"leads", titles(got.Leads), []string{"closes-later"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s = %v, want %v", c.what, c.got, c.want)
		}
	}
	var follow []string
	for _, f := range got.FollowUps {
		follow = append(follow, f.App.Title)
	}
	if want := []string{"applied-older", "applied-overdue"}; !slices.Equal(follow, want) {
		t.Errorf("follow-ups = %v, want %v", follow, want)
	}
	if due := got.Due(env.Now); due != 2 {
		t.Errorf("due = %d, want the late step and today's close date", due)
	}
	if kind := got.Dated[3].Kind; kind != tracker.DatedReply {
		t.Errorf("an offer's next step is kind %v, want a reply", kind)
	}
}

func TestTodayForWithNoFollowUpPeriodListsNoFollowUps(t *testing.T) {
	t.Parallel()
	off := env
	off.FollowUpDays = 0
	if got := tracker.TodayFor([]store.Application{role("applied", store.StatusApplied, "2026-01-01")}, nil, off); len(got.FollowUps) != 0 {
		t.Errorf("follow-ups = %v, want none", got.FollowUps)
	}
}

// An appointment written as both an event and the next step is one thing, and one with an
// outcome is done.
func TestTodayForReadsEvents(t *testing.T) {
	t.Parallel()
	app := role("interviewing", store.StatusInterviewing, "2026-06-10", step("2026-06-16T10:00"))
	event := func(id int64, details store.EventDetails) store.ApplicationEvent {
		return store.ApplicationEvent{ID: id, EventRevision: store.EventRevision{EventDetails: details}}
	}
	events := map[string][]store.ApplicationEvent{app.Folder: {
		event(1, store.EventDetails{Kind: "interview", Title: "Panel", At: "2026-06-16T10:00", Place: "Level 3"}),
		event(2, store.EventDetails{Kind: "interview", Title: "Screen", At: "2026-06-15T09:00", Outcome: "Went well"}),
		event(3, store.EventDetails{Kind: "assessment", Title: "Exercise", Deadline: "2026-06-17"}),
	}}
	got := tracker.TodayFor([]store.Application{app}, events, env).Dated
	if len(got) != 2 || got[0].Title != "Panel" || got[0].Kind != tracker.DatedInterview || got[0].Place != "Level 3" ||
		got[1].Title != "Exercise" || got[1].Kind != tracker.DatedAssessment {
		t.Fatalf("dated = %+v, want the panel once, then the exercise", got)
	}
}

func TestDatedMoments(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	at := func(clock string) time.Time {
		c, _ := time.Parse("15:04", clock)
		return day.Add(time.Duration(c.Hour())*time.Hour + time.Duration(c.Minute())*time.Minute)
	}
	interview := tracker.Dated{Kind: tracker.DatedInterview, Day: day, Time: "13:30"}
	call := tracker.Dated{Kind: tracker.DatedStep, Day: day, Time: "13:30"}
	for _, c := range []struct {
		d                tracker.Dated
		clock            string
		underway, passed bool
	}{
		{interview, "13:29", false, false},
		{interview, "13:30", true, false},
		{interview, "14:59", true, false},
		{interview, "15:00", false, true},
		{call, "13:30", false, true},
		{tracker.Dated{Kind: tracker.DatedCloses, Day: day}, "23:59", false, false},
	} {
		if u, p := c.d.Underway(at(c.clock)), c.d.Passed(at(c.clock)); u != c.underway || p != c.passed {
			t.Errorf("%v at %s: underway %v, passed %v; want %v, %v", c.d.Kind, c.clock, u, p, c.underway, c.passed)
		}
	}
}

// One Application's dates are all of them, however old, and none once it has ended.
func TestDatedFor(t *testing.T) {
	t.Parallel()
	events := []store.ApplicationEvent{
		{ID: 1, EventRevision: store.EventRevision{Revision: 1, EventDetails: store.EventDetails{Kind: "interview", Title: "First call", At: "2026-05-02T09:00", Outcome: "Good"}}},
		{ID: 2, EventRevision: store.EventRevision{Revision: 1, EventDetails: store.EventDetails{Kind: "interview", Title: "Panel", At: "2026-05-04T09:00"}}},
		{ID: 3, EventRevision: store.EventRevision{Revision: 1, EventDetails: store.EventDetails{Kind: "interview", Title: "Technical", At: "2026-06-16T10:00"}}},
	}
	a := role("talking", store.StatusInterviewing, "2026-06-10", step("2026-06-16T10:00"))
	var got []string
	for _, d := range tracker.DatedFor(a, events, env) {
		got = append(got, d.Title)
	}
	if want := []string{"Panel", "Technical"}; !slices.Equal(got, want) {
		t.Errorf("DatedFor = %q, want %q", got, want)
	}
	lead := role("closing", store.StatusLead, "2026-06-10", closes("2026-06-02"))
	if d := tracker.DatedFor(lead, nil, env); len(d) != 1 || d[0].Kind != tracker.DatedCloses || !d[0].Passed(env.Now) {
		t.Errorf("DatedFor a Lead whose ad closed = %+v", d)
	}
	a.Status = store.StatusRejected
	if d := tracker.DatedFor(a, events, env); d != nil {
		t.Errorf("DatedFor a closed Application = %+v, want none", d)
	}
}
