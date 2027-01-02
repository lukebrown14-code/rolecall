package tracker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Session is one front end's moves, from when it starts until it exits: the move rules
// and the stack one undo takes from, which changes to attached files share. Every
// front end changes a Status through it, so the rules are kept in one place; what it says
// about the result, and any question it asks first, is the front end's own.
//
// A Session is safe for concurrent use. Each method holds one lock from its first read to
// its last change of the stack, so moves never interleave and the stack is in the order
// they were written. Undo takes whatever was written last, whichever caller wrote it. The
// lock covers this Session only. Each method also takes the Workspace lock, after its own, from
// its look at the folder to its last write, so another front end or an MCP server cannot come
// in between. An Editor can, which the store's conflict check is for.
//
// Methods taking a store.Application want it as the caller last read it, and use it only to
// tell whether the caller knew where the Application is. Each reads the folder again with
// the lock held and decides from that: what is allowed, whether the Documents are Ready and
// what an undo goes back to. One at another Status than the caller's is refused with a
// *ChangedError, so two requests made from the same read cannot both be carried out. The
// clock given to NewSession is only called with the lock held.
type Session struct {
	store *store.Store
	now   func() time.Time

	mu   sync.Mutex
	undo []undoEntry // newest last
}

// NewSession starts a Session over s with nothing to undo. A nil clock is time.Now.
func NewSession(s *store.Store, now func() time.Time) *Session {
	if now == nil {
		now = time.Now
	}
	return &Session{store: s, now: now}
}

// ErrNotDismissable reports a Dismiss of an Application that is no longer a Lead or Draft.
var ErrNotDismissable = errors.New("only Leads and Drafts can be dismissed")

// ErrNothingToCorrect reports a Correct of an Application that has only ever been a Lead.
var ErrNothingToCorrect = errors.New("there is no earlier Status to go back to")

// ErrNoFollowUp reports a follow-up on an Application that is not waiting for an answer.
var ErrNoFollowUp = errors.New("only Applied and Interviewing Applications take a follow-up")

// ChangedError refuses a change to an Application that is no longer at the Status the caller
// read it at, or whose folder is gone. Nothing was written to it; the caller reads it again.
type ChangedError struct {
	Folder string
	Status string // where it is now, or "" when its folder is gone
}

func (e *ChangedError) Error() string {
	now := "it is now " + e.Status
	if e.Status == "" {
		now = "its folder is gone"
	}
	return "the Application changed since it was read: " + now
}

// current is a as it is on disk now, or a *ChangedError when that is not where the caller
// saw it. A malformed one is refused as the store refuses it. The lock is held.
func (s *Session) current(a store.Application) (store.Application, error) {
	now, err := s.store.Rescan(a.Folder)
	switch {
	case err != nil:
		return store.Application{}, err
	case now == nil:
		return store.Application{}, &ChangedError{Folder: a.Folder}
	case now.Malformed != nil:
		return store.Application{}, now.Malformed
	case now.Status != a.Status:
		return store.Application{}, &ChangedError{Folder: a.Folder, Status: now.Status}
	}
	return *now, nil
}

// NotReadyError refuses a move to Applied while the Documents are not Ready (ADR-0004). The
// front end asks the Owner and, on a yes, makes the move again with Force.
type NotReadyError struct {
	// Missing is why, in words: "Resume PDF and Cover Letter PDF not built", or what
	// OutOfDate says, or both.
	Missing string
}

func (e *NotReadyError) Error() string { return "Documents are not Ready (" + e.Missing + ")" }

// notReady is the refusal for a.
func notReady(a store.Application) error {
	var missing []string
	if !a.ResumeBuilt && !a.ResumeAttachedPDF {
		missing = append(missing, resumePDF)
	}
	if !a.CoverLetterBuilt && !a.CoverLetterAttachedPDF && !a.ResumeOnly {
		missing = append(missing, coverLetterPDF)
	}
	var why []string
	if len(missing) > 0 {
		why = append(why, strings.Join(missing, " and ")+" not built")
	}
	if a.ResumeAttachmentOutOfDate && !a.ResumePDFReady() {
		why = append(why, "attached Resume PDF out of date")
	}
	if a.CoverLetterAttachmentOutOfDate && !a.CoverLetterPDFReady() && !a.ResumeOnly {
		why = append(why, "attached Cover Letter PDF out of date")
	}
	if old := OutOfDate(a); old != "" {
		why = append(why, old)
	}
	return &NotReadyError{Missing: strings.Join(why, "; ")}
}

// The built PDFs as a refusal names them.
const (
	resumePDF      = "Resume PDF"
	coverLetterPDF = "Cover Letter PDF"
)

// OutOfDate says which of the PDFs a needs are older than their documents, and what to do
// about it, or "" when none is. Such a PDF keeps the Documents from Ready, so a move to
// Applied is refused without Force: sent/ would keep new text beside a PDF of the old.
func OutOfDate(a store.Application) string {
	var old []string
	if a.ResumeOutOfDate && !a.ResumePDFReady() {
		old = append(old, resumePDF)
	}
	if a.CoverLetterOutOfDate && !a.CoverLetterPDFReady() && !a.ResumeOnly {
		old = append(old, coverLetterPDF)
	}
	if len(old) == 0 {
		return ""
	}
	again := "it"
	if len(old) > 1 {
		again = "them"
	}
	return strings.Join(old, " and ") + " out of date, so the AI client should build " + again + " again"
}

// NeedsForce reports a move the Owner is asked about first: to Applied without Ready
// Documents. A malformed Application is not asked about, so the store's error shows.
func NeedsForce(a store.Application, status string) bool {
	return status == store.StatusApplied && a.Status != status && a.Malformed == nil && a.Documents != store.DocsReady
}

// moveOrder is the order the targets from one Status are listed in.
type moveOrder struct {
	likely []string // the group of likely next steps
	then   []string // what leads the others, before the rest in the Status order
}

// MoveTargets is where an Application can move: every Status but its own, the likely next
// steps first. likely is how many of them those are, for a front end that sets the two
// groups apart. A Dismissed one leads with the Status it goes back to.
func MoveTargets(a store.Application) (targets []string, likely int) {
	order := map[string]moveOrder{
		store.StatusLead:         {[]string{store.StatusShortlisted, store.StatusDraft, store.StatusApplied}, []string{store.StatusDismissed}},
		store.StatusShortlisted:  {[]string{store.StatusDraft, store.StatusApplied}, []string{store.StatusLead, store.StatusDismissed}},
		store.StatusDraft:        {[]string{store.StatusApplied}, []string{store.StatusShortlisted, store.StatusLead, store.StatusDismissed}},
		store.StatusApplied:      {[]string{store.StatusInterviewing, store.StatusOffer, store.StatusRejected, store.StatusWithdrawn}, nil},
		store.StatusInterviewing: {[]string{store.StatusOffer, store.StatusRejected, store.StatusWithdrawn}, []string{store.StatusApplied}},
		store.StatusOffer:        {[]string{store.StatusAccepted, store.StatusWithdrawn, store.StatusRejected}, []string{store.StatusInterviewing}},
		store.StatusAccepted:     {[]string{store.StatusWithdrawn, store.StatusOffer}, nil},
		store.StatusRejected:     {[]string{store.StatusInterviewing, store.StatusApplied}, nil},
		store.StatusWithdrawn:    {[]string{store.StatusApplied, store.StatusInterviewing}, nil},
		store.StatusDismissed:    {[]string{statusBeforeDismissed(a.StatusLog)}, nil},
	}[a.Status]
	for _, s := range slices.Concat(order.likely, order.then, store.Statuses) {
		if s != a.Status && !slices.Contains(targets, s) {
			targets = append(targets, s)
		}
	}
	return targets, len(order.likely)
}

// statusBeforeDismissed is the Status the Owner restores to: the one before the last Dismissed
// entry of the log, skipping any run of Dismissed entries stacked at that point. A log with
// nothing earlier restores to Lead.
func statusBeforeDismissed(log []store.StatusEntry) string {
	i := len(log) - 1
	for i >= 0 && log[i].Status != store.StatusDismissed {
		i--
	}
	for i--; i >= 0; i-- {
		if log[i].Status != store.StatusDismissed {
			return log[i].Status
		}
	}
	return store.StatusLead
}

// MoveOptions is what a move can be given beyond its Status.
type MoveOptions struct {
	Force bool // move to Applied even when the Documents are not Ready
	// ApplicationID is the employer's reference, recorded in sent/. A move that makes no new
	// sent/ is refused with store.ErrNoNewSent.
	ApplicationID string
	// SentOn is the earlier day it was sent, YYYY-MM-DD, for a move to Applied. An undo leaves that
	// day out of every count, however late it is.
	SentOn string
	// NextStep, when not nil, sets or clears the booked next step along with the move, as the
	// Owner chose. An undo puts the earlier one back while the file still holds this choice.
	NextStep *NextStepChange
}

// Move moves a to status. On Applied it freezes sent/ first, so a failed copy moves
// nothing, and without Force it refuses Documents that are not Ready with a *NotReadyError.
// A result with Wrote false means a was already at status: nothing was written and there is
// nothing to undo. An error with Wrote true means the Status moved but o.NextStep was not
// written, or, when store.Made reports it, that all was written with a warning; the move can still be
// undone.
func (s *Session) Move(a store.Application, status string, o MoveOptions) (store.MoveResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, u, err := s.move(a, status, o)
	if r.Wrote {
		s.undo = append(s.undo, u)
	}
	return r, err
}

// CorrectTo is the Status a goes back to when the one it is at was recorded by mistake: the one
// before it that was no mistake, or Lead. ok is false for one that has only ever been a Lead.
func CorrectTo(a store.Application) (status string, ok bool) {
	status, _, ok = correctTo(a)
	return status, ok
}

// correctTo is CorrectTo, and whether the Application was sent once the mistake is left out.
func correctTo(a store.Application) (status string, sent, ok bool) {
	log := reporting.EffectiveLog(a.StatusLog)
	for len(log) > 0 && log[len(log)-1].Status == a.Status {
		log = log[:len(log)-1]
	}
	status = store.StatusLead
	if len(log) > 0 {
		status = log[len(log)-1].Status
	}
	sent = slices.ContainsFunc(log, func(e store.StatusEntry) bool { return store.SentStatus(e.Status) })
	return status, sent, status != a.Status
}

// Correct puts a back to CorrectTo, because its Status was recorded by mistake, and returns where
// it went. The history keeps the mistake and says so, and counts and dates leave it out, however
// old it is. Without that Status the Application may never have been sent: its sent/ is then set
// aside. Undo takes it back, like a move.
func (s *Session) Correct(a store.Application) (to string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.exclusively(func(tx *store.Store) error {
		now, err := s.current(a)
		if err != nil {
			return err
		}
		status, sent, ok := correctTo(now)
		if !ok {
			return ErrNothingToCorrect
		}
		wrote, undo, err := tx.CorrectStatus(now.Folder, status, now.Status, s.now(), !sent)
		if wrote {
			to = status
			s.undo = append(s.undo, undoneBy(now, status, undo))
		}
		return err
	})
	return to, err
}

// undoneBy is the entry that undoes a change of now, as it was before, to status.
func undoneBy(now store.Application, status string, sent store.SentUndo) undoEntry {
	u := undoEntry{folder: now.Folder, status: now.Status, before: len(now.StatusLog), after: len(now.StatusLog) + 1, sent: sent}
	if now.Filtered() && status != store.StatusDismissed {
		u.filterReason, u.filterNote = now.FilterReason, now.FilterNote
	}
	if store.ClosedStatus(now.Status) {
		u.closeReason = now.CloseReason
	}
	return u
}

// Dismiss moves a Lead or Draft to Dismissed, and refuses any other with ErrNotDismissable.
// Looking at the caller's Status is enough: Move refuses one that is elsewhere on disk.
func (s *Session) Dismiss(a store.Application) (store.MoveResult, error) {
	if !a.Unsent() {
		return store.MoveResult{}, ErrNotDismissable
	}
	return s.Move(a, store.StatusDismissed, MoveOptions{})
}

// exclusively runs change on a Store that has the Workspace to itself, so that no other
// program writes between what change reads and its last write. s.mu is held, and is taken first.
func (s *Session) exclusively(change func(*store.Store) error) error {
	return s.store.Exclusively(context.Background(), change)
}

// move reads a again, writes one move and returns the entry that undoes it, for the caller
// to stack. The lock is held.
func (s *Session) move(a store.Application, status string, o MoveOptions) (r store.MoveResult, u undoEntry, err error) {
	err = s.exclusively(func(tx *store.Store) error {
		r, u, err = s.moveIn(tx, a, status, o)
		return err
	})
	return r, u, err
}

func (s *Session) moveIn(tx *store.Store, a store.Application, status string, o MoveOptions) (store.MoveResult, undoEntry, error) {
	now, err := s.current(a)
	if err != nil {
		return store.MoveResult{}, undoEntry{}, err
	}
	if err := outcomeRefusal(now, status); err != nil {
		return store.MoveResult{}, undoEntry{}, err
	}
	if !o.Force && NeedsForce(now, status) {
		return store.MoveResult{}, undoEntry{}, notReady(now)
	}
	r, err := tx.MoveWith(now.Folder, status, s.now(), store.MoveDetails{ApplicationID: o.ApplicationID, SentOn: o.SentOn})
	if err != nil || !r.Wrote {
		return r, undoEntry{}, err
	}
	u := undoneBy(now, status, tx.SentAfter(now.Folder, r))
	u.madeSent = r.MadeSent
	if o.NextStep != nil {
		if err := tx.SetNextStep(now.Folder, o.NextStep.To); err != nil {
			return r, u, err
		}
		u.booking = &bookingChange{before: now.NextStep, after: o.NextStep.To}
	}
	return r, u, nil
}

// stopped is the failure err of one of several changes, with the warning of one made before it.
func stopped(err, warning error) error {
	if warning == nil {
		return err
	}
	return fmt.Errorf("%w. Before that: %v", err, warning) // not wrapped: err is not made
}

// SetCloseReason records one reason on every Application a move to Rejected or Withdrawn
// just closed. Asking is optional and follows the move, so it is no undo entry of its own:
// undoing the move takes the reason away again. apps may be as they were before that move:
// what counts is the Status on disk, and one that is neither Rejected nor Withdrawn now, or
// whose folder is gone, is skipped. It stops at the first failure, which a warning (store.Made) is
// not; the last warning is returned. written is the folders that took the reason, so with no error
// the rest of apps were skipped.
func (s *Session) SetCloseReason(apps []store.Application, reason string) (written []string, warning error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setCloseReason(apps, reason)
}

func (s *Session) setCloseReason(apps []store.Application, reason string) (written []string, warning error) {
	for _, a := range apps {
		err := s.exclusively(func(tx *store.Store) error {
			now, err := tx.Rescan(a.Folder)
			switch {
			case err != nil:
				return err
			case now == nil:
				return nil
			case now.Malformed != nil:
				return now.Malformed
			case !store.ClosedStatus(now.Status):
				return nil
			}
			if err := tx.SetCloseReason(a.Folder, reason); err != nil {
				return err
			}
			written = append(written, a.Folder)
			return nil
		})
		if store.Made(err) {
			warning = err
		} else if err != nil {
			return written, stopped(err, warning)
		}
	}
	return written, warning
}

// RecordFollowUp records that the Owner followed up today on an Applied or Interviewing
// Application, with no Status change, and can be undone like a move. A second one the same
// day writes nothing and reports false.
func (s *Session) RecordFollowUp(a store.Application) (recorded bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.recordFollowUp(a)
	if entry == nil {
		return false, err
	}
	s.undo = append(s.undo, *entry)
	return true, err
}

// recordFollowUp is RecordFollowUp with the undo left to the caller: nil when nothing was
// written. The lock is held.
func (s *Session) recordFollowUp(a store.Application) (entry *undoEntry, err error) {
	err = s.exclusively(func(tx *store.Store) error {
		now, err := s.current(a)
		if err != nil {
			return err
		}
		if !schedule.FollowUpStatus(now.Status) {
			return ErrNoFollowUp
		}
		today := store.Today(s.now()).Format(time.DateOnly)
		if now.FollowedUp == today {
			return nil
		}
		if err := tx.SetFollowedUp(now.Folder, today); err != nil {
			return err
		}
		entry = &undoEntry{folder: now.Folder, followUp: true, recorded: today, followedUp: now.FollowedUp}
		return nil
	})
	return entry, err
}
