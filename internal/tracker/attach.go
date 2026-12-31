package tracker

import (
	"errors"
	"io"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// attachUndo takes back one change to an attached file.
type attachUndo struct {
	slot store.Slot
	// before is the file the change replaced or removed, or nil when there was none.
	before *store.Upload
	// left is the Version the change left in the Slot: an undo is refused once the Slot holds
	// anything else.
	left string
}

// maxUndoBytes is the most the undo stack keeps of files replaced, removed or edited. They
// are held in memory. The Workspace has its own copy of each, which outlasts the Session.
const maxUndoBytes = 5 * store.MaxAttachedSize

// Attach copies the file the Owner picked into slot, replacing the one there, and can be
// undone. was is the Version of the file the caller showed, "" for none: if the Slot holds
// another by now, that one is kept and the error is store.ErrAttachedChanged. A file that
// cannot be attached is refused with one of the store's ErrAttached errors. One that is
// attached with a store.UnfinishedError can be undone too.
//
// r is read before the Session is locked, so a slow upload holds nothing else up.
func (s *Session) Attach(slot store.Slot, name string, r io.Reader, was string) (*store.Attached, error) {
	u, err := store.ReadUpload(name, r)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	before, now, err := s.store.Attach(slot, u, was)
	if _, unfinished := errors.AsType[*store.UnfinishedError](err); err != nil && !unfinished {
		return nil, err
	}
	s.pushAttach(attachUndo{slot: slot, before: before, left: now.Version()})
	return now, err
}

// RemoveAttached deletes the Workspace's copy of the file in slot, and can be undone. was is
// as for Attach. With a store.UnfinishedError the file is gone all the same.
func (s *Session) RemoveAttached(slot store.Slot, was string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before, err := s.store.RemoveAttached(slot, was)
	if _, unfinished := errors.AsType[*store.UnfinishedError](err); err != nil && !unfinished {
		return err
	}
	s.pushAttach(attachUndo{slot: slot, before: before})
	return err
}

// pushAttach stacks the undo of a change to an attached file. The lock is held.
func (s *Session) pushAttach(a attachUndo) {
	s.pushKeeping(undoEntry{folder: a.slot.Folder(), attach: &a})
}

// pushKeeping stacks an undo that keeps files. While the stack keeps more than
// maxUndoBytes of them, its oldest undo is forgotten. The lock is held.
func (s *Session) pushKeeping(e undoEntry) {
	s.undo = append(s.undo, e)
	kept := 0
	for _, e := range s.undo {
		kept += e.fileBytes()
	}
	for kept > maxUndoBytes {
		kept -= s.undo[0].fileBytes()
		s.undo = s.undo[1:]
	}
}

// fileBytes is how much of files the entry keeps.
func (e undoEntry) fileBytes() int {
	switch {
	case e.edit != nil:
		return e.edit.before.Size() + e.edit.after.Size()
	case e.attach == nil || e.attach.before == nil:
		return 0
	}
	return e.attach.before.Size()
}

// undoAttach puts back the file a change replaced or removed, or takes away the one it
// attached. Its Application, if it has one, is known to be there.
func (s *Session) undoAttach(tx *store.Store, e *undoEntry) (Undone, error) {
	u := Undone{Folder: e.folder, Attached: &e.attach.slot}
	var err error
	if e.attach.before != nil {
		_, _, err = tx.Attach(e.attach.slot, *e.attach.before, e.attach.left)
	} else {
		_, err = tx.RemoveAttached(e.attach.slot, e.attach.left)
	}
	if errors.Is(err, store.ErrAttachedChanged) {
		u.Changed = true
		return u, nil
	}
	u.Wrote = err == nil
	return u, err
}
