package tracker

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	// WeekAhead is the last day after today that Today lists in full: day six, so that with
	// today it covers one week.
	WeekAhead = 6
	// lateFor is how many days booked work that was never written up stays on Today.
	lateFor = 14
	// underwayFor is how long after its start an interview is still taken to be going.
	underwayFor = 90 * time.Minute
)

// DatedKind is what falls on a day.
type DatedKind int

const (
	DatedInterview DatedKind = iota + 1
	DatedAssessment
	DatedStep   // any other booked next step or event
	DatedReply  // an offer's answer
	DatedCloses // a Lead or Draft's close date
	DatedExpiry // a Lead's ad reaching the Owner's age limit
)

// Dated is one thing that falls on a day for one Application. Time is its clock time, or ""
// for a whole day. Event is the event it comes from, or nil.
type Dated struct {
	App          store.Application
	Kind         DatedKind
	Day          time.Time
	Time         string
	Title, Place string
	Event        *store.ApplicationEvent
}

// Underway reports an interview that started in the last 90 minutes.
func (d Dated) Underway(now time.Time) bool {
	start, ok := d.start(now)
	return ok && d.Kind == DatedInterview && !now.Before(start) && now.Before(start.Add(underwayFor))
}

// Passed reports that its moment has gone by. A whole day passes at midnight.
func (d Dated) Passed(now time.Time) bool {
	if start, ok := d.start(now); ok {
		return !now.Before(start) && !d.Underway(now)
	}
	return d.Day.Before(store.Today(now))
}

// Until is how long there is to go until its time, and whether that is still ahead.
func (d Dated) Until(now time.Time) (time.Duration, bool) {
	start, ok := d.start(now)
	return start.Sub(now), ok && now.Before(start)
}

func (d Dated) start(now time.Time) (time.Time, bool) {
	if d.Time == "" {
		return time.Time{}, false
	}
	at, err := time.ParseInLocation(store.NextStepDateTimeLayout, d.Day.Format(time.DateOnly)+"T"+d.Time, now.Location())
	return at, err == nil
}

// FollowUp is one Application whose follow-up is due. Since is the day the count runs from.
type FollowUp struct {
	App        store.Application
	Since, Due time.Time
}

// IsDue reports that the day has come.
func (f FollowUp) IsDue(now time.Time) bool { return !f.Due.After(store.Today(now)) }

// FollowUpFor is when to follow up on an Application, or false for one that takes none or has
// something booked. The count runs from the last time either side did something: a Status
// change, a follow-up, or an event the Owner has written up.
func FollowUpFor(a store.Application, events []store.ApplicationEvent, env Env) (FollowUp, bool) {
	if env.FollowUpDays <= 0 || a.Malformed != nil {
		return FollowUp{}, false
	}
	if _, ok := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays); !ok {
		return FollowUp{}, false
	}
	if slices.ContainsFunc(booked(a, events, env.Now), func(d Dated) bool { return !d.Passed(env.Now) }) {
		return FollowUp{}, false
	}
	since, ok := LastContact(a, events, env.Now)
	return FollowUp{App: a, Since: since, Due: since.AddDate(0, 0, env.FollowUpDays)}, ok
}

// LastContact is the last day either side did something.
func LastContact(a store.Application, events []store.ApplicationEvent, now time.Time) (time.Time, bool) {
	since, ok := schedule.FollowUpFrom(a, now.Location())
	for _, e := range events {
		if strings.TrimSpace(e.Outcome) == "" || e.TakenBack() {
			continue
		}
		if on, read := store.LocalDay(e.At, now.Location()); read && !on.After(store.Today(now)) && (!ok || on.After(since)) {
			since, ok = on, true
		}
	}
	return since, ok
}

// Today is everything Today is drawn from.
type Today struct {
	Dated     []Dated             // booked work and closing dates, soonest first, recent late work included
	Missed    []Dated             // Leads and Drafts that closed before they were sent, the latest first
	FollowUps []FollowUp          // the longest overdue first
	Offers    []store.Application // offers with no answer date, or one that is not today
	Ready     []store.Application // Drafts with every file, whose close date is not today or past
	Leads     []store.Application // undecided and still open

	// Ending is the job the Owner accepted. What it left open asks for nothing but to be closed.
	Ending       Ending
	Sent, Unsent []store.Application
}

// Due is how many of the dated things are for today or late: the spine's count.
func (t Today) Due(now time.Time) int {
	today := store.Today(now)
	return len(slices.DeleteFunc(slices.Clone(t.Dated), func(d Dated) bool { return d.Day.After(today) }))
}

// TodayFor works out Today as of env.Now. events holds each Application's events by its folder.
func TodayFor(apps []store.Application, events map[string][]store.ApplicationEvent, env Env) Today {
	t := Today{Ending: EndingFor(apps, env.Now)}
	t.Sent, t.Unsent = t.Ending.Left(apps)
	today := store.Today(env.Now)
	oldest := today.AddDate(0, 0, -lateFor)
	for _, a := range apps {
		if a.Malformed != nil || !schedule.OpenStatus(a.Status) {
			continue
		}
		if t.Ending.Over(a) {
			// An interview still booked stays: they expect the Owner.
			for _, d := range booked(a, events[a.Folder], env.Now) {
				if d.Kind == DatedInterview && !d.Passed(env.Now) {
					t.Dated = append(t.Dated, d)
				}
			}
			continue
		}
		missed, closesToday := false, false
		if d, ok := closing(a, env.Rules); ok {
			closesToday = d.Day.Equal(today)
			if missed = d.Day.Before(today); missed {
				t.Missed = append(t.Missed, d)
			} else {
				t.Dated = append(t.Dated, d)
			}
		}
		for _, d := range booked(a, events[a.Folder], env.Now) {
			if !d.Day.Before(oldest) {
				t.Dated = append(t.Dated, d)
			}
		}
		if f, ok := FollowUpFor(a, events[a.Folder], env); ok && f.IsDue(env.Now) {
			t.FollowUps = append(t.FollowUps, f)
		}
		switch {
		case a.Status == store.StatusOffer:
			if a.NextStep == nil || a.NextStep.Day() != today.Format(time.DateOnly) {
				t.Offers = append(t.Offers, a)
			}
		case missed:
		case a.Status == store.StatusLead:
			t.Leads = append(t.Leads, a)
		case Stage(a) == StageReady && !closesToday:
			t.Ready = append(t.Ready, a)
		}
	}
	sortDated(t.Dated)
	slices.SortStableFunc(t.Missed, func(a, b Dated) int { return cmp.Or(b.Day.Compare(a.Day), byCompany(a.App, b.App)) })
	slices.SortStableFunc(t.FollowUps, func(a, b FollowUp) int { return cmp.Or(a.Due.Compare(b.Due), byCompany(a.App, b.App)) })
	slices.SortStableFunc(t.Offers, func(a, b store.Application) int {
		return cmp.Or(cmp.Compare(offerOrder(a), offerOrder(b)), byCompany(a, b))
	})
	return t
}

// DatedFor is everything that falls on a day for one Application, soonest first, however long
// ago: its booked work that has no outcome, and for one not yet sent its close date. An
// Application that has ended has none.
func DatedFor(a store.Application, events []store.ApplicationEvent, env Env) []Dated {
	if a.Malformed != nil || !schedule.OpenStatus(a.Status) {
		return nil
	}
	out := booked(a, events, env.Now)
	if d, ok := closing(a, env.Rules); ok {
		out = append(out, d)
	}
	sortDated(out)
	return out
}

// closing is the day a Lead or Draft closes, or its ad reaches the Owner's age limit.
func closing(a store.Application, rules store.SearchRules) (Dated, bool) {
	if !a.Unsent() {
		return Dated{}, false
	}
	day, ok := schedule.Deadline(a, rules)
	if !ok {
		return Dated{}, false
	}
	d := Dated{App: a, Kind: DatedExpiry, Day: day, Title: a.Title}
	if a.Closes == day.Format(time.DateOnly) {
		d.Kind = DatedCloses
	}
	return d, true
}

func sortDated(all []Dated) {
	slices.SortStableFunc(all, func(a, b Dated) int {
		return cmp.Or(a.Day.Compare(b.Day), cmp.Compare(clockOrder(a.Time), clockOrder(b.Time)), byCompany(a.App, b.App))
	})
}

// booked is an Application's events with no outcome, then its next step unless an event holds
// the same appointment. An offer's next step is its answer, which no event holds.
func booked(a store.Application, events []store.ApplicationEvent, now time.Time) []Dated {
	var out []Dated
	add := func(d Dated, at string) {
		day, ok := store.LocalDay(at, now.Location())
		if !ok {
			return
		}
		d.App, d.Day, d.Time = a, day, store.NextStep{At: at}.Time()
		out = append(out, d)
	}
	for i := range events {
		e := &events[i]
		if strings.TrimSpace(e.Outcome) != "" {
			continue
		}
		d := Dated{Kind: DatedStep, Title: e.Title, Place: e.Place, Event: e}
		switch e.Kind {
		case "interview":
			d.Kind = DatedInterview
		case "assessment":
			d.Kind = DatedAssessment
		}
		add(d, e.At)
		if e.Deadline != e.At {
			d.Place = ""
			if d.Kind == DatedInterview {
				d.Kind, d.Title = DatedStep, "Due for "+e.Title
			}
			add(d, e.Deadline)
		}
	}
	step := a.NextStep
	if step == nil || a.Status != store.StatusOffer && slices.ContainsFunc(out, func(d Dated) bool {
		return d.Day.Format(time.DateOnly) == step.Day() && (d.Time == step.Time() || step.Time() == "")
	}) {
		return out
	}
	d := Dated{Kind: DatedStep, Title: step.What}
	switch {
	case a.Status == store.StatusOffer:
		d.Kind = DatedReply
	case a.Status == store.StatusInterviewing && step.Time() != "":
		d.Kind = DatedInterview
	}
	add(d, step.At)
	return out
}

// clockOrder puts a whole day after the day's timed work.
func clockOrder(clock string) string { return cmp.Or(clock, "99:99") }

// offerOrder puts an offer with no answer date last.
func offerOrder(a store.Application) string {
	if a.NextStep == nil {
		return "9"
	}
	return a.NextStep.At
}

func byCompany(a, b store.Application) int {
	return cmp.Or(strings.Compare(strings.ToLower(a.CompanyLabel()), strings.ToLower(b.CompanyLabel())), strings.Compare(a.Folder, b.Folder))
}
