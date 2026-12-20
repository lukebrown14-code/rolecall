package web

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	labelReady     = "Ready"
	labelClosed    = "Closed"
	labelFiltered  = "Filtered"
	labelInterview = "Interview"
)

// The words on a queue row. Which dates matter, and when, are internal/app's and
// internal/schedule's to say.

// none is what a row's date column shows when there is nothing to say.
const none = "–"

// row words one entry of a list, by the view its Application is in: Search all and Today
// hold several kinds.
func (a *app) row(e entry, spec *listSpec, v viewChoice, env core.Env, ws workspaceFacts) queueRow {
	r := e.app
	if r.Malformed != nil {
		file, line := a.unreadableAt(r)
		title := file
		if line > 0 {
			title += " · line " + strconv.Itoa(line)
		}
		return queueRow{Company: a.id(r.Folder), Title: title, Tag: unreadableStage}
	}
	row := queueRow{Company: r.CompanyLabel(), Title: r.Title, Tag: r.Status}
	if spec == pipelineList {
		fields := core.FieldsForPipeline(r)
		row.Tag = core.Stage(r)
		row.Track = core.TrackLabel(r.Track)
		row.Fit = r.Fit
		if fields.Interest != "Unassessed" {
			row.Interest = fields.Interest
		}
		row.Salary = queuePay(r.AdFacts, ws)
		row.Arrangement, row.Deadline, row.Source = fields.Arrangement, day(fields.Deadline, env.Now), fields.Source
		row.Task, row.When = pipelineTask(r, row.Tag, env)
		return row
	}
	if e.today != nil {
		row.Task = task(*e.today, env)
		return row
	}
	screen, view := core.Location(r)
	switch spec {
	case submittedList:
		if core.CarriesCloseReason(r.Status) {
			row.Note = core.CloseReasonLabel(r.CloseReason)
			row.Detail = day(core.EntryAt(schedule.LastChange(r)), env.Now)
		} else {
			row.Note = people(r)
			row.Detail = pipelineDetail(r, env)
			if row.Detail == none {
				row.Detail = day(core.EntryAt(schedule.AppliedDate(r)), env.Now)
			}
		}
	case searchList:
		row.Note = people(r)
		if core.BeforeApplied(view) {
			row.Detail = closing(r, env)
		} else if screen == core.Pipeline {
			row.Detail = pipelineDetail(r, env)
		}
	case draftsList, todayList:
		c := core.CoverageOf(r)
		row.Meter = &meter{Done: c.Have, Total: c.Need(), Label: strconv.Itoa(c.Have) + " of " + plural(c.Need(), "file", "files") + " available"}
		row.Note, row.Detail = missingDocuments(c), closing(r, env)
		if r.Documents == store.DocsReady {
			row.Note = labelReady
		}
		if v.view == core.ViewDeadlines {
			row.Note = r.Status + " · " + row.Note
			if d, ok := schedule.Deadline(r, env.Rules); ok {
				row.Detail = day(d.Format(time.DateOnly), env.Now)
				if core.Expired(r, env.Rules, env.Now) {
					row.Detail = "expired " + row.Detail
				}
			}
		}
	default:
		row.Tag = fit(r.Fit)
		row.Note, row.Detail = a.leadNote(r, view, env, ws), closing(r, env)
	}
	return row
}

func pipelineTask(r store.Application, stage string, env core.Env) (action, when string) {
	if schedule.FollowUpDue(r, env.Now, env.FollowUpDays) {
		action = "Follow up"
		if len(r.Contacts) != 0 && r.Contacts[0].Name != "" {
			action += " with " + r.Contacts[0].Name
		}
		return action, "Due now"
	}
	if step := upcomingStep(r, env); step != nil {
		action = step.What
		if action == "" {
			action = stepName(r.Status)
		}
		return action, join([]string{day(step.Day(), env.Now), step.Time()})
	}
	switch stage {
	case store.StatusLead, store.StatusShortlisted:
		action = "Review opportunity"
	case string(core.ViewPreparing):
		action = missingDocuments(core.CoverageOf(r))
	case labelReady:
		action = "Record submission"
	case labelInterview:
		action = "Prepare for interview"
	case store.StatusOffer:
		action = "Review offer"
	case labelClosed:
		return join([]string{r.Status, core.CloseReasonLabel(r.CloseReason)}), day(core.EntryAt(schedule.LastChange(r)), env.Now)
	}
	if r.Unsent() && schedule.OpenStatus(r.Status) {
		switch {
		case r.Closes != "" && schedule.ClosesPassed(r, env.Now):
			when = "Closed " + day(r.Closes, env.Now)
		case r.Closes != "":
			when = "Closes " + day(r.Closes, env.Now)
		case r.ClosesUnclear:
			when = "Deadline unclear"
		default:
			when = "No deadline"
		}
	}
	return action, when
}

// fit is a Fit as a row shows it.
func fit(f string) string {
	if f == "" {
		return "—"
	}
	return f + " fit"
}

// day is a date as the list words it, "16 Dec" or "5 Jan 2027", or as written when it
// cannot be read.
func day(date string, now time.Time) string {
	t, _, ok := schedule.DaysFrom(date, now)
	if !ok {
		return date
	}
	return core.ShortDate(t, now)
}

// closing is a Lead or Draft's close date, "expired 3 Sep" once it has passed.
func closing(a store.Application, env core.Env) string {
	switch {
	case a.Closes == "" && a.ClosesUnclear:
		return "date unclear"
	case a.Closes == "":
		return none
	case schedule.ClosesPassed(a, env.Now):
		return "expired " + day(a.Closes, env.Now)
	}
	return day(a.Closes, env.Now)
}

// queuePay keeps the annual equivalent only when it adds a conversion.
func queuePay(f store.AdFacts, ws workspaceFacts) string {
	if f.PayUnit == store.PayYear && (f.Currency == "AUD" || f.Currency == "") {
		return core.StatedPay(f)
	}
	pay, _ := core.PayText(f, ws.payFX)
	return pay
}

// leadNote is a Lead row's second line: what the ad says of the terms and pay, its age,
// and for a Dismissed one when or why it went.
func (a *app) leadNote(r store.Application, view core.View, env core.Env, ws workspaceFacts) string {
	var parts []string
	switch view {
	case core.ViewFiltered:
		parts = append(parts, "Filtered", core.FilterReasonLabel(r.FilterReason))
	case core.ViewDismissed:
		if at := core.EntryAt(schedule.LastChange(r)); at != "" {
			parts = append(parts, "Dismissed "+day(at, env.Now))
		}
	}
	parts = append(parts, r.EmploymentType)
	if pay := queuePay(r.AdFacts, ws); pay != "" {
		parts = append(parts, pay)
	}
	if view == core.ViewLeads {
		if age := core.PostedAge(r, env.Now); age != "" {
			parts = append(parts, "posted "+age+" ago")
		}
		parts = append(parts, core.AgeWarning(r, env.Rules, env.Now))
	}
	return join(parts)
}

// join is the parts that say something, with the design's separator.
func join(parts []string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

// missingNames lists the Documents a Draft has no file to send for.
func missingNames(c core.Coverage) string {
	var missing []string
	for _, d := range c.Documents {
		if !d.Covered() {
			missing = append(missing, documentNames[d.Document])
		}
	}
	return strings.Join(missing, " and ")
}

func missingDocuments(c core.Coverage) string {
	missing := missingNames(c)
	if missing == "" {
		return "All files available"
	}
	return "Attach " + missing
}

var documentNames = map[string]string{store.AttachedResume: "resume", store.AttachedCoverLetter: "cover letter"}

// people is the names of the Application's contacts, or their addresses without one.
func people(a store.Application) string {
	var names []string
	for _, c := range a.Contacts {
		if c.Name != "" {
			names = append(names, c.Name)
		} else {
			names = append(names, c.Reach())
		}
	}
	return join(names)
}

// pipelineDetail is a sent row's date column: that a follow-up is due, else the next step
// still to come.
func pipelineDetail(a store.Application, env core.Env) string {
	if schedule.FollowUpDue(a, env.Now, env.FollowUpDays) {
		return followUpDue
	}
	if step := upcomingStep(a, env); step != nil {
		return join([]string{day(step.Day(), env.Now), step.Time(), step.What})
	}
	return none
}

// upcomingStep is the next step booked for today or later, or nil.
func upcomingStep(a store.Application, env core.Env) *store.NextStep {
	if !schedule.NextStepBooked(a, env.Now) {
		return nil
	}
	return a.NextStep
}

// struckStep is the next step to show struck through: one whose day has passed on a record
// still open, or the step of a closed record (Rejected or Withdrawn), which meta.yml keeps
// though the appointment no longer holds. nil when the step is already the record's main
// date, or the record is Dismissed: nothing is booked for a role that is not pursued.
func struckStep(a store.Application, env core.Env) (step *store.NextStep, closed bool) {
	if a.NextStep == nil || a.Status == store.StatusDismissed {
		return nil, false
	}
	if !schedule.OpenStatus(a.Status) {
		return a.NextStep, true
	}
	if _, days, ok := schedule.DaysFrom(a.NextStep.Day(), env.Now); ok && days < 0 {
		return a.NextStep, false
	}
	return nil, false
}

// nextStepName is what a booked next step is called when its Status gives it no other name.
const nextStepName = "Next step"

// stepName is what a booked next step is, by the Status it is booked at.
func stepName(status string) string {
	switch status {
	case store.StatusInterviewing:
		return labelInterview
	case store.StatusOffer:
		return "Decision"
	case store.StatusRejected, store.StatusWithdrawn:
		return "Appointment"
	}
	return nextStepName
}

// task is what a Today row asks for.
func task(item core.TodayItem, env core.Env) string {
	a := item.App
	date := core.ShortDate(item.Day, env.Now)
	switch item.Kind {
	case core.TodayFollowUp:
		return "Follow-up · " + date
	case core.TodayStep:
		name := stepName(a.Status)
		what := ""
		if name == nextStepName {
			what = a.NextStep.What
		}
		return join([]string{name, date, a.NextStep.Time(), what})
	}
	// A deadline is the ad's close date, or the day a Lead's ad passes its age limit.
	closes := a.Closes != "" && day(a.Closes, env.Now) == date
	switch {
	case item.Kind == core.TodayClosing && closes:
		return "Closes " + date
	case item.Kind == core.TodayClosing:
		return "Ad expires " + date
	case closes:
		return "Closed " + date
	}
	return "Past the age limit " + date
}

// unreadableAt is the file a malformed Application failed on, from the Workspace folder,
// and the line, 0 when unknown. The file's text is never shown; unreadableReason gives the
// rule the line broke (ADR-0005).
func (a *app) unreadableAt(r store.Application) (string, int) {
	path, line := r.Folder, 0
	var parse *store.ParseError
	if errors.As(r.Malformed, &parse) {
		path, line = parse.Path, parse.Line
	}
	if rel, err := filepath.Rel(a.workspace.Root(), path); err == nil {
		path = filepath.ToSlash(rel)
	}
	return path, line
}

// unreadableReason is the store's reason for a meta.yml it could not read: the rule the
// failing line broke, such as "unknown Status". It is built from the reader's constants
// and key names, never a line of the file, so it is safe to show (ADR-0005). "" for an
// error that is not a parse failure, whose text is withheld.
func unreadableReason(err error) string {
	var parse *store.ParseError
	if errors.As(err, &parse) && parse.Reason != nil {
		return parse.Reason.Error()
	}
	return ""
}

// sentStatus reports a Status past Draft: the Application was sent, so its Applied date is
// a fact of the record. Lead, Draft and Dismissed are unsent.
func sentStatus(status string) bool {
	switch status {
	case store.StatusApplied, store.StatusInterviewing, store.StatusOffer, store.StatusAccepted,
		store.StatusRejected, store.StatusWithdrawn:
		return true
	}
	return false
}
