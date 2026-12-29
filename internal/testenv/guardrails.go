package testenv

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AllowGuardrails sets every AI guardrail of s's Workspace to Allow, as its Owner would, for
// a test of what a client's change does. One nobody set has the Owner asked first, which
// internal/mcp/tests/approvals_test.go covers.
func AllowGuardrails(t testing.TB, s *store.Store) {
	t.Helper()
	if err := AllowEveryChange(s); err != nil {
		t.Fatal(err)
	}
}

// AllowEveryChange is AllowGuardrails for a caller that has no test to fail. It starts no
// activity log, so a test finds only its own records there.
func AllowEveryChange(s *store.Store) error {
	modes := map[store.Guardrail]store.GuardrailMode{}
	for _, g := range store.Guardrails {
		modes[g] = store.GuardrailAllow
	}
	log := filepath.Join(s.Root(), store.ActivityFile)
	_, before := os.Stat(log)
	if err := s.SetGuardrailModes(modes); err != nil {
		return err
	}
	if !errors.Is(before, os.ErrNotExist) {
		return nil
	}
	// There is none when every mode was Allow already.
	if err := os.Remove(log); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
