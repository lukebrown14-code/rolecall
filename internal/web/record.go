package web

import (
	"net/url"
	"strconv"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// recordFact is one dated line under the record's timing. Struck draws the value through:
// a next step whose day has passed, or one on a record that is closed (D16).
type recordFact struct {
	Label, Value string
	Struck       bool
}

// timing is the date that matters most now, then the rest.
type timing struct {
	Heading, Date, When string
	Facts               []recordFact
	// Day is Date as YYYY-MM-DD when it is a deadline or a booked step, whose day can be
	// opened, else "".
	Day string
}

// paneNotice says that the chosen Application left the list, and where it is now.
type paneNotice struct {
	Text  string
	Where *link
}

// recordView is the record pane: what it shows of the chosen Application, or why it shows
// none. The reading tabs and the side rail plug into the "record-main" and "record-rail"
// blocks of templates/record.html, which draw from App.
type recordView struct {
	URL    string      // the address of what the page shows, for the location bar
	Notice *paneNotice // why the pane changed under the Owner
	Empty  *emptyState
	// Broken is set instead of the rest for a meta.yml that cannot be read.
	Broken *errorState

	App                  *store.Application
	ID                   string
	Status, Track        string
	Company, Title, Note string
	Ad                   string // the job ad's address, when it is a web one
	Timing               timing
	Detail               *detailView // the tabs and the rest of the rail (detail.go)
}

// record is the pane for one Application.
func (a *app) record(r store.Application, env core.Env) recordView {
	if r.Malformed != nil {
		b := a.unreadable(r)
		// The store's reason names the rule the line broke, never the file's text: the
		// reader builds its reasons from constants and key names alone (ADR-0005).
		b.Reason = unreadableReason(r.Malformed)
		return recordView{ID: a.id(r.Folder), Broken: b}
	}
	v := recordView{App: &r, ID: a.id(r.Folder), Status: r.Status, Track: core.TrackLabel(r.Track),
		Company: r.CompanyLabel(), Title: r.Title, Ad: webAddress(r.URL), Timing: timingOf(r, env)}
	if r.Filtered() {
		v.Note = "Filtered · " + core.FilterReasonLabel(r.FilterReason)
	}
	return v
}

// webAddress is s when it is an http or https address, else "": meta.yml's url is text
// from an ad, and only a web link is one to follow.
func webAddress(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return s
}

// relative is how far from today a date is, "Tomorrow", "In 2 days", "3 days ago", or "".
func relative(date string, now time.Time) string {
	_, days, ok := schedule.DaysFrom(date, now)
	switch {
	case !ok:
		return ""
	case days == 0:
		return "Today"
	case days == 1:
		return "Tomorrow"
	case days == -1:
		return "Yesterday"
	case days > 0:
		return "In " + strconv.Itoa(days) + " days"
	}
	return strconv.Itoa(-days) + " days ago"
}

// timingOf picks the record's main date and lists the others it has.
func timingOf(a store.Application, env core.Env) timing {
	var t timing
	main := func(heading, date string) {
		t.Heading, t.Date, t.When = heading, day(date, env.Now), relative(date, env.Now)
	}
	fact := func(label, date string) {
		if date != "" {
			t.Facts = append(t.Facts, recordFact{Label: label, Value: day(date, env.Now)})
		}
	}
	changed := core.EntryAt(schedule.LastChange(a))
	applied := core.EntryAt(schedule.AppliedDate(a))
	step := upcomingStep(a, env)
	if a.Status == store.StatusDismissed {
		step = nil // nothing is booked for a role that is not pursued
	}
	stepLine := func() {
		if step != nil {
			t.Facts = append(t.Facts, recordFact{Label: stepName(a.Status),
				Value: join([]string{day(step.Day(), env.Now), step.Time(), step.What})})
		}
	}
	switch {
	case a.Unsent():
		heading := "Closing date"
		if core.Expired(a, env.Rules, env.Now) {
			heading = "Deadline passed"
		}
		if deadline, ok := schedule.Deadline(a, env.Rules); ok {
			date := deadline.Format(time.DateOnly)
			if closes := a.Closes; closes == "" || day(closes, env.Now) != day(date, env.Now) {
				if heading == "Closing date" {
					heading = "Ad expires"
				}
				fact("Closes", closes)
			}
			main(heading, date)
			t.Day = date
		} else {
			t.Heading, t.Date = heading, "None recorded"
			if a.ClosesUnclear {
				t.Date = "Unclear"
			}
		}
		stepLine()
	case a.Status == store.StatusDismissed:
		main(store.StatusDismissed, changed)
		if a.Filtered() {
			t.Heading = string(core.ViewFiltered)
		}
		fact("Closes", a.Closes)
	case schedule.FollowUpDue(a, env.Now, env.FollowUpDays):
		on, _ := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays)
		main(followUpDue, on.Format(time.DateOnly))
	case step != nil && schedule.OpenStatus(a.Status):
		main(stepName(a.Status), step.Day())
		t.Day = step.Day()
		t.Date = join([]string{t.Date, step.Time()})
		if step.What != "" {
			t.Facts = append(t.Facts, recordFact{Label: "For", Value: step.What})
		}
	default:
		main(a.Status, changed)
		if on, ok := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays); ok {
			fact(followUpDue, on.Format(time.DateOnly))
		}
	}
	// A step that has passed, or one a closed record still carries, stays in view struck
	// through rather than silently going (D16).
	if past, closed := struckStep(a, env); past != nil {
		value := join([]string{day(past.Day(), env.Now), past.Time(), past.What})
		if closed {
			value += " · closed"
		} else {
			value = "was " + value
		}
		t.Facts = append(t.Facts, recordFact{Label: stepName(a.Status), Value: value, Struck: true})
	}
	// The Applied date shows only while the Application is Applied or later: one moved back
	// to Draft (or dismissed) was not sent (D2).
	if sentStatus(a.Status) {
		fact("Applied", applied)
	}
	fact("Followed up", a.FollowedUp)
	fact("Posted", a.Posted)
	return t
}
