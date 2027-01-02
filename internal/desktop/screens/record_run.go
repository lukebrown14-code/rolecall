package screens

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The timeline of a record: what happened, today, and what is booked. The space between two stops
// follows the days between them, so that a long wait looks long.

// recordStop is one stop.
type recordStop struct {
	Label, On, Title string
	Gap              string // the days to the next stop, when there are many
	Class            string
	Now              bool
	day              time.Time
	clock            string
	future           bool
}

// gapShown is the fewest days between two stops that are written on the line.
const gapShown = 7

// runSteps are the widths a gap can have: the page's rules allow no inline style, so each is a
// class in record.css.
var runSteps = []int{1, 2, 3, 5, 8, 12, 18, 26, 40}

func runStep(days int) string {
	step := runSteps[len(runSteps)-1]
	for _, s := range runSteps {
		if days <= s {
			step = s
			break
		}
	}
	return "g" + strconv.Itoa(step)
}

func (d recordDrawing) run() (stops []recordStop, ended bool, began string) {
	now, today := d.env.Now, d.today()
	log := schedule.EffectiveLog(d.r)
	var talked []time.Time
	for _, e := range log {
		on, ok := store.LocalDay(e.At, now.Location())
		if !ok {
			continue
		}
		stop := recordStop{Label: e.Status, Class: "past " + stageClass(e.Status), day: on}
		if e.Approx {
			stop.On = "about "
		}
		if e.Status == store.StatusInterviewing {
			talked = append(talked, on)
		}
		stops = append(stops, stop)
	}
	if len(stops) > 0 {
		// One sent before it was saved here began the day it was sent.
		first := slices.MinFunc(stops, func(a, b recordStop) int { return a.day.Compare(b.day) })
		began = "It began " + withDay(first.day, now) + ", as " + article(first.Label) + ". Scroll the timeline back to see it."
	}
	if on, ok := store.LocalDay(d.r.FollowedUp, now.Location()); ok {
		stops = append(stops, recordStop{Label: "Followed up", Class: "past note", day: on})
	}
	for _, e := range d.events {
		on, ok := store.LocalDay(cmp.Or(e.At, e.Deadline), now.Location())
		done := strings.TrimSpace(e.Outcome) != ""
		if !ok || (!done && !d.gone(e.ID)) {
			continue
		}
		label := labelInterview
		switch e.Kind {
		case eventAssessment:
			label = labelAssessment
		case eventOther:
			label = e.Title
		}
		// The day the talking started is already a stop.
		if e.Kind == eventInterview && slices.ContainsFunc(talked, on.Equal) {
			continue
		}
		stops = append(stops, recordStop{Label: label, Title: e.Title, Class: "past talk", day: on})
	}
	byDay := func(a, b recordStop) int { return cmp.Or(a.day.Compare(b.day), strings.Compare(a.clock, b.clock)) }
	slices.SortStableFunc(stops, byDay)
	ended = store.ClosedStatus(d.r.Status) || d.r.Status == store.StatusDismissed
	if !ended {
		stops = append(stops, recordStop{Label: wordToday, Class: "now", Now: true, day: today})
		var ahead []recordStop
		for _, i := range d.dated {
			if !i.Passed(now) {
				ahead = append(ahead, recordStop{Label: upperFirst(stopWord(i)), Title: i.Title, day: i.Day, clock: i.Time, future: true})
			}
		}
		if on, due, ok := d.followUp(); ok && !due {
			ahead = append(ahead, recordStop{Label: labelChase, day: on, future: true})
		}
		slices.SortStableFunc(ahead, byDay)
		stops = append(stops, ahead...)
	}
	for i := range stops {
		s := &stops[i]
		s.On += tracker.ShortDate(s.day, now)
		if s.clock != "" {
			s.On += ", " + s.clock
		}
		if s.future {
			s.Class = "future"
		}
		if i == len(stops)-1 {
			s.Class += " last"
			break
		}
		next := stops[i+1]
		days := max(0, schedule.DaysBetween(s.day, next.day))
		s.Class += " " + runStep(days)
		if next.future {
			s.Class += " to-future"
		}
		if days >= gapShown {
			s.Gap = plural(days, "day", "days")
		}
	}
	return stops, ended, began
}

// gone reports that an event's time has passed with nothing recorded.
func (d recordDrawing) gone(event int64) bool {
	return slices.ContainsFunc(d.dated, func(i tracker.Dated) bool {
		return i.Event != nil && i.Event.ID == event && i.Passed(d.env.Now)
	})
}

// stopWord names a booked thing on the timeline.
func stopWord(i tracker.Dated) string {
	switch i.Kind {
	case tracker.DatedInterview:
		return eventInterview
	case tracker.DatedAssessment:
		return "assessment due"
	case tracker.DatedReply:
		return "reply due"
	case tracker.DatedCloses:
		return "ad closes"
	case tracker.DatedExpiry:
		return "age limit"
	}
	return cmp.Or(i.Title, nextStepName)
}

// article is a Status with its article: "a Lead", "an Offer".
func article(status string) string {
	if strings.ContainsRune("AEIOU", rune(status[0])) {
		return "an " + status
	}
	return "a " + status
}
