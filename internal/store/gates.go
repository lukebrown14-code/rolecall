package store

import (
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

// SetGate checks a document gate value against the other gates and writes it to
// workspace.json. The value is text as typed: numbers only, cap above 0 and above the
// minimum, Key Skills minimum at most the maximum. A refused value returns the reason and
// writes nothing.
func (s *Store) SetGate(key, text string) error {
	return s.exclusively(func(s *Store) error {
		ws, err := s.Settings()
		if err != nil {
			return err
		}
		if ws.Err != nil {
			return ws.Err
		}
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || n < 0 {
			return errors.New("enter a whole number")
		}
		if err := checkGate(key, n, ws); err != nil {
			return err
		}
		return s.setWorkspaceKey(key, []byte(strconv.Itoa(n)))
	})
}

// checkGate is why the gate key does not take n beside the other gates of ws, or nil.
func checkGate(key string, n int, ws WorkspaceSettings) error {
	switch key {
	case GateResumePages:
		if err := CheckResumePageTarget(n); err != nil {
			return err
		}
	case GateLetterCap:
		if n <= 0 {
			return errors.New("the maximum words must be above 0")
		}
		if n <= ws.LetterWordMin {
			return fmt.Errorf("the maximum words must be above the minimum (%d)", ws.LetterWordMin)
		}
	case GateLetterMin:
		if n >= ws.LetterWordCap {
			return fmt.Errorf("the minimum words must be below the maximum (%d)", ws.LetterWordCap)
		}
	case GateSkillsMin:
		if n > ws.KeySkillsMax {
			return fmt.Errorf("Key Skills minimum must be at most the maximum (%d)", ws.KeySkillsMax)
		}
	case GateSkillsMax:
		if n < ws.KeySkillsMin {
			return fmt.Errorf("Key Skills maximum must be at least the minimum (%d)", ws.KeySkillsMin)
		}
	default:
		return fmt.Errorf("unknown gate %q", key)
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
