package tracker

import (
	"cmp"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// TodayThrough is the last day after today whose dated work Today lists: day six, so that
// with today it covers one week.
const TodayThrough = 6

// TodayKind is why an Application is on Today.
type TodayKind int

const (
	TodayFollowUp TodayKind = iota + 1 // Follow-up due
	TodayStep                          // a booked next step
	TodayClosing                       // a Lead or Draft's deadline
	TodayExpired                       // a Lead or Draft whose deadline has passed
)

// TodayItem is one Application on Today and the day that put it there: the day the
// Follow-up fell due, the next step's, or the deadline.
type TodayItem struct {
	App  store.Application
	Kind TodayKind
	Day  time.Time
}

// Today is the Desktop app's landing list. Due holds the Follow-ups due, most overdue
// first, then the dated work through day six, soonest first. Expired holds the unsent
// Applications whose deadline has passed and that have nothing else coming, the latest
// first. Each Application is in at most one, and a malformed one in neither.
type Today struct{ Due, Expired []TodayItem }

// TodayFor works out Today from the Applications as of env.Now.
func TodayFor(apps []store.Application, env Env) Today {
	var t Today
	for _, a := range apps {
		if a.Malformed != nil {
			continue
		}
		item, ok := todayItem(a, env)
		switch {
		case !ok:
		case item.Kind == TodayExpired:
			t.Expired = append(t.Expired, item)
		default:
			t.Due = append(t.Due, item)
		}
	}
	rank := func(i TodayItem) int {
		if i.Kind == TodayFollowUp {
			return 0
		}
		return 1
	}
	stepTime := func(i TodayItem) string {
		if i.Kind == TodayStep {
			return i.App.NextStep.Time()
		}
		return "99:99" // after the day's timed and untimed steps
	}
	tie := func(a, b TodayItem) int {
		return cmp.Or(cmp.Compare(fitRank(a.App.Fit), fitRank(b.App.Fit)), cmp.Compare(a.App.Folder, b.App.Folder))
	}
	slices.SortFunc(t.Due, func(a, b TodayItem) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.Day.Compare(b.Day), cmp.Compare(stepTime(a), stepTime(b)), tie(a, b))
	})
	slices.SortFunc(t.Expired, func(a, b TodayItem) int { return cmp.Or(b.Day.Compare(a.Day), tie(a, b)) })
	return t
}

// todayItem is what puts an Application on Today, if anything. A booked next step counts
// for any Application not Dismissed, a closed one included: a kept booking stays findable.
func todayItem(a store.Application, env Env) (TodayItem, bool) {
	if env.FollowUpDays > 0 && schedule.FollowUpDue(a, env.Now, env.FollowUpDays) {
		on, _ := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays)
		return TodayItem{App: a, Kind: TodayFollowUp, Day: on}, true
	}
	if a.Status == store.StatusDismissed {
		return TodayItem{}, false
	}
	var found TodayItem
	if a.NextStep != nil {
		if day, days, ok := schedule.DaysFrom(a.NextStep.Day(), env.Now); ok && days >= 0 && days <= TodayThrough {
			found = TodayItem{App: a, Kind: TodayStep, Day: day}
		}
	}
	if a.Unsent() {
		if deadline, ok := schedule.Deadline(a, env.Rules); ok {
			day, days, _ := schedule.DaysFrom(deadline.Format(time.DateOnly), env.Now)
			switch {
			case days >= 0 && days <= TodayThrough && (found.Kind == 0 || day.Before(found.Day)):
				found = TodayItem{App: a, Kind: TodayClosing, Day: day}
			case days < 0 && found.Kind == 0:
				found = TodayItem{App: a, Kind: TodayExpired, Day: day}
			}
		}
	}
	return found, found.Kind != 0
}
