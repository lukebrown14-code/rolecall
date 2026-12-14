package ui

import (
	"image/color"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The date rules are app's; these are their names here, and the TUI's urgent mark.
const (
	monthYearAfter = app.MonthYearAfter
	urgentDays     = app.UrgentDays // "closes in 2d ▲" turns danger at or below this
	urgentMark     = glyphUrgent
)

// ago renders a date relative to today (app.Ago).
func ago(date string, now time.Time) (string, int) { return app.Ago(date, now) }

// span is a distance in days as the list words it (app.Span).
func span(n int) string { return app.Span(n) }

// followUpLate reports a Follow-up due flag drawn bold: the flag is always ⚑, and its
// weight, not another glyph, says it is long overdue.
func followUpLate(past int) bool { return app.FollowUpLate(past) }

// followUpWords is a Follow-up due as the detail and preview word it: "due · no change in
// 9mo", or "due · followed up 3w ago" once a recorded follow-up is what it counts from. The
// span is followUpQuiet, the row's "⚑ 9mo", so the two never disagree.
func (m model) followUpWords(a store.Application) string {
	if schedule.FollowedUpLater(a, m.now().Location()) {
		return "due · followed up " + m.followUpQuiet(a) + " ago"
	}
	return "due · no change in " + m.followUpQuiet(a)
}

// shortDate is "3 Sep", with the year when it is not this year's.
func shortDate(t, now time.Time) string { return app.ShortDate(t, now) }

// closeState is how pressing an Application's close date is.
type closeState = app.Urgency

const (
	closeNone   = app.UrgencyNone   // no close date
	closeLater  = app.UrgencyLater  // more than soonDays away
	closeSoon   = app.UrgencySoon   // within soonDays: amber, with the word (soon)
	closeUrgent = app.UrgencyUrgent // within urgentDays: danger, with ▲
	closePast   = app.UrgencyPast   // passed: struck through and muted
)

// closeInfo is a close date in words, with its urgency (app.CloseDate), an urgent one
// marked ▲.
func closeInfo(closes string, now time.Time) (string, closeState) {
	text, state := app.CloseDate(closes, now)
	if state == closeUrgent {
		text += " " + urgentMark
	}
	return text, state
}

// closeStyle draws a close date by its urgency, starting from st (the row's own style,
// so a selected row keeps its fill) and base, the colour of an unhurried date. Weight
// carries the urgency as well as colour, so it reads under NO_COLOR and on the selection
// bar: a date within a week is bold and says (soon), one within two days bold with ▲. The
// words and the glyph carry the urgency alone, so it survives NO_COLOR and colour blindness.
func (p pal) CloseStyle(s closeState, st func(color.Color) lipgloss.Style, base color.Color) lipgloss.Style {
	switch s {
	case closeUrgent:
		return st(p.Bad).Bold(true)
	case closeSoon:
		return st(p.Warn).Bold(true)
	case closePast:
		return st(p.Dim).Strikethrough(true)
	}
	return st(base)
}
