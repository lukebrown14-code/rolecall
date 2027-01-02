package screens

import (
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// entry is one row to draw.
type entry struct{ app store.Application }

// listing is what a list screen finds for a state.
type listing struct {
	rows, closed     []entry
	counts           []int // per view of the screen; Search all has none
	sent, sentClosed int   // Submitted totals across statuses
}

// find lists the state's rows and counts every view under the same filters. A count leaves
// out the rows that cannot be read. Search all's View select names its groups only, as the
// design has it: with a count, the longest is cut off.
func (s *listSpec) find(x *tracker.Index, apps []store.Application, q tracker.Query, v viewChoice) listing {
	var out listing
	switch s {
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
	selectedClosed
)

// selectRecord resolves an explicit choice before falling back to the first
// visible row.
func (l listing) selectRecord(folder string, board bool) (*store.Application, selectionSource) {
	if folder != "" {
		if app := listedApplication(l.rows, folder); app != nil {
			return app, selectedRow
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
