package app

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Coverage is how many of the Documents an Application sends are there to attach, of how
// many it needs: the Resume, and the Cover letter unless it is Resume only. A Document is
// there when its PDF is built.
func Coverage(a store.Application) (done, total int) {
	have := []bool{a.ResumeBuilt, a.CoverLetterBuilt}
	if a.ResumeOnly {
		have = have[:1]
	}
	for _, there := range have {
		if there {
			done++
		}
	}
	return done, len(have)
}

// nextRank places an Application for SortSoonest: the lower rank first, then the earlier
// day.
type nextRank struct {
	rank int
	day  time.Time
}

const (
	rankFollowUp = iota
	rankUpcoming
	rankNone
	rankPassed
)

// next is when an Application next wants the Owner: its Follow-up due date, else the
// sooner of a booked next step and, before it is sent, its deadline; else a deadline that
// has passed.
func next(a store.Application, env Env) nextRank {
	if a.Malformed != nil || a.Status == store.StatusDismissed {
		return nextRank{rank: rankNone}
	}
	if env.FollowUpDays > 0 && schedule.FollowUpDue(a, env.Now, env.FollowUpDays) {
		on, _ := schedule.FollowUpDueOn(a, env.Now, env.FollowUpDays)
		return nextRank{rank: rankFollowUp, day: on}
	}
	best := nextRank{rank: rankNone}
	upcoming := func(day time.Time) {
		if best.rank != rankUpcoming || day.Before(best.day) {
			best = nextRank{rank: rankUpcoming, day: day}
		}
	}
	if a.NextStep != nil {
		if day, days, ok := schedule.DaysFrom(a.NextStep.Day(), env.Now); ok && days >= 0 {
			upcoming(day)
		}
	}
	if a.Unsent() {
		if deadline, ok := schedule.Deadline(a, env.Rules); ok {
			day := deadline.Format(time.DateOnly)
			switch local, days, _ := schedule.DaysFrom(day, env.Now); {
			case days >= 0:
				upcoming(local)
			case best.rank == rankNone:
				best = nextRank{rank: rankPassed, day: local}
			}
		}
	}
	return best
}

// Reorder puts items, already in their view's order, into the Owner's chosen one. of gives
// each item's Application. SortDeadline and SortNewest are the view's own and change
// nothing. A malformed Application goes last: its fields are partial.
func Reorder[T any](items []T, of func(T) store.Application, s Sort, env Env) {
	type key struct {
		malformed bool
		next      nextRank
		company   string
		fit       int
		done, of  int
	}
	var less func(a, b key) int
	switch s {
	case SortSoonest:
		less = func(a, b key) int {
			return cmp.Or(cmp.Compare(a.next.rank, b.next.rank), a.next.day.Compare(b.next.day))
		}
	case SortCompany:
		less = func(a, b key) int { return strings.Compare(a.company, b.company) }
	case SortFit:
		less = func(a, b key) int { return cmp.Compare(a.fit, b.fit) }
	case SortCoverage:
		less = func(a, b key) int { return cmp.Compare(b.done*a.of, a.done*b.of) }
	default:
		return
	}
	type keyed struct {
		item T
		key  key
	}
	all := make([]keyed, len(items))
	for i, item := range items {
		a := of(item)
		k := key{malformed: a.Malformed != nil, fit: fitRank(a.Fit)}
		switch s {
		case SortSoonest:
			k.next = next(a, env)
		case SortCompany:
			k.company = strings.ToLower(a.CompanyLabel())
		case SortCoverage:
			k.done, k.of = Coverage(a)
		}
		all[i] = keyed{item, k}
	}
	slices.SortStableFunc(all, func(a, b keyed) int {
		if a.key.malformed != b.key.malformed {
			if a.key.malformed {
				return 1
			}
			return -1
		}
		return less(a.key, b.key)
	})
	for i, k := range all {
		items[i] = k.item
	}
}
