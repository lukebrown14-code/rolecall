package screens

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// recordFact is one dated line under the record's timing.
type recordFact struct {
	Label, Value string
}

// timing is the date that matters most now, then the rest.
type timing struct {
	Heading, Date, When, Applied string
	Summary, Guidance            string
	Facts                        []recordFact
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
// blocks of templates/application.html, which draw from App.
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
	FollowUpError        string
	Detail               *detailView // the tabs and the rest of the rail (application_detail.go)
	HideFocus            bool        // Pipeline already opens the record separately
}

// record is the pane for one Application.
func (a *app) record(r store.Application, env tracker.Env) recordView {
	if r.Malformed != nil {
		b := a.unreadable(r)
		// The store's reason names the rule the line broke, never the file's text: the
		// reader builds its reasons from constants and key names alone (ADR-0005).
		b.Reason = unreadableReason(r.Malformed)
		return recordView{ID: a.id(r.Folder), Broken: b}
	}
	v := recordView{App: &r, ID: a.id(r.Folder), Status: r.Status, Track: tracker.TrackLabel(r.Track),
		Company: r.Company, Title: r.Title, Ad: webAddress(r.URL), Timing: timingOf(r, env)}
	if r.Filtered() {
		v.Note = "Filtered · " + tracker.FilterReasonLabel(r.FilterReason)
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
func timingOf(a store.Application, env tracker.Env) timing {
	var t timing
	main := func(heading, date string) {
		t.Heading, t.Date, t.When = heading, day(date, env.Now), relative(date, env.Now)
	}
	fact := func(label, date string) {
		if date != "" {
			t.Facts = append(t.Facts, recordFact{Label: label, Value: day(date, env.Now)})
		}
	}
	changed := tracker.EntryAt(schedule.LastChange(a))
	applied := tracker.EntryAt(schedule.AppliedDate(a))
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
		if tracker.Expired(a, env.Rules, env.Now) {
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
		if a.Status == store.StatusDraft {
			t.Summary, t.Guidance = packetSummary(a)
		}
		stepLine()
	case a.Status == store.StatusDismissed:
		main(store.StatusDismissed, changed)
		if a.Filtered() {
			t.Heading = string(tracker.ViewFiltered)
		}
		fact("Closes", a.Closes)
	case schedule.FollowUpDue(a, env.Now, env.FollowUpDays):
		on, _ := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays)
		main(followUpDue, on.Format(time.DateOnly))
		who := "the hiring team"
		if len(a.Contacts) > 0 && a.Contacts[0].Name != "" {
			who = a.Contacts[0].Name
		}
		t.Summary = "Follow up with " + who
		t.Guidance = "Record the follow-up after you’ve made contact."
	case step != nil && schedule.OpenStatus(a.Status):
		main(stepName(a.Status), step.Day())
		t.Day = step.Day()
		t.Date = join([]string{t.Date, step.Time()})
		t.Summary = step.What
	default:
		main(a.Status, changed)
		t.Summary = "No next step booked."
		if store.ClosedStatus(a.Status) {
			t.Summary = "Closed · " + closeReason(a)
		}
		if on, ok := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays); ok {
			fact(followUpDue, on.Format(time.DateOnly))
		}
	}
	// Keep past steps and appointments from closed records legible in the timing facts.
	if past, closed := struckStep(a, env); past != nil {
		label := stepName(a.Status)
		value := join([]string{day(past.Day(), env.Now), past.Time(), past.What})
		if closed {
			value += " · closed"
		} else {
			label = "Past " + strings.ToLower(label)
		}
		t.Facts = append(t.Facts, recordFact{Label: label, Value: value})
	}
	// The Applied date shows only while the Application is Applied or later: one moved back
	// to Draft (or dismissed) was not sent (D2).
	if store.SentStatus(a.Status) {
		if t.Heading == followUpDue && applied != "" {
			t.Applied = day(applied, env.Now)
		} else {
			fact("Applied", applied)
		}
	}
	fact("Followed up", a.FollowedUp)
	fact("Posted", a.Posted)
	return t
}

// Attachments can cover a document without a current build. Only Stage confers Ready.
func packetSummary(r store.Application) (string, string) {
	coverage := tracker.CoverageOf(r)
	switch {
	case tracker.Stage(r) == string(tracker.ViewReady):
		built := "Resume built."
		if coverage.Need() > 1 {
			built = "Resume and cover letter built."
		}
		return "Packet ready", built + " Submit outside Rolecall."
	case coverage.Have == coverage.Need():
		return "Files available", "Check the files before sending. Submit outside Rolecall."
	default:
		return adWord(missingNames(coverage)) + " needed", "Attach or build the missing files before recording an application."
	}
}
