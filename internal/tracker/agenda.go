package tracker

import (
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AgendaItem is one thing dated on a day: the deadline of a Lead or Draft, or a booked
// next step.
type AgendaItem struct {
	App store.Application
	// Step is the booked next step, or nil for a deadline.
	Step *store.NextStep
	// Closes marks a deadline that is the ad's close date, not its age limit.
	Closes bool
}

// AgendaOn is what falls on a day (YYYY-MM-DD) across every Track: deadlines of Leads and
// Drafts, then booked next steps by time, each by company. A Dismissed or unreadable
// Application has nothing booked.
func AgendaOn(apps []store.Application, env Env, day string) []AgendaItem {
	var out []AgendaItem
	for _, a := range apps {
		if a.Malformed != nil || a.Status == store.StatusDismissed {
			continue
		}
		if a.Unsent() {
			if d, ok := schedule.Deadline(a, env.Rules); ok && d.Format(time.DateOnly) == day {
				out = append(out, AgendaItem{App: a, Closes: a.Closes == day})
			}
		}
		if a.NextStep != nil && a.NextStep.Day() == day {
			out = append(out, AgendaItem{App: a, Step: a.NextStep})
		}
	}
	at := func(i AgendaItem) string {
		if i.Step == nil {
			return ""
		}
		return i.Step.At
	}
	slices.SortStableFunc(out, func(a, b AgendaItem) int {
		if c := strings.Compare(at(a), at(b)); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.App.CompanyLabel()), strings.ToLower(b.App.CompanyLabel()))
	})
	return out
}
