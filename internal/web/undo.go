package web

import (
	"errors"
	"strconv"
	"sync"
)

// errStaleUndo reports an Undo button drawn before the last change: a newer change has
// taken the slot, so pressing it would undo the wrong thing.
var errStaleUndo = errors.New("that change is no longer the last one; nothing was undone")

// undoHolder remembers the last undoable change for the whole server, so the Undo button
// under More works from any tab (the Owner decided Undo is shared across tabs). It holds a
// change's name and how to undo it, nothing about Settings, so a move (W5) uses it too. A
// concurrent record is serialized; the newer change wins, and an older page's button is
// refused rather than allowed to undo it.
type undoHolder struct {
	mu     sync.Mutex
	seq    uint64
	action *undoAction
	undo   func() error
	// path builds an address under this run's random path, as app.path does.
	path func(string) string
}

func newUndoHolder(path func(string) string) *undoHolder { return &undoHolder{path: path} }

// record makes label the last undoable change and returns the Undo button for it: its name
// and the POST that undoes it. A later record replaces it.
func (h *undoHolder) record(label string, undo func() error) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	h.undo = undo
	h.action = &undoAction{Label: label, Href: h.path("/undo") + "?n=" + strconv.FormatUint(h.seq, 10)}
	return h.action
}

// current is the Undo button for the last change, or nil when there is none. render fills
// page.Undo from it.
func (h *undoHolder) current() *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.action
}

// run undoes the change n names and returns its label. A stale n undoes nothing; a failed
// undo keeps the change available so it can be tried again.
func (h *undoHolder) run(n uint64) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.action == nil || n != h.seq {
		return "", errStaleUndo
	}
	action, undo := h.action, h.undo
	if err := undo(); err != nil {
		return action.Label, err
	}
	h.action, h.undo = nil, nil
	return action.Label, nil
}
