package tracker

import (
	"errors"
	"slices"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// BulkTargets is where several Applications can move together: each Status some of them is
// not already at, in the Status order. All at one Status, they have that Status's targets,
// restoring to where the first was. apps is not empty.
func BulkTargets(apps []store.Application) []string {
	if !slices.ContainsFunc(apps, func(a store.Application) bool { return a.Status != apps[0].Status }) {
		targets, _ := MoveTargets(apps[0])
		return targets
	}
	return slices.Clone(store.Statuses)
}

// BulkPlan is what moving several Applications to one Status would do, for a front end to
// show before it asks.
type BulkPlan struct {
	Apps     []store.Application // those that would move
	Skipped  int                 // left out: malformed, already there or, for Dismissed, not a Lead or Draft
	NotReady int                 // of Apps, those going to Applied without Ready Documents
}

// SkipWhy is why a bulk move of a to status would leave it out, in the words a front end
// shows, or "" when it would move. It is PlanBulk's rule in one place, for the one dialog
// that names each record and why it is skipped.
func SkipWhy(a store.Application, status string) string {
	switch {
	case a.Malformed != nil:
		return "can’t be read"
	case a.Status == status:
		return "already " + status
	}
	if err := outcomeRefusal(a, status); err != nil {
		return err.Error()
	}
	return ""
}

var ErrUnsentClose = errors.New("dismiss an unsent Application instead of closing it")

func outcomeRefusal(a store.Application, status string) error {
	switch {
	case store.ClosedStatus(status) && (a.Unsent() || a.Status == store.StatusDismissed) && !a.EverSent():
		return ErrUnsentClose
	case status == store.StatusDismissed && !a.Unsent():
		return ErrNotDismissable
	}
	return nil
}

// PlanBulk works out a bulk move of apps to status. Nothing is written.
func PlanBulk(apps []store.Application, status string) BulkPlan {
	var p BulkPlan
	for _, a := range apps {
		if SkipWhy(a, status) != "" {
			p.Skipped++
			continue
		}
		p.Apps = append(p.Apps, a)
		if NeedsForce(a, status) {
			p.NotReady++
		}
	}
	return p
}

// BulkMoved is one Application a bulk move reached, as the caller gave it, and its result.
type BulkMoved struct {
	App store.Application
	store.MoveResult
	// Changed says it was no longer where the caller read it, or its folder was gone, so it
	// was left alone (ChangedError).
	Changed bool
}

// MoveBulk moves every one of apps that PlanBulk would move to status, as one action: one
// Undo puts them all back. One that changed since the caller read it is passed over and
// marked Changed. Without force it moves none of them while any needs it, with a
// *NotReadyError. It stops at the first failure, returned with those reached before it,
// which stay moved and are still one undo. A move made with a warning (store.Made) is no failure:
// the rest are moved too, and the last warning is returned.
func (s *Session) MoveBulk(apps []store.Application, status string, force bool) (reached []BulkMoved, warning error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan := PlanBulk(apps, status)
	if status == store.StatusApplied && !force {
		// Look at them all before the first write, so the Owner is asked while none has moved.
		for _, a := range plan.Apps {
			if now, err := s.current(a); err == nil && NeedsForce(now, status) {
				return nil, notReady(now)
			}
		}
	}
	reached, undo, err := s.moveEach(plan.Apps, status, force, "")
	s.pushBulk(undo)
	return reached, err
}

// CloseBulk is MoveBulk to Rejected with why they ended, such as no response.
func (s *Session) CloseBulk(apps []store.Application, reason string) (reached []BulkMoved, warning error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reached, undo, err := s.moveEach(PlanBulk(apps, store.StatusRejected).Apps, store.StatusRejected, false, reason)
	s.pushBulk(undo)
	return reached, err
}

// RecordFollowUps records a follow-up today on each of apps, as one action, and returns those it
// recorded. One that takes none, or has one today, is passed over. It stops at the first failure.
func (s *Session) RecordFollowUps(apps []store.Application) (recorded []store.Application, warning error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var undo []undoEntry
	defer func() { s.pushBulk(undo) }()
	for _, a := range apps {
		entry, err := s.recordFollowUp(a)
		var changed *ChangedError
		if errors.Is(err, ErrNoFollowUp) || errors.As(err, &changed) {
			continue
		}
		if store.Made(err) {
			warning = err
		} else if err != nil {
			return recorded, stopped(err, warning)
		}
		if entry != nil {
			recorded, undo = append(recorded, a), append(undo, *entry)
		}
	}
	return recorded, warning
}

// pushBulk stacks the changes of one action as one undo. The lock is held.
func (s *Session) pushBulk(undo []undoEntry) {
	if len(undo) > 1 {
		undo = []undoEntry{{bulk: undo}}
	}
	s.undo = append(s.undo, undo...)
}

// moveEach moves every one of apps, and records reason as why each closed when it is not "".
// The lock is held.
func (s *Session) moveEach(apps []store.Application, status string, force bool, reason string) (reached []BulkMoved, undo []undoEntry, warning error) {
	for _, a := range apps {
		r, u, err := s.move(a, status, MoveOptions{Force: force})
		var changed *ChangedError
		if errors.As(err, &changed) {
			reached = append(reached, BulkMoved{App: a, Changed: true})
			continue
		}
		if store.Made(err) {
			warning = err
		} else if err != nil {
			return reached, undo, stopped(err, warning)
		}
		reached = append(reached, BulkMoved{App: a, MoveResult: r})
		if !r.Wrote {
			continue
		}
		undo = append(undo, u)
		if reason == "" {
			continue
		}
		if _, err := s.setCloseReason([]store.Application{a}, reason); store.Made(err) {
			warning = err
		} else if err != nil {
			return reached, undo, stopped(err, warning)
		}
	}
	return reached, undo, warning
}
