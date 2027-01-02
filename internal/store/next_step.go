package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// NextStep is what the Owner does next on an Application and when: "Phone screen" on
// 2026-12-03T10:30. At is YYYY-MM-DD or YYYY-MM-DDTHH:MM (local time, no zone).
type NextStep struct{ At, What string }

const (
	keyNextStep      = "next_step"
	keyContacts      = "contacts"
	keyLegacyContact = "contact"
	keyCloseReason   = "close_reason"
)

// NextStepDateTimeLayout is the time.Parse layout of a next_step at that names a time.
const NextStepDateTimeLayout = "2006-01-02T15:04"

var nextStepAt = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?$`)

// ValidNextStepAt reports whether s is YYYY-MM-DD or YYYY-MM-DDTHH:MM and a real date.
func ValidNextStepAt(s string) bool {
	if !nextStepAt.MatchString(s) {
		return false
	}
	layout := time.DateOnly
	if len(s) > len(time.DateOnly) {
		layout = NextStepDateTimeLayout
	}
	_, err := time.Parse(layout, s)
	return err == nil
}

// Day is the date part of At.
func (n NextStep) Day() string { return n.At[:min(len(n.At), len(time.DateOnly))] }

// Time is At as a clock time too, or "" for a date-only step.
func (n NextStep) Time() string {
	if len(n.At) > len(time.DateOnly)+1 {
		return n.At[len(time.DateOnly)+1:]
	}
	return ""
}

// readNextStep reads a next_step line's value (the text after "next_step:"). An empty
// value reads as no next step.
func readNextStep(raw string) (*NextStep, error) {
	if blank(raw) {
		return nil, nil
	}
	m, _, err := parseFlow(raw)
	if err != nil {
		return nil, err
	}
	at := m["at"]
	if !ValidNextStepAt(at) {
		return nil, errNextStepAt
	}
	return &NextStep{At: at, What: DisplayText(m["what"])}, nil
}

// SetNextStep writes next_step, or removes it when ns is nil.
func (s *Store) SetNextStep(folder string, ns *NextStep) error {
	if ns != nil && !ValidNextStepAt(ns.At) {
		return fmt.Errorf("invalid next_step at %q", ns.At)
	}
	return s.update(folder, func(r *applicationColumnsRow, _ Application) error {
		r.at, r.what = sql.NullString{}, sql.NullString{}
		if ns != nil {
			r.at = sql.NullString{String: ns.At, Valid: true}
			r.what = sql.NullString{String: strings.TrimSpace(ns.What), Valid: true}
		}
		return nil
	})
}

// clearKey is the edit that removes one scalar key.
func clearKey(key string) recordEdit {
	return func(r *applicationColumnsRow, _ Application) error { return r.set(key, "") }
}

// SetCloseReason records why an Application ended (no-response, after-screen,
// after-interview, salary, role-closed, took-offer, other, or the Owner's own words), or removes the
// key when reason is blank.
func (s *Store) SetCloseReason(folder, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return s.update(folder, clearKey(keyCloseReason))
	}
	return s.Patch(folder, map[string]string{keyCloseReason: reason})
}

// CloseReasonTookOffer is the close reason of a role the Owner left for another one.
const CloseReasonTookOffer = "took-offer"

// CloseReasons are the suggested close_reason values, in the order the move pop-up offers.
var CloseReasons = []string{"no-response", "after-screen", "after-interview", "salary", "role-closed", CloseReasonTookOffer, "other"}

// columns is what the applications table's next_at and next_what hold: NULL for no step.
func (n *NextStep) columns() (at, what any) {
	if n == nil {
		return nil, nil
	}
	return n.At, n.What
}
