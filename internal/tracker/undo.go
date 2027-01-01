package tracker

import (
	"errors"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// undoEntry is one thing Undo can take back: a move, a recorded follow-up, a change to an
// attached file, an Edit or a bulk move.
type undoEntry struct {
	folder string
	// status is the Status the move left and goes back to.
	status string
	// before and after are how many entries the Status history had then. It only grows, so an
	// undo is refused once it has any other number: something was moved since.
	before, after int
	// madeSent marks a move that created sent/, which the undo sets aside, and sent says which
	// copies the undo must find.
	madeSent bool
	sent     store.SentUndo
	// filterReason and filterNote are the Search rule a restore overruled, and closeReason
	// the one a reopen removed. The undo puts them back.
	filterReason, filterNote string
	closeReason              string
	// booking is the next step the move set or cleared, or nil when it left it alone.
	booking *bookingChange
	// followUp marks a recorded follow-up, not a move: the undo puts back followedUp, the
	// day that recorded replaced ("" removes the key), while the file still says recorded.
	followUp             bool
	recorded, followedUp string
	// done is what an earlier try at this undo did before a later step failed, so the next
	// one does only the rest. statusBack says that try got past the Status, and reasonThen is
	// the close reason it found.
	done       Undone
	statusBack bool
	reasonThen string
	// attach marks a change to an attached file, not a move. folder is "" for the CV's.
	attach *attachUndo
	// edit marks a saved Edit, not a move.
	edit *editUndo
	// bulk is the moves of one bulk action, in the order they were made.
	bulk []undoEntry
}

// bookingChange is a next step a move changed: the one before it and the one it left, nil
// for none.
type bookingChange struct{ before, after *store.NextStep }

// sameStep reports that two next steps read alike, as meta.yml gives them back.
func sameStep(a, b *store.NextStep) bool {
	if a == nil || b == nil {
		return a == b
	}
	what := func(n *store.NextStep) string { return store.DisplayText(strings.TrimSpace(n.What)) }
	return a.At == b.At && what(a) == what(b)
}

// ErrNothingToUndo reports an Undo with nothing on the stack.
var ErrNothingToUndo = errors.New("nothing to undo")

// Undone is what an Undo did to one Application.
type Undone struct {
	Folder string
	// Status is the Status the move left, or "" for a follow-up or an attached file.
	Status string
	// Wrote says the move's Status, the follow-up's day or the attached file was put back: by
	// this Undo or by an earlier try at it that failed later on. It is false when another
	// writer had put the Status back first.
	Wrote bool
	// Changed says the Application had moved since the move, or its sent copy changed, had another follow-up since
	// the one recorded, another file since the one attached or another meta.yml or jd.md
	// since the Edit, so nothing was undone.
	Changed bool
	// Gone says the Application's folder was deleted or renamed, so there is nothing to undo.
	Gone bool
	// FollowUp marks a recorded follow-up taken back, not a move.
	FollowUp bool
	// Edit marks a saved Edit taken back, not a move. ChangedFile is the file that refused it
	// when Changed.
	Edit        bool
	ChangedFile string
	// Attached is the Slot of an attached file put back or taken away, or nil. Folder is ""
	// for the general CV's.
	Attached *store.Slot
	// What the undo of a move also put back: the Search rule a restore overruled, the close
	// reason a reopen removed, and the sent/ the move made, set aside.
	FilterRestored, CloseReasonRestored, SentSetAside bool
	// NextStepRestored says the next step the move changed was put back. It stays false when
	// the Application has been booked differently since, which is kept.
	NextStepRestored bool
}

// UndoResult is what one Undo did. On an error the last of Items is the one that failed,
// and says which of its steps were done.
type UndoResult struct {
	Items []Undone
	Bulk  int // how many moves the bulk action made, or 0 for a single undo
}

// Undo takes back the last move, follow-up, change to an attached file, Edit or bulk move of
// the Session. The log is append only, so it appends the earlier Status. It works however long ago the move was: within
// reporting.UndoWindow (15 minutes) every reader takes the pair as no move at all, and after
// it the log shows a move and a move back.
//
// A move is not undone once the Application was moved again or its sent copy changed, nor a
// follow-up once another is recorded, nor a file once the Slot holds another, nor anything
// whose folder is gone: each is dropped, so the next Undo reaches the one before it. An undo that fails stays on the stack with the
// steps it did, and the next Undo does the rest. A bulk move is undone newest first; it stops
// at the first failure, and that move and the ones before it stay to undo one at a time. One undone
// with a warning (store.Made) is no failure, and the last warning is returned.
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
	var warning error
	for range group {
		u, err := s.undoTop()
		res.Items = append(res.Items, u)
		if store.Made(err) {
			warning = err
		} else if err != nil {
			return res, stopped(err, warning)
		}
	}
	return res, warning
}

// undoTop undoes the last entry, a single one, and drops it, also when it was made with a warning.
// One that fails is kept, with the steps done, so the Owner can try again. The lock is held.
func (s *Session) undoTop() (Undone, error) {
	top := len(s.undo) - 1
	u, err := s.takeBack(&s.undo[top])
	if err == nil || store.Made(err) {
		e := s.undo[top]
		s.undo = s.undo[:top]
		if e.statusBack {
			movedBack(s.undo, e)
		}
	}
	return u, err
}

// movedBack tells the move that undone's came right after that the history has two entries more
// now, the move and its undo, so that it can be undone next. It reports whether it found one of
// that Application.
func movedBack(entries []undoEntry, undone undoEntry) bool {
	for i := len(entries) - 1; i >= 0; i-- {
		e := &entries[i]
		if e.bulk != nil {
			if movedBack(e.bulk, undone) {
				return true
			}
			continue
		}
		if e.folder != undone.folder || e.after == 0 {
			continue
		}
		if e.after == undone.before {
			e.after = undone.after
		}
		return true
	}
	return false
}

// takeBack does what is left of one undo, noting each step in e.done as it is done.
func (s *Session) takeBack(e *undoEntry) (u Undone, err error) {
	// Said even when another program keeps the Workspace and nothing is tried.
	u = e.done
	u.Folder, u.Status, u.FollowUp = e.folder, e.status, e.followUp
	err = s.exclusively(func(tx *store.Store) error {
		u, err = s.takeBackIn(tx, e)
		return err
	})
	return u, err
}

func (s *Session) takeBackIn(tx *store.Store, e *undoEntry) (Undone, error) {
	if e.attach != nil && e.folder == "" {
		return s.undoAttach(tx, e)
	}
	u := &e.done
	u.Folder, u.Status, u.FollowUp = e.folder, e.status, e.followUp
	if e.attach != nil {
		u.Attached = &e.attach.slot
	}
	// Read the file itself: what the front end shows can lag behind another writer.
	now, err := tx.Rescan(e.folder)
	switch {
	case err != nil:
		return *u, err
	case now == nil:
		return Undone{Folder: e.folder, Status: e.status, FollowUp: e.followUp, Attached: u.Attached, Edit: e.edit != nil, Gone: true}, nil
	case e.edit != nil:
		// A meta.yml broken since is not what the Edit left, and PutEditBack says so.
		return s.undoEdit(tx, e)
	case now.Malformed != nil:
		return *u, now.Malformed
	case e.attach != nil:
		return s.undoAttach(tx, e)
	case e.movedOn(*now):
		return Undone{Folder: e.folder, Status: e.status, FollowUp: e.followUp, Changed: true}, nil
	}
	if e.followUp {
		err := tx.SetFollowedUp(e.folder, e.followedUp)
		u.Wrote = err == nil
		return *u, err
	}
	return s.undoMove(tx, e, *now)
}

// movedOn reports that another writer changed what e would put back: the undo would
// overwrite that.
func (e *undoEntry) movedOn(now store.Application) bool {
	switch {
	case e.followUp:
		return now.FollowedUp != e.recorded
	}
	return len(now.StatusLog) != e.after
}

// undoMove is takeBack for a move whose Application, now, is where it was left.
func (s *Session) undoMove(tx *store.Store, e *undoEntry, now store.Application) (Undone, error) {
	u := &e.done
	// A reason set since an earlier try failed is the Owner's newer one, and is kept.
	newerReason := e.statusBack && now.CloseReason != e.reasonThen
	if !e.statusBack {
		// A move back to Applied freezes nothing new. The sent/ this move made is set aside in
		// the same step, so that a later real Applied freezes what is really sent.
		// The copy that the move set aside comes back.
		wrote, err := tx.UndoMove(e.folder, e.status, s.now(), e.sent)
		if errors.Is(err, store.ErrSentChanged) {
			return Undone{Folder: e.folder, Status: e.status, Changed: true}, nil
		}
		if err != nil {
			return *u, err
		}
		u.Wrote, u.SentSetAside, e.statusBack, e.reasonThen = wrote, e.madeSent, true, now.CloseReason
		e.after++
	}
	if e.filterReason != "" && !u.FilterRestored {
		if err := tx.SetFilter(e.folder, e.filterReason, e.filterNote); err != nil {
			return *u, err
		}
		u.FilterRestored = true
	}
	if e.closeReason != "" && !u.CloseReasonRestored && !newerReason {
		if err := tx.SetCloseReason(e.folder, e.closeReason); err != nil {
			return *u, err
		}
		u.CloseReasonRestored = true
	}
	if e.booking != nil && !u.NextStepRestored && sameStep(now.NextStep, e.booking.after) {
		if err := tx.SetNextStep(e.folder, e.booking.before); err != nil {
			return *u, err
		}
		u.NextStepRestored = true
	}
	return *u, nil
}

// UndoCount is how many Undo calls have something to take back; a bulk move is one.
func (s *Session) UndoCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.undo)
}
