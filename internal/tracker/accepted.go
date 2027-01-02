package tracker

import (
	"cmp"
	"slices"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Ending is what accepting a job does to the rest of the search: every other Application saved
// by that day stops asking for anything. The zero value is a search still going.
type Ending struct {
	Won store.Application
	on  time.Time
	loc *time.Location
}

// EndingFor finds the job the Owner accepted, the latest when there are several.
func EndingFor(apps []store.Application, now time.Time) Ending {
	var e Ending
	for _, a := range apps {
		if a.Malformed != nil || a.Status != store.StatusAccepted {
			continue
		}
		if on, ok := store.LocalDay(EntryAt(schedule.LastChange(a)), now.Location()); ok && on.After(e.on) {
			e = Ending{Won: a, on: on, loc: now.Location()}
		}
	}
	return e
}

// Accepted reports that a job was accepted.
func (e Ending) Accepted() bool { return !e.on.IsZero() }

// Over reports that a was part of the search that ended: still open, and saved by the day the
// job was accepted. One saved later belongs to a new search.
func (e Ending) Over(a store.Application) bool {
	if !e.Accepted() || a.Malformed != nil || a.Status == store.StatusAccepted || !schedule.OpenStatus(a.Status) {
		return false
	}
	saved, ok := store.LocalDay(added(a), e.loc)
	return ok && !saved.After(e.on)
}

// Left is what the search left open: those sent, which still expect to hear from the Owner, the
// furthest along first, and those never sent.
func (e Ending) Left(apps []store.Application) (sent, unsent []store.Application) {
	for _, a := range apps {
		switch {
		case !e.Over(a):
		case a.Unsent():
			unsent = append(unsent, a)
		default:
			sent = append(sent, a)
		}
	}
	slices.SortStableFunc(sent, func(a, b store.Application) int {
		return cmp.Or(slices.Index(store.Statuses, b.Status)-slices.Index(store.Statuses, a.Status), byCompany(a, b))
	})
	slices.SortStableFunc(unsent, byCompany)
	return sent, unsent
}

// CloseSearch withdraws the sent ones, as the Owner took another offer, and dismisses the
// rest, as one action: one Undo puts them all back. It stops at the first failure, as MoveBulk
// does.
func (s *Session) CloseSearch(sent, unsent []store.Application) (reached []BulkMoved, warning error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var undo []undoEntry
	defer func() { s.pushBulk(undo) }()
	for _, part := range []struct {
		apps           []store.Application
		status, reason string
	}{{sent, store.StatusWithdrawn, store.CloseReasonTookOffer}, {unsent, store.StatusDismissed, ""}} {
		moved, entries, err := s.moveEach(PlanBulk(part.apps, part.status).Apps, part.status, false, part.reason)
		reached, undo = append(reached, moved...), append(undo, entries...)
		if store.Made(err) {
			warning = err
		} else if err != nil {
			return reached, stopped(err, warning)
		}
	}
	return reached, warning
}
