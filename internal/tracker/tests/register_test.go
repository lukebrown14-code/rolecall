package tracker_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func entryOf(a store.Application, events ...store.ApplicationEvent) tracker.Entry {
	return tracker.Entries([]store.Application{a}, map[string][]store.ApplicationEvent{a.Folder: events}, env)[0]
}

func eventOf(title, at, outcome string) store.ApplicationEvent {
	return store.ApplicationEvent{EventRevision: store.EventRevision{EventDetails: store.EventDetails{Kind: "interview", Title: title, At: at, Outcome: outcome}}}
}

func takenBack(e store.ApplicationEvent) store.ApplicationEvent {
	e.Outcome = store.EventTakenBack
	return e
}

func entryNames(entries []tracker.Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, filepath.Base(e.App.Folder))
	}
	return out
}

func had(status, at string) func(*store.Application) {
	return func(a *store.Application) {
		a.StatusLog = append([]store.StatusEntry{{Status: status, At: at}}, a.StatusLog...)
		a.LastChange = &a.StatusLog[len(a.StatusLog)-1]
	}
}

func TestWhatAnApplicationWantsNext(t *testing.T) {
	t.Parallel()
	ready := func(a *store.Application) { a.Documents = store.DocsReady }
	for name, c := range map[string]struct {
		app  store.Application
		what string // "" for nothing
		late bool
	}{
		"a Lead that closes":             {role("x", store.StatusLead, "2026-06-10", closes("2026-06-20")), tracker.WhatDecide, false},
		"a Draft to write":               {role("x", store.StatusDraft, "2026-06-10", closes("2026-06-20")), tracker.WhatWrite, false},
		"a Draft to send":                {role("x", store.StatusDraft, "2026-06-10", closes("2026-06-20"), ready), tracker.WhatSend, false},
		"an ad that closed":              {role("x", store.StatusDraft, "2026-06-01", closes("2026-06-12")), tracker.WhatClosed, true},
		"a booked step":                  {role("x", store.StatusInterviewing, "2026-06-10", step("2026-06-16T10:00")), "call", false},
		"a step just missed":             {role("x", store.StatusInterviewing, "2026-06-10", step("2026-06-14")), "call", true},
		"a follow-up due":                {role("x", store.StatusApplied, "2026-05-01"), tracker.WhatFollow, false},
		"a follow-up not due":            {role("x", store.StatusApplied, "2026-06-12"), "", false},
		"a Lead with no date":            {role("x", store.StatusLead, "2026-06-10"), "", false},
		"a close date once it was sent":  {role("x", store.StatusApplied, "2026-06-12", closes("2026-06-20")), "", false},
		"a step on one that was refused": {role("x", store.StatusRejected, "2026-06-12", step("2026-06-20")), "", false},
	} {
		e := entryOf(c.app)
		switch {
		case e.Next == nil && c.what != "":
			t.Errorf("%s wants nothing, want %q", name, c.what)
		case e.Next != nil && (e.Next.What != c.what || e.Next.Late != c.late):
			t.Errorf("%s wants %+v, want %q, late %v", name, *e.Next, c.what, c.late)
		}
	}
}

// A follow-up waits for anything booked, and counts from what the Owner wrote up last.
func TestFollowUpsKnowTheApplicationsEvents(t *testing.T) {
	t.Parallel()
	a := role("x", store.StatusInterviewing, "2026-05-01")
	event := func(at, outcome string) store.ApplicationEvent { return eventOf("Call", at, outcome) }
	if e := entryOf(a); !e.FollowDue(now) || e.Silent(now) != 45 {
		t.Errorf("with no event: due %v, silent %d days", e.FollowDue(now), e.Silent(now))
	}
	if e := entryOf(a, event("2026-06-20T10:00", "")); e.Follow != nil {
		t.Errorf("an interview is booked, and a follow-up is still asked for on %v", e.Follow.Due)
	}
	written := entryOf(a, event("2026-06-10T10:00", "They liked it"))
	if written.Silent(now) != 5 || written.FollowDue(now) || written.Follow == nil || written.Follow.Due.Format("2006-01-02") != "2026-06-24" {
		t.Errorf("after one written up on 10 June: silent %d, %+v", written.Silent(now), written.Follow)
	}
	if e := entryOf(a, takenBack(event("2026-06-10T10:00", "They liked it"))); e.Silent(now) != 45 {
		t.Errorf("one taken back still counts: silent %d", e.Silent(now))
	}
}

func TestAnInterviewGoneQuietIsAlsoWaiting(t *testing.T) {
	t.Parallel()
	quiet := entryOf(role("x", store.StatusInterviewing, "2026-05-01"))
	recent := entryOf(role("x", store.StatusInterviewing, "2026-06-12"))
	if !quiet.On(tracker.PlaceWaiting, now) || !quiet.On(tracker.PlaceTalking, now) || recent.On(tracker.PlaceWaiting, now) || !recent.On(tracker.PlaceTalking, now) {
		t.Error("an interview waits once its follow-up is due, and stays among the interviews")
	}
	if offer := entryOf(role("x", store.StatusOffer, "2026-05-01")); offer.On(tracker.PlaceWaiting, now) {
		t.Error("an offer waits on the Owner, not on them")
	}
}

func TestFilterWordsMatchFromTheStartOfAWordInAnyOrder(t *testing.T) {
	t.Parallel()
	text := "Café Zürich, Platform Engineer"
	for q, want := range map[string]bool{"": true, "zurich cafe": true, "ENGINEER plat": true, "form": false, "cafe, zurich": true, "platform acme": false} {
		if got := tracker.Found(text, tracker.Words(q)); got != want {
			t.Errorf("%q found %v, want %v", q, got, want)
		}
	}
}

func TestSnippetMarksEachWord(t *testing.T) {
	t.Parallel()
	show := func(text, q string) string {
		var out strings.Builder
		for _, p := range tracker.Snippet(text, tracker.Words(q)) {
			if p.Hit {
				out.WriteString("[" + p.Text + "]")
			} else {
				out.WriteString(p.Text)
			}
		}
		return out.String()
	}
	if got := show("Spoke to Zoë about\n  Kafka, and kafka again", "kafka zoe"); got != "Spoke to [Zoë] about [Kafka], and [kafka] again" {
		t.Errorf("got %q", got)
	}
	if got := show("nothing here", "kafka"); got != "" {
		t.Errorf("got %q for a word it does not hold", got)
	}
	long := show(strings.Repeat("before ", 40)+"kafka "+strings.Repeat("after ", 60), "kafka")
	if !strings.HasPrefix(long, "…") || !strings.HasSuffix(long, "…") || !strings.Contains(long, "[kafka]") || len(long) > 160 {
		t.Errorf("a long text shows %q", long)
	}
}

func TestPassagesLeaveOutWhatWasTakenBack(t *testing.T) {
	t.Parallel()
	e := entryOf(role("x", store.StatusApplied, "2026-06-12", contact("Sam Rivera", "sam@example.test")),
		eventOf("Kept call", "2026-06-10T10:00", ""), takenBack(eventOf("Wrong call", "2026-06-10T10:00", "")))
	var all string
	for _, p := range e.Passages("My note") {
		all += p.Text + "\n"
	}
	for _, want := range []string{"My note", "Sam Rivera", "sam@example.test", "Kept call"} {
		if !strings.Contains(all, want) {
			t.Errorf("a search does not read %q", want)
		}
	}
	if strings.Contains(all, "Wrong call") {
		t.Error("a search reads an event that was taken back")
	}
}

func TestAnswers(t *testing.T) {
	t.Parallel()
	pay := func(low, high float64, unit string) func(*store.Application) {
		return func(a *store.Application) { a.PayMin, a.PayMax, a.PayUnit, a.Currency = &low, &high, unit, "AUD" }
	}
	yes := func(what string, a store.Application, ask, want string, fits bool) {
		t.Helper()
		if got := entryOf(a).Answers(ask, want, env, nil); got != fits {
			t.Errorf("%s: %s=%s is %v, want %v", what, ask, want, got, fits)
		}
	}
	low := role("x", store.StatusLead, "2026-06-01", fit(store.FitPoor))
	yes("a low Fit", low, tracker.AskFit, tracker.AnswerWeak, true)
	disliked := role("x", store.StatusLead, "2026-06-01", fit(store.FitStrong), func(a *store.Application) { a.OwnerInterest = store.RatingLow })
	yes("a low Interest", disliked, tracker.AskFit, tracker.AnswerWeak, true)
	yes("neither known", role("x", store.StatusLead, "2026-06-01"), tracker.AskFit, tracker.AnswerWeak, false)
	old, lead := role("x", store.StatusApplied, "2026-05-01"), role("x", store.StatusLead, "2026-06-10", closes("2026-06-20"))
	yes("45 days silent", old, tracker.AskSilent, "45", true)
	yes("45 days silent", old, tracker.AskSilent, "46", false)
	yes("45 days silent", old, tracker.AskSilent, tracker.AnswerDue, true)
	yes("a Lead", lead, tracker.AskStatus, tracker.AnswerActive, true)
	yes("a Lead", lead, tracker.AskStatus, store.StatusApplied, false)
	filtered := role("x", store.StatusDismissed, "2026-06-10", func(a *store.Application) { a.FilterReason = store.FilterExpired })
	yes("a filtered one", filtered, tracker.AskStatus, string(tracker.PlaceFiltered), true)
	yes("a filtered one", filtered, tracker.AskStatus, store.StatusDismissed, false)
	yes("one never assessed", lead, tracker.AskFit, tracker.AnswerNone, true)
	yes("a strong fit", role("x", store.StatusLead, "2026-06-10", fit(store.FitStrong)), tracker.AskFit, string(store.RatingHigh), true)
	yes("closing in 5 days", lead, tracker.AskCloses, tracker.AnswerWeek, true)
	yes("closing in 5 days", lead, tracker.AskCloses, tracker.AnswerGone, false)
	yes("no close date", old, tracker.AskCloses, tracker.AnswerNone, true)
	yes("no close date", old, tracker.AskCloses, tracker.AnswerAhead, false)
	paid := role("x", store.StatusLead, "2026-06-10", pay(130000, 150000, store.PayYear))
	yes("up to $150k", paid, tracker.AskPay, "150", true)
	yes("up to $150k", paid, tracker.AskPay, "180", false)
	yes("up to $150k", paid, tracker.AskPay, tracker.AnswerStated, true)
	yes("no pay", lead, tracker.AskPay, tracker.AnswerNone, true)
	offered := paid
	sum := 185000.0
	offered.OfferPay = &sum
	yes("offered $185k", offered, tracker.AskPay, "180", true)
}

func TestSortEntriesPutsWhatHasNothingLast(t *testing.T) {
	t.Parallel()
	named := func(name string, edit ...func(*store.Application)) store.Application {
		return role(name, store.StatusLead, "2026-06-10", append(edit, func(a *store.Application) { a.Company = name })...)
	}
	sorted := func(col string, down bool, apps ...store.Application) []string {
		entries := tracker.Entries(apps, nil, env)
		tracker.SortEntries(entries, col, down, env, nil)
		return entryNames(entries)
	}
	apps := []store.Application{named("none"), named("later", closes("2026-06-25")), named("soon", closes("2026-06-18"))}
	for down, want := range map[bool][]string{false: {"soon", "later", "none"}, true: {"later", "soon", "none"}} {
		if got := sorted(tracker.ColCloses, down, apps...); !slices.Equal(got, want) {
			t.Errorf("closes, down %v: %v, want %v", down, got, want)
		}
	}
	fits := []store.Application{named("a", fit(store.FitMarginal)), named("b"), named("c", fit(store.FitStrong)), named("d", fit(store.FitGood))}
	if got := sorted(tracker.ColFit, false, fits...); !slices.Equal(got, []string{"c", "d", "a", "b"}) {
		t.Errorf("fit: %v, want the best first", got)
	}
	// Late, then dated, then a follow-up that is due, then the rest.
	mixed := []store.Application{named("rest"), role("due", store.StatusApplied, "2026-05-01"), named("dated", closes("2026-06-20")),
		role("late", store.StatusInterviewing, "2026-06-10", step("2026-06-14"))}
	if got := sorted(tracker.ColNext, false, mixed...); !slices.Equal(got, []string{"late", "dated", "due", "rest"}) {
		t.Errorf("next: %v", got)
	}
}

func TestSameRolePairsOneTitleAtOneEmployer(t *testing.T) {
	t.Parallel()
	titled := func(name, title, company string) store.Application {
		return role(name, store.StatusLead, "2026-06-10", func(a *store.Application) { a.Title, a.Company = title, company })
	}
	got := tracker.SameRole(tracker.Entries([]store.Application{titled("a", "Data Engineer", "Zoë Labs"), titled("b", "data  engineer", "Zoe labs"), titled("c", "Engineer", "Zoe Labs")}, nil, env))
	if len(got) != 2 || filepath.Base(got[filepath.Join(root, "jobs", "SWE", "a")].Folder) != "b" {
		t.Errorf("pairs %v", got)
	}
}

func TestFurthestAndSentDay(t *testing.T) {
	t.Parallel()
	e := entryOf(role("x", store.StatusRejected, "2026-06-10", had(store.StatusInterviewing, "2026-06-05"), had(store.StatusApplied, "2026-06-01")))
	on, _, ok := e.SentDay(now.Location())
	if e.Furthest() != store.StatusInterviewing || !e.Spoke || !ok || on.Format("2006-01-02") != "2026-06-01" {
		t.Errorf("furthest %q, spoke %v, sent %v", e.Furthest(), e.Spoke, on)
	}
}

func TestBriefPay(t *testing.T) {
	t.Parallel()
	n := func(v float64) *float64 { return &v }
	for want, f := range map[string]store.AdFacts{
		"":                       {},
		"$160k to $180k":         {PayMin: n(160000), PayMax: n(180000), PayUnit: store.PayYear, Currency: "AUD"},
		"$150k":                  {PayMin: n(150000), PayMax: n(150000), PayUnit: store.PayYear},
		"$1,000 to $1,150 a day": {PayMin: n(1000), PayMax: n(1150), PayUnit: store.PayDay, Currency: "AUD"},
		"USD 90k to USD 100k":    {PayMin: n(90000), PayMax: n(100000), PayUnit: store.PayYear, Currency: "USD"},
		"$60 an hour":            {PayMin: n(60), PayUnit: store.PayHour, Currency: "AUD"},
	} {
		if got := tracker.BriefPay(f); got != want {
			t.Errorf("BriefPay = %q, want %q", got, want)
		}
	}
	yearly := store.AdFacts{PayMin: n(160000), PayMax: n(182500), PayUnit: store.PayYear, Currency: "AUD"}
	if got, want := tracker.FullPay(yearly), "$160,000 to $182,500 a year"; got != want {
		t.Errorf("FullPay = %q, want %q", got, want)
	}
}
