package schedule

import (
	"cmp"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Now is what wants doing today: the Follow-up due Applications, the next steps coming
// up, and the Leads and Drafts closing soon.
type Now struct {
	FollowUps []store.Application
	NextSteps []store.Application // soonest first
	Closing   []store.Application // soonest first
}

// OpenStatus is a Status whose next step still matters: not closed, not dismissed.
func OpenStatus(status string) bool {
	return status != store.StatusDismissed && !store.ClosedStatus(status)
}

// NowFor works out Now from the Applications as of now. followUpDays is the follow-up
// period; within is how many days ahead a next step or close date counts (SoonDays).
// A malformed Application is left out.
func NowFor(apps []store.Application, now time.Time, followUpDays, within int) Now {
	var n Now
	for _, a := range apps {
		if a.Malformed != nil {
			continue
		}
		if FollowUpDue(a, now, followUpDays) {
			n.FollowUps = append(n.FollowUps, a)
		}
		if a.NextStep != nil && OpenStatus(a.Status) {
			if _, days, ok := DaysFrom(a.NextStep.Day(), now); ok && days >= 0 && days <= within {
				n.NextSteps = append(n.NextSteps, a)
			}
		}
		if a.Unsent() {
			if _, days, ok := DaysFrom(a.Closes, now); ok && days >= 0 && days <= within {
				n.Closing = append(n.Closing, a)
			}
		}
	}
	slices.SortStableFunc(n.NextSteps, func(a, b store.Application) int { return cmp.Compare(a.NextStep.At, b.NextStep.At) })
	slices.SortStableFunc(n.Closing, func(a, b store.Application) int { return cmp.Compare(a.Closes, b.Closes) })
	return n
}
