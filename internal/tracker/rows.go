// Package tracker defines list views, filters, sorting, forms and actions for Rolecall.
// It changes Applications only through store.
package tracker

import (
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Env is what listing reads besides the Applications and what the Owner chose.
type Env struct {
	Root         string // the Workspace folder, for a malformed Application's search text
	Rules        store.SearchRules
	Now          time.Time // every date rule is whole-day, in its zone
	FollowUpDays int
	// PreferredPlace breaks ties between Leads with the same deadline, or none.
	PreferredPlace string
}

// Sort is the order the Owner asked for. The zero value is each view's own order (see
// SortRows); the rest re-order it, keeping the view's order between equals.
type Sort int

const (
	SortDeadline Sort = iota // the view's own order: soonest deadline first in Leads
	SortNewest               // Leads only: newest added first, expired Leads mixed back in
	SortSoonest              // Follow-ups due, then the next date, then none, then passed
	SortCompany              // by employer
	SortFit                  // best Fit first
	SortCoverage             // most Documents to send first
)

// Query names one list: a view of a screen, and the Owner's filters and sort.
type Query struct {
	Screen Screen
	View   View
	Track  TrackFilter
	Search string
	Sort   Sort
	Env    Env
	// People also matches the text filter against the names and addresses of the
	// Application's contacts, as Search all does.
	People bool
}

// Index answers many Queries of one set of Applications, lower-casing their search text
// once. The Applications must not change while it is in use, and one goroutine uses it.
type Index struct {
	apps      []store.Application
	lower     []string // each SearchText lower-cased, by index in apps
	lowerRoot string
}

// NewIndex indexes apps.
func NewIndex(apps []store.Application) *Index { return &Index{apps: apps} }

// Rows is q's list in display order. All lists its Parts one after another; Leads and
// Drafts put passed deadlines last. A Sort that re-orders applies to the whole list.
func (x *Index) Rows(q Query) []store.Application {
	out := x.viewOrder(q)
	Reorder(out, func(a store.Application) store.Application { return a }, q.Sort, q.Env)
	return out
}

// viewOrder is Rows in the view's own order, SortNewest included.
func (x *Index) viewOrder(q Query) []store.Application {
	if !offered(q.Screen, q.View) {
		return nil
	}
	if parts := Parts(q.View); parts != nil {
		var out []store.Application
		for _, v := range parts {
			q.View = v
			out = append(out, x.viewOrder(q)...)
		}
		return out
	}
	out := x.list(q)
	if q.View == ViewDeadlines {
		return orderDeadlines(out, q.Env)
	}
	SortRows(out, q.View, q.Sort, q.Env)
	return out
}

// offered reports that the screen can list the view: one of Views, or Pipeline's
// Follow-ups due.
func offered(s Screen, v View) bool {
	return slices.Contains(Views(s), v) || (s == Pipeline && v == ViewFollowUps)
}

// ReadableCount is the number shown beside a view. Only the selected
// view needs rows for display, so counting never copies or orders them.
func (x *Index) ReadableCount(q Query) int {
	if !offered(q.Screen, q.View) {
		return 0
	}
	n := 0
	if parts := Parts(q.View); parts != nil {
		for _, v := range parts {
			q.View = v
			n += x.ReadableCount(q)
		}
		return n
	}
	match := x.viewMatcher(q)
	for i := range x.apps {
		if x.apps[i].Malformed == nil && match(i) {
			n++
		}
	}
	return n
}

// list is the Applications of a view that is not made of Parts, in the order scanned.
func (x *Index) list(q Query) []store.Application {
	var out []store.Application
	match := x.viewMatcher(q)
	for i := range x.apps {
		if match(i) {
			out = append(out, x.apps[i])
		}
	}
	return out
}

func (x *Index) viewMatcher(q Query) func(int) bool {
	match := x.matcher(q)
	return func(i int) bool { return match(i) && listed(x.apps[i], q.Screen, q.View, q.Env) }
}

func listed(a store.Application, s Screen, v View, env Env) bool {
	switch v {
	case ViewCombined:
		return schedule.OpenStatus(a.Status)
	case ViewIncludingInactive:
		return true
	case ViewLead, ViewShortlisted, ViewPreparing, ViewReady:
		return Stage(a) == string(v)
	case ViewDeadlines:
		_, ok := DeadlineGroupOf(a, env.Rules, env.Now)
		return ok
	case ViewFollowUps:
		return a.Malformed == nil && env.FollowUpDays > 0 && schedule.FollowUpDue(a, env.Now, env.FollowUpDays)
	}
	screen, view := Location(a)
	return screen == s && view == v
}

// SortRows orders one view's rows as the list does. Leads and Drafts go by deadline (the
// close date, or the day a Lead's ad passes max_posting_age_days, whichever is sooner),
// soonest first and no deadline last, then by Fit, best first, then by posting date,
// newest first; those whose deadline has passed follow the rest. Among Leads with the same
// deadline, or none, those in the preferred place come before Fit is compared. SortNewest orders Leads
// by when they were added instead. Applied, Interviewing, Offer and Closed go by Applied
// date, newest first, except that Applied and Interviewing put Follow-ups due first,
// most overdue first. Dismissed and Filtered go by their last change, newest first.
func SortRows(rows []store.Application, v View, s Sort, env Env) {
	switch {
	case v == ViewLeads && s == SortNewest:
		sortByDate(rows, added)
		return
	case BeforeApplied(v):
		preferred := "" // Drafts keep their order
		if v == ViewLeads {
			preferred = env.PreferredPlace
		}
		sortByDeadline(rows, env.Rules, preferred)
		expiredLast(rows, env)
		return
	case v == ViewDismissed || v == ViewFiltered:
		sortByDate(rows, func(a store.Application) string { return EntryAt(schedule.LastChange(a)) })
		return
	}
	sortByDate(rows, func(a store.Application) string { return EntryAt(schedule.AppliedDate(a)) })
	if (v != ViewApplied && v != ViewInterviewing && v != ViewFollowUps) || env.FollowUpDays <= 0 {
		return
	}
	overdue := func(a store.Application) int {
		past, due := schedule.FollowUpDaysPast(a, env.Now, env.FollowUpDays)
		if !due {
			return -1
		}
		return past
	}
	sortStableBy(rows, overdue, func(a, b int) bool { return a > b })
}

// expiredLast moves the rows whose deadline has passed after the rest, keeping each
// part's order.
func expiredLast(rows []store.Application, env Env) {
	var old []store.Application
	live := rows[:0]
	for _, a := range rows {
		if Expired(a, env.Rules, env.Now) {
			old = append(old, a)
		} else {
			live = append(live, a)
		}
	}
	copy(rows[len(live):], old)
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

// sortStableBy sorts rows stably by less over a key worked out once per row rather than
// twice per comparison: the keys parse dates, and a list sorts often.
func sortStableBy[K any](rows []store.Application, key func(store.Application) K, less func(a, b K) bool) {
	keys := make([]K, len(rows))
	order := make([]int, len(rows))
	for i, a := range rows {
		keys[i], order[i] = key(a), i
	}
	sort.SliceStable(order, func(i, j int) bool { return less(keys[order[i]], keys[order[j]]) })
	sorted := make([]store.Application, len(rows))
	for i, at := range order {
		sorted[i] = rows[at]
	}
	copy(rows, sorted)
}

// sortByDate orders rows by a date, newest first, with no date last and folder breaking ties.
func sortByDate(rows []store.Application, date func(store.Application) string) {
	type key struct{ date, folder string }
	sortStableBy(rows, func(a store.Application) key { return key{date(a), a.Folder} }, func(a, b key) bool {
		if a.date == b.date {
			return a.folder < b.folder
		}
		return b.date == "" || (a.date != "" && a.date > b.date)
	})
}

// fitRank orders Fits best first, one not yet assessed after them all.
func fitRank(fit string) int {
	order := []string{store.FitStrong, store.FitGood, store.FitMarginal, store.FitPoor}
	if i := slices.Index(order, fit); i >= 0 {
		return i
	}
	return len(order)
}

// sortByDeadline orders by deadline, then the preferred place, then Fit, then newest posted.
func sortByDeadline(rows []store.Application, rules store.SearchRules, preferredPlace string) {
	preferred := store.PlaceMatcher(preferredPlace)
	type key struct {
		deadline       time.Time
		ok, preferred  bool
		fit            int
		posted, folder string
	}
	sortStableBy(rows, func(a store.Application) key {
		d, ok := schedule.Deadline(a, rules)
		return key{deadline: d, ok: ok, preferred: preferred(a.Location), fit: fitRank(a.Fit), posted: a.Posted, folder: a.Folder}
	}, func(a, b key) bool {
		switch {
		case a.ok != b.ok:
			return a.ok
		case a.ok && !a.deadline.Equal(b.deadline):
			return a.deadline.Before(b.deadline)
		}
		if a.preferred != b.preferred {
			return a.preferred
		}
		if a.fit != b.fit {
			return a.fit < b.fit
		}
		if a.posted != b.posted {
			return b.posted == "" || (a.posted != "" && a.posted > b.posted)
		}
		return a.folder < b.folder
	})
}

// DeadlineGroup is a section of the Deadlines view.
type DeadlineGroup int

const (
	DeadlineLive    DeadlineGroup = iota // a deadline still to come
	DeadlinePast                         // the close date has passed
	DeadlineUnclear                      // the ad left the close date unclear
)

// DeadlineGroupOf is the Deadlines section a Lead or Draft belongs in, and whether it
// belongs in Deadlines at all. A Lead nearing max_posting_age_days is in it as soon as
// its row warns "expires in N days"; one already past the age limit with no close date
// is not, as it has no date left to meet.
func DeadlineGroupOf(a store.Application, rules store.SearchRules, now time.Time) (DeadlineGroup, bool) {
	if _, v := Location(a); a.Malformed != nil || !BeforeApplied(v) {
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

// orderDeadlines is the Deadlines view's order: live, past, then unclear, each soonest first.
func orderDeadlines(rows []store.Application, env Env) []store.Application {
	var groups [DeadlineUnclear + 1][]store.Application
	for _, a := range rows {
		g, _ := DeadlineGroupOf(a, env.Rules, env.Now)
		groups[g] = append(groups[g], a)
	}
	out := rows[:0]
	for _, g := range groups {
		sortByDeadline(g, env.Rules, "")
		out = append(out, g...)
	}
	return out
}

// Expired is a Lead or Draft whose deadline has passed: its close date, or a Lead's ad
// past max_posting_age_days.
func Expired(a store.Application, rules store.SearchRules, now time.Time) bool {
	_, v := Location(a)
	return BeforeApplied(v) && schedule.Passed(a, rules, now)
}

// ShortDate is "3 Sep", with the year when it is not this year's.
func ShortDate(t, now time.Time) string {
	if t.Year() == now.Year() {
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

// PostedAge is a posting age as a row shows it, "12d", or "" when the ad has no date.
func PostedAge(a store.Application, now time.Time) string {
	d, ok := schedule.PostedDays(a, now)
	if !ok {
		return ""
	}
	return strconv.Itoa(max(d, 0)) + "d"
}

// AgeWarning is what max_posting_age_days says of a Lead: "past the age limit" once its
// ad reaches it, "expires in N days" within expiry_warning_days of it ("expires in 1 day"
// on its last day), or "".
func AgeWarning(a store.Application, rules store.SearchRules, now time.Time) string {
	left, ok := schedule.PostingDaysLeft(a, rules, now)
	switch {
	case !ok:
		return ""
	case left <= 0:
		return "past the age limit"
	case left > rules.ExpiryWarningDays:
		return ""
	case left == 1:
		return "expires in 1 day"
	}
	return "expires in " + strconv.Itoa(left) + " days"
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
