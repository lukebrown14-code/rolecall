package screens

import (
	"slices"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// entry is one row to draw: an Application and, on Today, why it is there.
type entry struct {
	app   store.Application
	today *tracker.TodayItem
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
func (s *listSpec) find(x *tracker.Index, apps []store.Application, q tracker.Query, v viewChoice) listing {
	var out listing
	switch s {
	case todayList:
		matched := make([]store.Application, 0, len(apps))
		for i := range apps {
			a := apps[i]
			if q.Matches(a) {
				matched = append(matched, a)
				if a.Malformed == nil && tracker.Stage(a) == string(tracker.ViewReady) {
					out.ready = append(out.ready, entry{app: a})
				}
			}
		}
		today := tracker.TodayFor(matched, q.Env)
		entries := func(items []tracker.TodayItem, kind tracker.TodayKind) []entry {
			if len(items) == 0 {
				return nil
			}
			out := make([]entry, 0, len(items))
			for i := range items {
				if kind == 0 || items[i].Kind == kind {
					out = append(out, entry{app: items[i].App, today: &items[i]})
				}
			}
			tracker.Reorder(out, func(e entry) store.Application { return e.app }, q.Sort, q.Env)
			return out
		}
		counts := map[tracker.TodayKind]int{0: len(today.Due)}
		for i := range today.Due {
			counts[today.Due[i].Kind]++
		}
		for _, c := range s.views {
			if c.view == tracker.ViewReady {
				out.counts = append(out.counts, len(out.ready))
			} else {
				out.counts = append(out.counts, counts[c.kind])
			}
		}
		tracker.Reorder(out.ready, func(e entry) store.Application { return e.app }, q.Sort, q.Env)
		if v.view == tracker.ViewReady {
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
		q.Screen, q.View, q.People = tracker.Pipeline, tracker.ViewAll, true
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
		found := x.SearchAll(q, v.group)
		out.rows = make([]entry, len(found))
		for i := range found {
			out.rows[i] = entry{app: found[i]}
		}
	default:
		q.Screen = s.list
		out.counts = make([]int, len(s.views))
		for i, c := range s.views {
			q.View = c.view
			out.counts[i] = x.ReadableCount(q)
		}
		q.View = v.view
		found := x.Rows(q)
		out.rows = make([]entry, len(found))
		for i := range found {
			out.rows[i] = entry{app: found[i]}
		}
	}
	return out
}

type selectionSource int

const (
	selectedDefault selectionSource = iota
	selectedRow
	selectedPacket
	selectedExpired
	selectedClosed
)

// selectRecord resolves an explicit choice before falling back to the first
// visible row. A ready packet can also appear as a deadline for the same role.
func (l listing) selectRecord(folder string, packet, board bool) (*store.Application, selectionSource) {
	if folder != "" {
		if packet {
			if app := listedApplication(l.ready, folder); app != nil {
				return app, selectedPacket
			}
		}
		if app := listedApplication(l.rows, folder); app != nil {
			return app, selectedRow
		}
		if app := listedApplication(l.expired, folder); app != nil {
			return app, selectedExpired
		}
		if app := listedApplication(l.closed, folder); app != nil {
			return app, selectedClosed
		}
	}
	switch {
	case len(l.rows) == 0:
		return nil, selectedDefault
	case board:
		return firstBoardCard(l.rows), selectedDefault
	default:
		return &l.rows[0].app, selectedDefault
	}
}

func listedApplication(rows []entry, folder string) *store.Application {
	for i := range rows {
		if rows[i].app.Folder == folder {
			return &rows[i].app
		}
	}
	return nil
}

func (a *app) movedNotice(apps []store.Application, wanted string) *paneNotice {
	for i := range apps {
		if apps[i].Folder == wanted {
			where := a.home(apps[i])
			return &paneNotice{Text: name(a.id(wanted), apps[i]) + " is no longer in this list · now in", Where: &where}
		}
	}
	return nil
}
