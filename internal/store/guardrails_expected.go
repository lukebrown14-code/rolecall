package store

import (
	"errors"
	"fmt"
)

// ErrGuardrailsChanged refuses a change to a Guardrail when the modes in force are no longer
// the ones the Owner was shown.
var ErrGuardrailsChanged = errors.New("an AI guardrail changed while you were deciding")

// SetGuardrailModesFrom is SetGuardrailModes for a change the Owner agreed to knowing what
// each Guardrail in change held, as was says. It checks the modes in force against was and
// writes in the same transaction, so a mode changed meanwhile, by another window or program,
// is never overwritten unseen: nothing is written, and the error is ErrGuardrailsChanged.
func (s *Store) SetGuardrailModesFrom(was, change map[Guardrail]GuardrailMode) error {
	if was == nil {
		was = map[Guardrail]GuardrailMode{}
	}
	return s.setGuardrailModes(was, change)
}

// guardrailsStillAre reports ErrGuardrailsChanged unless each Guardrail in change is in force
// at the mode was gives it.
func guardrailsStillAre(w workspace, was, change map[Guardrail]GuardrailMode) error {
	var err error
	if w.ParseErr != nil {
		err = &ParseError{Path: w.Path, Reason: w.ParseErr}
	}
	now := modesInForce(w, err)
	for g := range change {
		if now[g] != was[g] {
			return fmt.Errorf("%w: %s", ErrGuardrailsChanged, g.Name())
		}
	}
	return nil
}
