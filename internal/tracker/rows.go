// Package tracker defines list views, filters, sorting, forms and actions for Rolecall.
// It changes Applications only through store.
package tracker

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Env is what listing reads besides the Applications and what the Owner chose.
type Env struct {
	Rules        store.SearchRules
	Now          time.Time // every date rule is whole-day, in its zone
	FollowUpDays int
	// PreferredPlace breaks ties between Leads with the same deadline, or none.
	PreferredPlace string
}

// SortLeads puts Leads in the order they want a decision: by deadline (the close date, or the day
// the ad passes max_posting_age_days, whichever is sooner), soonest first and no deadline last,
// then those in the preferred place, then by Fit, best first, then by posting date, newest first.
// Those whose deadline has passed follow the rest.
func SortLeads(entries []Entry, env Env) {
	sortByDeadline(entries, env.Rules, env.PreferredPlace)
	expired := func(e Entry) bool { return Expired(e.App, env.Rules, env.Now) }
	slices.SortStableFunc(entries, func(a, b Entry) int {
		switch late := expired(a); {
		case late == expired(b):
			return 0
		case late:
			return 1
		}
		return -1
	})
}

// added is when an Application was added: the first Status entry's date.
func added(a store.Application) string {
	log := schedule.EffectiveLog(a) // an undone first move does not make a Lead new
	if len(log) == 0 {
		return ""
	}
	return log[0].At
}

// EntryAt is a Status entry's date, "" when there is no entry.
func EntryAt(e *store.StatusEntry) string {
	if e == nil {
		return ""
	}
	return e.At
}

// sortByDeadline orders by deadline, then the preferred place, then Fit, then newest posted. Each
// key is worked out once, not twice per comparison: they parse dates, and a list sorts often.
func sortByDeadline(entries []Entry, rules store.SearchRules, preferredPlace string) {
	preferred := store.PlaceMatcher(preferredPlace)
	type keyed struct {
		e         Entry
		deadline  time.Time
		ok, liked bool
		fit       int
	}
	all := make([]keyed, len(entries))
	for i, e := range entries {
		d, ok := schedule.Deadline(e.App, rules)
		fit := slices.Index([]store.Rating{store.RatingHigh, store.RatingMedium, store.RatingLow, ""}, e.App.FitLevel())
		all[i] = keyed{e: e, deadline: d, ok: ok, liked: preferred(e.App.Location), fit: fit}
	}
	first := func(a, b bool) int { // true comes first
		switch {
		case a == b:
			return 0
		case a:
			return -1
		}
		return 1
	}
	slices.SortStableFunc(all, func(a, b keyed) int {
		return cmp.Or(first(a.ok, b.ok), a.deadline.Compare(b.deadline), first(a.liked, b.liked), cmp.Compare(a.fit, b.fit),
			strings.Compare(b.e.App.Posted, a.e.App.Posted), strings.Compare(a.e.App.Folder, b.e.App.Folder))
	})
	for i, k := range all {
		entries[i] = k.e
	}
}

// DeadlineGroup is what kind of deadline a Lead or Draft has.
type DeadlineGroup int

const (
	DeadlineLive    DeadlineGroup = iota // a deadline still to come
	DeadlinePast                         // the close date has passed
	DeadlineUnclear                      // the ad left the close date unclear
)

// DeadlineGroupOf is the kind of deadline a Lead or Draft has, and whether it has one at all. A
// Lead nearing max_posting_age_days has one as soon as its row warns "expires in N days"; one
// already past the age limit with no close date has none, as it has no date left to meet.
func DeadlineGroupOf(a store.Application, rules store.SearchRules, now time.Time) (DeadlineGroup, bool) {
	if a.Malformed != nil || !PlaceOf(a).Unsent() {
		return 0, false
	}
	hasCloses := schedule.HasCloses(a)
	switch {
	case Expired(a, rules, now):
		return DeadlinePast, hasCloses
	case hasCloses || schedule.PostingExpiring(a, rules, now):
		return DeadlineLive, true
	case a.ClosesUnclear:
		return DeadlineUnclear, true
	}
	return 0, false
}

// Expired is a Lead or Draft whose deadline has passed: its close date, or a Lead's ad
// past max_posting_age_days.
func Expired(a store.Application, rules store.SearchRules, now time.Time) bool {
	return PlaceOf(a).Unsent() && schedule.Passed(a, rules, now)
}

// ShortDate is "3 Sep", with the year when it is not this year's.
func ShortDate(t, now time.Time) string {
	if t.Year() == now.Year() {
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

// AgeWarning is what max_posting_age_days says of a Lead, "" while its ad is well inside the limit:
// that it reaches the limit within expiry_warning_days, or has reached it.
func AgeWarning(a store.Application, rules store.SearchRules, now time.Time) string {
	left, ok := schedule.PostingDaysLeft(a, rules, now)
	switch {
	case !ok || left > rules.ExpiryWarningDays:
		return ""
	case left <= 0:
		return "Past your age limit"
	case left == 1:
		return "Reaches your age limit in 1 day"
	}
	return "Reaches your age limit in " + strconv.Itoa(left) + " days"
}

// FilterReasonLabel is a filter_reason as the Owner reads it.
func FilterReasonLabel(reason string) string {
	switch reason {
	case store.FilterExpired:
		return "too old"
	case store.FilterBlocker:
		return "blocker"
	case store.FilterApplicantCap:
		return "too many applicants"
	case store.FilterLocation:
		return "outside Search area"
	case store.FilterContractLength:
		return "contract too long"
	case store.FilterClosed:
		return "closing date passed"
	case store.FilterPulled:
		return "listing pulled"
	case store.FilterDuplicate:
		return "Likely duplicate"
	}
	return reason
}
