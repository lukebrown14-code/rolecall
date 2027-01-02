package screens

import (
	"errors"
	"path/filepath"
	"slices"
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
	wordBriefing    = "Briefing"
	wordPay         = "Pay"
	wordFit         = "Fit"
	wordInterest    = "Interest"
	wordResume      = "Resume"
	wordUnwritten   = "Not written"
	wordAllTracks   = "All Tracks"
)

// day is a date as the list words it, "16 Dec" or "5 Jan 2027", or as written when it
// cannot be read.
func day(date string, now time.Time) string {
	t, _, ok := schedule.DaysFrom(date, now)
	if !ok {
		return date
	}
	return tracker.ShortDate(t, now)
}

// queuePay keeps the annual equivalent only when it adds a conversion.
func queuePay(f store.AdFacts, ws workspaceFacts) string {
	if f.PayUnit == store.PayYear && (f.Currency == "AUD" || f.Currency == "") {
		return tracker.FullPay(f)
	}
	pay, _ := tracker.PayText(f, ws.payFX)
	return pay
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
