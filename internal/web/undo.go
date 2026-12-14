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
	undo   undoFunc
	// about is the Application id the last change moved, so its Undo can say where it went,
	// or "" for any other change.
	about string
	// path builds an address under this run's random path, as app.path does.
	path func(string) string
}

// undoFunc takes a change back. note, when not "", says what else the Owner should know.
type undoFunc func() (note string, err error)

// lostUndo is an undo that can never be done, as the file has changed since: the button
// goes, and the text says why.
type lostUndo string

func (l lostUndo) Error() string { return string(l) }

func newUndoHolder(path func(string) string) *undoHolder { return &undoHolder{path: path} }

// record makes label the last undoable change and returns the Undo button for it: its name
// and the POST that undoes it. A later record replaces it.
func (h *undoHolder) record(label string, undo func() error) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hold(label, func() (string, error) { return "", undo() })
}

// change makes one change with the holder held, so that changes are recorded in the order
// they were made, which is the order a Session stacked them in. write returns a nil undo
// when it wrote nothing; the last change then stays. write must not use the holder.
func (h *undoHolder) change(write func() (label string, undo undoFunc)) *undoAction {
	return h.changeOf("", write)
}

// changeOf is change for a change that moves the Application id, so its Undo can say where
// the Application went.
func (h *undoHolder) changeOf(id string, write func() (label string, undo undoFunc)) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	label, undo := write()
	if undo == nil {
		return nil
	}
	action := h.hold(label, undo)
	h.about = id
	return action
}

// hold takes the slot for a new change. The lock is held.
func (h *undoHolder) hold(label string, undo undoFunc) *undoAction {
	h.seq++
	h.undo, h.about = undo, ""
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

// run undoes the change n names and returns its label, and the Application it moved ("" for
// another kind). A stale n undoes nothing; a failed undo keeps the change available so it can
// be tried again, unless it is a lostUndo.
func (h *undoHolder) run(n uint64) (label, about string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.action == nil || n != h.seq {
		return "", "", errStaleUndo
	}
	action, undo, about := h.action, h.undo, h.about
	note, err := undo()
	if err != nil {
		var lost lostUndo
		if errors.As(err, &lost) {
			h.action, h.undo, h.about = nil, nil, ""
		}
		return action.Label, about, err
	}
	h.action, h.undo, h.about = nil, nil, ""
	if note != "" {
		return action.Label + " · " + note, about, nil
	}
	return action.Label, about, nil
}
