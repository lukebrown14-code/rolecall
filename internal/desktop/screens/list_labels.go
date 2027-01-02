package screens

import (
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

const (
	labelReady      = "Ready"
	labelClosed     = string(tracker.PlaceClosed)
	labelFiltered   = string(tracker.PlaceFiltered)
	labelInterview  = tracker.StageInterview
	labelAssessment = "Assessment"
	labelChase      = "Follow up"
	wordToday       = "Today"
	wordTomorrow    = "Tomorrow"
	wordStatus      = "Status"
	wordPay         = "Pay"
	wordResume      = "Resume"
	wordUnwritten   = "Not written"
	wordAllTracks   = "All Tracks"
)

// The words on a queue row. Which dates matter, and when, are internal/tracker's and
// internal/schedule's to say.

// none is what a row's date column shows when there is nothing to say.
const none = "–"

// row words one Application on Leads or Search all.
func (a *app) row(r store.Application, spec *listSpec, env tracker.Env, ws workspaceFacts) queueRow {
	if r.Malformed != nil {
		file, line := a.unreadableAt(r)
		title := file
		if line > 0 {
			title += " · line " + strconv.Itoa(line)
		}
		return queueRow{Company: a.id(r.Folder), Title: title, Tag: "Can’t read"}
	}
	row := queueRow{Company: r.CompanyLabel(), Title: r.Title, Tag: r.Status}
	place := tracker.PlaceOf(r)
	if spec != searchList {
		row.Tag = fit(r.Fit)
		row.Note, row.Detail = a.leadNote(r, place, env, ws), closing(r, env)
		return row
	}
	row.Note = people(r)
	switch {
	case place.Unsent():
		row.Detail = closing(r, env)
	case store.SentStatus(r.Status):
		row.Detail = sentDetail(r, env)
	}
	return row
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
	return tracker.ShortDate(t, now)
}

// closing is a Lead or Draft's close date, "expired 3 Sep" once it has passed.
func closing(a store.Application, env tracker.Env) string {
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
		return tracker.StatedPay(f)
	}
	pay, _ := tracker.PayText(f, ws.payFX)
	return pay
}

// leadNote is a Lead row's second line: what the ad says of the terms and pay, its age,
// and for a Dismissed one when or why it went.
func (a *app) leadNote(r store.Application, place tracker.Place, env tracker.Env, ws workspaceFacts) string {
	var parts []string
	switch place {
	case tracker.PlaceFiltered:
		parts = append(parts, "Filtered", tracker.FilterReasonLabel(r.FilterReason))
	case tracker.PlaceDismissed:
		if at := tracker.EntryAt(schedule.LastChange(r)); at != "" {
			parts = append(parts, "Dismissed "+day(at, env.Now))
		}
	}
	parts = append(parts, r.EmploymentType)
	if pay := queuePay(r.AdFacts, ws); pay != "" {
		parts = append(parts, pay)
	}
	if place == tracker.PlaceLeads {
		if age := tracker.PostedAge(r, env.Now); age != "" {
			parts = append(parts, "posted "+age+" ago")
		}
		parts = append(parts, tracker.AgeWarning(r, env.Rules, env.Now))
	}
	return join(parts)
}

// join is the parts that say something, with the design's separator.
func join(parts []string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " · ")
}

// missingNames lists the Documents a Draft has no file to send for.
func missingNames(c tracker.Coverage) string {
	var missing []string
	for _, d := range c.Documents {
		if !d.Covered() {
			missing = append(missing, documentNames[d.Document])
		}
	}
	return strings.Join(missing, " and ")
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

// sentDetail is a sent row's date column: that a follow-up is due, else the next step
// still to come.
func sentDetail(a store.Application, env tracker.Env) string {
	if schedule.FollowUpDue(a, env.Now, env.FollowUpDays) {
		return tracker.WhatFollow
	}
	if step := upcomingStep(a, env); step != nil {
		return join([]string{day(step.Day(), env.Now), step.Time(), step.What})
	}
	return none
}

// upcomingStep is the next step booked for today or later, or nil.
func upcomingStep(a store.Application, env tracker.Env) *store.NextStep {
	if !schedule.NextStepBooked(a, env.Now) {
		return nil
	}
	return a.NextStep
}

// nextStepName is what a booked next step is called when its Status gives it no other name.
const nextStepName = "Next step"

// stepName is what a booked next step is, by the Status it is booked at.
func stepName(status string) string {
	if store.ClosedStatus(status) {
		return "Appointment"
	}
	switch status {
	case store.StatusInterviewing:
		return labelInterview
	case store.StatusOffer:
		return "Decision"
	}
	return nextStepName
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
