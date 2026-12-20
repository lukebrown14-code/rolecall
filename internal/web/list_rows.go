package web

import (
	"slices"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// entry is one row to draw: an Application and, on Today, why it is there.
type entry struct {
	app   store.Application
	today *core.TodayItem
}

// listing is what a list screen finds for a state.
type listing struct {
	rows, expired, ready, closed []entry
	counts                       []int // per view of the screen; Search all has none
	sent, sentClosed             int   // Submitted totals across statuses
}

// find lists the state's rows and counts every view under the same filters. A count leaves
// out the rows that cannot be read. Search all's View select names its groups only, as the
// design has it: with a count, the longest is cut off.
func (s *listSpec) find(x *core.Index, apps []store.Application, q core.Query, v viewChoice) listing {
	var out listing
	switch s {
	case todayList:
		var matched []store.Application
		for _, a := range apps {
			if q.Matches(a) {
				matched = append(matched, a)
				if a.Malformed == nil && core.Stage(a) == string(core.ViewReady) {
					out.ready = append(out.ready, entry{app: a})
				}
			}
		}
		today := core.TodayFor(matched, q.Env)
		entries := func(items []core.TodayItem, kind core.TodayKind) []entry {
			var out []entry
			for _, item := range items {
				if kind == 0 || item.Kind == kind {
					out = append(out, entry{app: item.App, today: &item})
				}
			}
			core.Reorder(out, func(e entry) store.Application { return e.app }, q.Sort, q.Env)
			return out
		}
		counts := map[core.TodayKind]int{0: len(today.Due)}
		for i := range today.Due {
			counts[today.Due[i].Kind]++
		}
		for _, c := range s.views {
			if c.view == core.ViewReady {
				out.counts = append(out.counts, len(out.ready))
			} else {
				out.counts = append(out.counts, counts[c.kind])
			}
		}
		core.Reorder(out.ready, func(e entry) store.Application { return e.app }, q.Sort, q.Env)
		if v.view == core.ViewReady {
			out.rows = out.ready
			break
		}
		out.rows = entries(today.Due, v.kind)
		if v.value == "" {
			slices.SortStableFunc(out.rows, func(a, b entry) int {
				return todayGroupOf(*a.today, q.Env.Now) - todayGroupOf(*b.today, q.Env.Now)
			})
			out.expired = entries(today.Expired, 0)
		}
	case submittedList:
		q.Screen, q.View, q.People = core.Pipeline, core.ViewAll, true
		counts := make(map[string]int, len(s.views))
		for _, a := range x.Rows(q) {
			if a.Malformed != nil || !store.SentStatus(a.Status) {
				continue
			}
			closed := store.ClosedStatus(a.Status)
			counts[a.Status]++
			out.sent++
			if closed {
				out.sentClosed++
			}
			switch {
			case v.value == "" && closed:
				out.closed = append(out.closed, entry{app: a})
			case v.value == "" || v.label == a.Status:
				out.rows = append(out.rows, entry{app: a})
			}
		}
		out.counts = append(out.counts, out.sent)
		for _, c := range s.views[1:] {
			out.counts = append(out.counts, counts[c.label])
		}
	case searchList:
		for _, a := range x.SearchAll(q, v.group) {
			out.rows = append(out.rows, entry{app: a})
		}
	default:
		q.Screen = s.list
		for _, c := range s.views {
			q.View = c.view
			out.counts = append(out.counts, x.ReadableCount(q))
		}
		q.View = v.view
		for _, a := range x.Rows(q) {
			out.rows = append(out.rows, entry{app: a})
		}
	}
	return out
}
