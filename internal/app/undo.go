package app

import "errors"

// undoEntry is one thing Undo can take back: a move, a recorded follow-up or a bulk move.
type undoEntry struct {
	folder string
	// status is the Status the move left and goes back to, and target the one it went to: an
	// undo is refused once the Application is elsewhere.
	status, target string
	// madeSent marks a move that created sent/, which the undo sets aside.
	madeSent bool
	// filterReason and filterNote are the Search rule a restore overruled, and closeReason
	// the one a reopen removed. The undo puts them back.
	filterReason, filterNote string
	closeReason              string
	// followUp marks a recorded follow-up, not a move: the undo puts back followedUp, the
	// day it replaced ("" removes the key).
	followUp   bool
	followedUp string
	// bulk is the moves of one bulk action, in the order they were made.
	bulk []undoEntry
}

// ErrNothingToUndo reports an Undo with nothing on the stack.
var ErrNothingToUndo = errors.New("nothing to undo")

// Undone is what an Undo did to one Application.
type Undone struct {
	Folder string
	// Status is the Status the move left. Wrote says the Application was put back there; it is
	// false when another writer had already done so.
	Status string
	Wrote  bool
	// Changed says the Application had moved on since the move, so nothing was undone.
	Changed bool
	// FollowUp marks a recorded follow-up taken back, not a move.
	FollowUp bool
	// What the undo of a move also put back: the Search rule a restore overruled, the close
	// reason a reopen removed, and the sent/ the move made, set aside.
	FilterRestored, CloseReasonRestored, SentSetAside bool
}

// UndoResult is what one Undo did. On an error the last of Items is the one that failed,
// which Wrote may say was put back before it did.
type UndoResult struct {
	Items []Undone
	Bulk  int // how many moves the bulk action made, or 0 for a single undo
}

// Undo takes back the last move, follow-up or bulk move of the Session. The log is append
// only, so it appends the earlier Status. It works however long ago the move was: within
// reporting.UndoWindow (15 minutes) every reader takes the pair as no move at all, and after
// it the log shows a move and a move back.
//
// A move is not undone once the file is at another Status than the move left. A bulk move
// is undone newest first; it stops at the first failure, and that move and the ones before
// it stay on the stack to undo one at a time.
func (s *Session) Undo() (UndoResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.undo) == 0 {
		return UndoResult{}, ErrNothingToUndo
	}
	top := len(s.undo) - 1
	group := s.undo[top].bulk
	if group == nil {
		u, err := s.undoTop()
		return UndoResult{Items: []Undone{u}}, err
	}
	res := UndoResult{Bulk: len(group)}
	s.undo = append(s.undo[:top], group...)
	for range group {
		u, err := s.undoTop()
		res.Items = append(res.Items, u)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// undoTop undoes the last entry, a single one, and drops it. An entry whose first write fails
// is kept, so the Owner can try again. The lock is held.
func (s *Session) undoTop() (Undone, error) {
	top := len(s.undo) - 1
	e := s.undo[top]
	u := Undone{Folder: e.folder, Status: e.status, FollowUp: e.followUp}
	if e.followUp {
		if err := s.store.SetFollowedUp(e.folder, e.followedUp); err != nil {
			return u, err
		}
		s.undo = s.undo[:top]
		return u, nil
	}
	// Read the file itself: what the front end shows can lag behind another writer.
	if now, err := s.store.Rescan(e.folder); err == nil && now != nil && now.Status != e.target {
		s.undo = s.undo[:top]
		u.Changed = true
		return u, nil
	}
	// Only an append: a move back to Applied freezes nothing new.
	wrote, err := s.store.AppendStatus(e.folder, e.status, s.now())
	if err != nil {
		return u, err
	}
	u.Wrote = wrote
	s.undo = s.undo[:top]
	if e.filterReason != "" {
		if err := s.store.SetFilter(e.folder, e.filterReason, e.filterNote); err != nil {
			return u, err
		}
		u.FilterRestored = true
	}
	if e.closeReason != "" {
		if err := s.store.SetCloseReason(e.folder, e.closeReason); err != nil {
			return u, err
		}
		u.CloseReasonRestored = true
	}
	if e.madeSent {
		// A later real Applied then freezes what is really sent.
		if _, err := s.store.SetAsideSent(e.folder, s.now()); err != nil {
			return u, err
		}
		u.SentSetAside = true
	}
	return u, nil
}

// UndoCount is how many Undo calls have something to take back; a bulk move is one.
func (s *Session) UndoCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.undo)
}

// ClearUndo forgets every undo, after a change they must not reach back across: renaming a
// Track moves the folders they name.
func (s *Session) ClearUndo() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.undo = nil
}
