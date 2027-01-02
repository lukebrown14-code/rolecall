package screens

import (
	"maps"
	"slices"
	"sync"
)

// heldRows are the rows finished on Waiting to hear since the Owner opened it. Each stays where
// it was, ticked, with the list in the order it had, until they leave or sort it. Like Undo, it
// is one for the whole run.
type heldRows struct {
	mu   sync.Mutex
	sort string
	now  heldNow
}

// heldNow is what is held at one moment.
type heldNow struct {
	done   map[string]finishedRow // by Application id
	order  []string
	latest string // what the change being answered was about
}

func (n heldNow) holds(id string) bool { _, ok := n.done[id]; return ok }

// arrive lets go when the page is opened afresh, or put in another order.
func (h *heldRows) arrive(opened bool, sort string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if opened || sort != h.sort {
		h.now, h.sort = heldNow{}, sort
	}
}

func (h *heldRows) current() heldNow {
	h.mu.Lock()
	defer h.mu.Unlock()
	return heldNow{done: maps.Clone(h.now.done), order: slices.Clone(h.now.order), latest: h.now.latest}
}

// finish keeps a row. rows is the list as it stood before the change.
func (h *heldRows) finish(app string, done finishedRow, rows []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.now.done == nil {
		h.now.done, h.now.order = map[string]finishedRow{}, slices.Clone(rows)
	}
	h.now.done[app], h.now.latest = done, app
}

func (h *heldRows) undone(app string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.now.done, app)
	h.now.latest = app
}

// seen marks the last change as shown, so that a later refresh does not take focus to it again.
func (h *heldRows) seen() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now.latest = ""
}

// takenBack puts back the row an Undo was about, on a page that kept it, and reports that one did.
func (a *app) takenBack(view *viewed, id string) bool {
	switch {
	case view == nil:
		return false
	case view.today:
		a.visit.undone(id)
	case view.spec == waitingList && a.held.current().holds(id):
		a.held.undone(id)
	default:
		return false
	}
	return true
}
