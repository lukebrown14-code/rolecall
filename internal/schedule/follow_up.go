package schedule

import (
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// FollowUpStatus reports a Status that can be Follow-up due: Applied or Interviewing.
func FollowUpStatus(status string) bool {
	return status == store.StatusApplied || status == store.StatusInterviewing
}

// FollowUpFrom is the day Follow-up due counts from: the later of the last Status change
// (its day in loc, the Owner's zone) and the last recorded follow-up, the change winning a
// tie. ok is false when neither can be read.
func FollowUpFrom(a store.Application, loc *time.Location) (from time.Time, ok bool) {
	if e := LastChange(a); e != nil {
		from, ok = store.LocalDay(e.At, loc)
	}
	if t, read := store.LocalDay(a.FollowedUp, loc); read && (!ok || t.After(from)) {
		from, ok = t, true
	}
	return from, ok
}

// FollowedUpLater reports a recorded follow-up later than the last Status change, so it
// is what the Follow-up due count runs from. A follow-up before a later move is history.
func FollowedUpLater(a store.Application, loc *time.Location) bool {
	t, ok := store.LocalDay(a.FollowedUp, loc)
	if !ok {
		return false
	}
	if e := LastChange(a); e != nil {
		if c, read := store.LocalDay(e.At, loc); read && !t.After(c) {
			return false
		}
	}
	return true
}

// FollowUpDue reports whether a follow-up is due on the Owner's local date.
func FollowUpDue(a store.Application, now time.Time, days int) bool {
	_, ok := FollowUpDaysPast(a, now, days)
	return ok
}

// FollowUpDaysPast is how many whole days past its follow-up date a sent Application is
// (0 on the day it falls due), and whether it is Follow-up due at all. The follow-up date
// is follow_up_days after FollowUpFrom. A next step booked for today or later
// holds the flag until it passes.
func FollowUpDaysPast(a store.Application, now time.Time, days int) (int, bool) {
	on, ok := FollowUpDueOn(a, now, days)
	if !ok {
		return 0, false
	}
	past := DaysBetween(on, store.Today(now))
	return past, past >= 0
}

// FollowUpDueOn is the day a sent Application falls due, follow_up_days after
// FollowUpFrom. ok is false when it cannot: it is not Applied or Interviewing, a next step
// holds it, or there is no date to count from.
func FollowUpDueOn(a store.Application, now time.Time, days int) (time.Time, bool) {
	if !FollowUpStatus(a.Status) || NextStepBooked(a, now) {
		return time.Time{}, false
	}
	from, ok := FollowUpFrom(a, now.Location())
	if !ok {
		return time.Time{}, false
	}
	return from.AddDate(0, 0, days), true
}

// NextStepBooked reports a next step on or after today's date.
func NextStepBooked(a store.Application, now time.Time) bool {
	if a.NextStep == nil {
		return false
	}
	_, days, ok := DaysFrom(a.NextStep.Day(), now)
	return ok && days >= 0
}
