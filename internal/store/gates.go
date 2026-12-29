package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Gate keys in workspace.json, as the build reads them.
const (
	GateResumePages = "resumePageTarget"
	GateLetterCap   = "letterWordCap"
	GateLetterMin   = "letterWordMin"
	GateSkillsMin   = "keySkillsMin"
	GateSkillsMax   = "keySkillsMax"
)

// SetGate checks a document gate value against the other gates and writes it.
func (s *Store) SetGate(key, text string) error {
	return s.SetGates(map[string]string{key: text})
}

// SetGates checks the document gates given, as they will stand together, and writes them in
// one step, so a minimum and its maximum can move past each other's old value. Values are
// text as typed: whole numbers, the letter maximum above its minimum, the Key Skills minimum
// at most the maximum. A refused value returns the reason and writes nothing.
func (s *Store) SetGates(texts map[string]string) error {
	return s.exclusively(func(s *Store) error {
		ws, err := s.Settings()
		if err != nil {
			return err
		}
		if ws.Err != nil {
			return ws.Err
		}
		values := map[string]json.RawMessage{}
		for key, text := range texts {
			field := ws.gate(key)
			if field == nil {
				return fmt.Errorf("unknown gate %q", key)
			}
			n, err := strconv.Atoi(strings.TrimSpace(text))
			if err != nil || n < 0 {
				return errors.New("enter a whole number")
			}
			*field = n
			values[key] = json.RawMessage(strconv.Itoa(n))
		}
		if err := ws.checkGates(texts); err != nil {
			return err
		}
		return s.changeSettings(values)
	})
}

// gate is where a gate's value is held, or nil for a key that is not one.
func (ws *WorkspaceSettings) gate(key string) *int {
	switch key {
	case GateResumePages:
		return &ws.ResumePageTarget
	case GateLetterCap:
		return &ws.LetterWordCap
	case GateLetterMin:
		return &ws.LetterWordMin
	case GateSkillsMin:
		return &ws.KeySkillsMin
	case GateSkillsMax:
		return &ws.KeySkillsMax
	}
	return nil
}

// checkGates says why the gates as they now stand cannot be saved. Only the ones being
// changed are checked, so an old value never blocks an unrelated save.
func (ws *WorkspaceSettings) checkGates(changed map[string]string) error {
	has := func(key string) bool { _, ok := changed[key]; return ok }
	if has(GateResumePages) {
		if err := CheckResumePageTarget(ws.ResumePageTarget); err != nil {
			return err
		}
	}
	if has(GateLetterCap) && ws.LetterWordCap <= 0 {
		return errors.New("the maximum words must be above 0")
	}
	if (has(GateLetterCap) || has(GateLetterMin)) && ws.LetterWordMin >= ws.LetterWordCap {
		if has(GateLetterCap) {
			return fmt.Errorf("the maximum words must be above the minimum (%d)", ws.LetterWordMin)
		}
		return fmt.Errorf("the minimum words must be below the maximum (%d)", ws.LetterWordCap)
	}
	if (has(GateSkillsMin) || has(GateSkillsMax)) && ws.KeySkillsMin > ws.KeySkillsMax {
		if has(GateSkillsMax) {
			return fmt.Errorf("Key Skills maximum must be at least the minimum (%d)", ws.KeySkillsMin)
		}
		return fmt.Errorf("Key Skills minimum must be at most the maximum (%d)", ws.KeySkillsMax)
	}
	return nil
}

// CheckResumePageTarget validates saved targets and single-build overrides.
func CheckResumePageTarget(pages int) error {
	if pages < 1 || pages > 10 {
		return errors.New("enter a page target from 1 to 10")
	}
	return nil
}
