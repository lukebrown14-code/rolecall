package store

import (
	"errors"
	"testing"
)

// A change the Owner agreed to for the modes it was shown is written only if they are still
// in force, and then all of it or none.
func TestSetGuardrailModesFromChecksAndWritesTogether(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	both := map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailAllow, GuardrailTracks: GuardrailAllow}
	storeGuardrails(t, s, `{"profile":"block","tracks":"ask"}`)

	// Tracks is no longer at the Block the Owner was shown, so Profile is not written either.
	err := s.SetGuardrailModesFrom(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock, GuardrailTracks: GuardrailBlock}, both)
	if !errors.Is(err, ErrGuardrailsChanged) {
		t.Fatalf("a change made on stale modes = %v, want ErrGuardrailsChanged", err)
	}
	if modes := modesOf(t, s); modes[GuardrailProfile] != GuardrailBlock || modes[GuardrailTracks] != GuardrailAsk {
		t.Errorf("a refused change left %v", modes)
	}

	// A Guardrail the Owner was not shown is not covered by the acceptance.
	if err := s.SetGuardrailModesFrom(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock}, both); !errors.Is(err, ErrGuardrailsChanged) {
		t.Errorf("a change to a mode never shown = %v, want ErrGuardrailsChanged", err)
	}
	if err := s.SetGuardrailModesFrom(nil, both); !errors.Is(err, ErrGuardrailsChanged) {
		t.Errorf("a change with nothing shown = %v, want ErrGuardrailsChanged", err)
	}

	if err := s.SetGuardrailModesFrom(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock, GuardrailTracks: GuardrailAsk}, both); err != nil {
		t.Fatal(err)
	}
	if modes := modesOf(t, s); modes[GuardrailProfile] != GuardrailAllow || modes[GuardrailTracks] != GuardrailAllow {
		t.Errorf("an agreed change left %v", modes)
	}
}

// What is in force for a value that cannot be read is Block, and that is what the Owner was
// shown, so replacing it is checked against Block.
func TestSetGuardrailModesFromTakesADamagedModeAsBlock(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	storeGuardrails(t, s, `{"profile":"open"}`)
	change := map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailAllow}
	if err := s.SetGuardrailModesFrom(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailAllow}, change); !errors.Is(err, ErrGuardrailsChanged) {
		t.Errorf("a damaged mode taken as Allow = %v, want ErrGuardrailsChanged", err)
	}
	if err := s.SetGuardrailModesFrom(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock}, change); err != nil {
		t.Fatal(err)
	}
	if got := modesOf(t, s)[GuardrailProfile]; got != GuardrailAllow {
		t.Errorf("Profile = %q", got)
	}
}

func TestSetGuardrailModesFromIsTheOwnersAlone(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	was := map[Guardrail]GuardrailMode{GuardrailProfile: guardrailUnset}
	err := s.AsHarness().SetGuardrailModesFrom(was, map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock})
	if !errors.Is(err, ErrGuardrailNotOwner) {
		t.Errorf("a client's Store = %v, want ErrGuardrailNotOwner", err)
	}
}
