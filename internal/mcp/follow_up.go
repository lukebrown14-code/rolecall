package mcp

import (
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// What `since` says the follow-up period counts from.
const (
	sinceLastChange = "last change"
	sinceFollowedUp = "followed_up"
)

// followUpOut is where a sent Application stands against the follow-up period, worked out
// by internal/schedule as the Desktop app does. It is never stored.
type followUpOut struct {
	Due    bool   `json:"due" jsonschema:"Follow-up due today"`
	DueOn  string `json:"due_on,omitempty" jsonschema:"the day it falls, or fell, due; absent while a next step holds it"`
	HeldBy string `json:"held_by,omitempty" jsonschema:"the next_step booked today or later that holds it: nothing is due while it stands"`
	From   string `json:"from" jsonschema:"the day the follow-up period counts from"`
	Since  string `json:"since" jsonschema:"what from is: last change (of Status) or followed_up"`
}

// followUpOf is nil for an Application that cannot be Follow-up due: one not Applied or
// Interviewing, one with no date to count from, or a malformed one.
func followUpOf(a store.Application, now time.Time, days int) *followUpOut {
	if a.Malformed != nil || !schedule.FollowUpStatus(a.Status) {
		return nil
	}
	from, ok := schedule.FollowUpFrom(a, now.Location())
	if !ok {
		return nil
	}
	out := &followUpOut{From: from.Format(time.DateOnly), Since: sinceLastChange}
	if schedule.FollowedUpLater(a, now.Location()) {
		out.Since = sinceFollowedUp
	}
	if schedule.NextStepBooked(a, now) {
		out.HeldBy = a.NextStep.At
		return out
	}
	if on, ok := schedule.FollowUpDueOn(a, now, days); ok {
		out.DueOn = on.Format(time.DateOnly)
	}
	out.Due = schedule.FollowUpDue(a, now, days)
	return out
}
