package screens

import (
	"errors"
	"strconv"
	"sync"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// errStaleUndo reports an Undo button drawn before the last change: a newer change has
// taken the slot, so pressing it would undo the wrong thing.
var errStaleUndo = errors.New("that change is no longer the last one; nothing was undone")

// undoTarget keeps the record id with the operation under the same lock.
// Moves can leave the current list. A row finished on Today returns to it. setting is the
// row on a page that offers the Undo beside itself.
type undoTarget struct {
	moved, followedUp, edited, setting string
}

// undoHolder remembers the last undoable change for the whole server, so the Undo button
// in the spine works from any tab (the Owner decided Undo is shared across tabs). It holds a
// change's name and how to undo it, nothing about Settings, so a move (W5) uses it too. A
// concurrent record is serialized; the newer change wins, and an older page's button is
// refused rather than allowed to undo it.
type undoHolder struct {
	mu     sync.Mutex
	seq    uint64
	action *undoAction
	undo   undoFunc
	about  undoTarget
	// path builds an address under this run's random path, as app.path does.
	path func(string) string
}

// undoFunc takes a change back. note, when not "", says what else the Owner should know.
type undoFunc func() (note string, err error)

// lostUndo is an undo that can never be done, as what it would change has changed since:
// the button goes, and the text says why.
type lostUndo = store.UndoRefused

func newUndoHolder(path func(string) string) *undoHolder { return &undoHolder{path: path} }

// record makes label the last undoable change and returns the Undo button for it: its name
// and the POST that undoes it. A later record replaces it.
func (h *undoHolder) record(label string, undo func() error) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hold(label, func() (string, error) { return "", undo() })
}

// recordSetting is record for a setting, which then offers the Undo beside itself.
func (h *undoHolder) recordSetting(id, label string, undo func() error) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	action := h.hold(label, func() (string, error) { return "", undo() })
	action.Setting = id
	return action
}

// change makes one change with the holder held, so that changes are recorded in the order
// they were made, which is the order a Session stacked them in. write returns a nil undo
// when it wrote nothing; the last change then stays. write must not use the holder.
func (h *undoHolder) change(write func() (label string, undo undoFunc)) *undoAction {
	return h.changeOf(undoTarget{}, write)
}

// changeOf also remembers which record to show after Undo.
func (h *undoHolder) changeOf(target undoTarget, write func() (label string, undo undoFunc)) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	label, undo := write()
	if undo == nil {
		return nil
	}
	action := h.hold(label, undo)
	h.about, action.Setting = target, target.setting
	return action
}

// hold takes the slot for a new change. The lock is held.
func (h *undoHolder) hold(label string, undo undoFunc) *undoAction {
	h.seq++
	h.undo, h.about = undo, undoTarget{}
	h.action = &undoAction{seq: h.seq, Label: label, Href: h.path("/undo") + "?n=" + strconv.FormatUint(h.seq, 10)}
	return h.action
}

// current is the Undo button for the last change, or nil when there is none. render fills
// page.Undo from it.
func (h *undoHolder) current() *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.action
}

// followUpOf is the Undo button while the last change is the follow-up recorded for id, else nil.
func (h *undoHolder) followUpOf(id string) *undoAction {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.action == nil || h.about.followedUp != id {
		return nil
	}
	return h.action
}

// run returns the label and target of the change n names. A stale n undoes nothing.
// Failed changes can be retried unless they return lostUndo.
func (h *undoHolder) run(n uint64) (label string, about undoTarget, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.action == nil || n != h.seq {
		return "", undoTarget{}, errStaleUndo
	}
	action, undo, about := h.action, h.undo, h.about
	note, err := undo()
	if store.Made(err) {
		note, err = err.Error(), nil // it is undone, so it is not offered again
	}
	if err != nil {
		var lost lostUndo
		if errors.As(err, &lost) {
			h.action, h.undo, h.about = nil, nil, undoTarget{}
		}
		return action.Label, about, err
	}
	h.action, h.undo, h.about = nil, nil, undoTarget{}
	if note != "" {
		return action.Label + " · " + note, about, nil
	}
	return action.Label, about, nil
}
