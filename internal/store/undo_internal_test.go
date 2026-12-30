package store

import (
	"errors"
	"strings"
	"testing"
)

// The change and what its Undo needs are one transaction: when the read after the change
// fails, the change is not there either, so a refusal is never of a change that landed.
func TestUndoableSavesNothingItCannotUndo(t *testing.T) {
	s, _ := lockBench(t)
	back, err := s.Undoable(func(s *Store) error {
		if err := s.SetTracks([]string{"SWE", "Data", "Design"}); err != nil {
			return err
		}
		_, err := s.tx.Exec("INSERT INTO preferences VALUES(?,'5')", settingsHistoryKey)
		return err
	}, "changed since")
	if err == nil || back != nil {
		t.Fatalf("Undoable = %v, want the failed read", err)
	}
	if names, err := s.Tracks(); err != nil || len(names) != 2 {
		t.Errorf("Tracks = %v %v, want the two there were", names, err)
	}
}

func TestUndoableStillRefusesAChangeOverALaterOne(t *testing.T) {
	s, _ := lockBench(t)
	rev, err := s.WorkspaceRevision()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTrack("Design"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Expect(rev).Undoable(func(s *Store) error { return s.SetGate(GateLetterCap, "300") }, ""); !errors.Is(err, ErrWorkspaceChanged) {
		t.Errorf("Undoable = %v, want ErrWorkspaceChanged", err)
	}
}

// 0 stands for every Track in the indexes of the search preferences.
func TestANewTracksIDIsAboveZero(t *testing.T) {
	s, _ := lockBench(t)
	for _, random := range []string{"0", "1", "-1", "9223372036854775807", "(-9223372036854775807-1)"} {
		var id int64
		if err := s.db.QueryRow("SELECT " + strings.Replace(newTrackID, "random()", random, 1)).Scan(&id); err != nil || id < 1 || id >= 1<<53 {
			t.Errorf("random %s gives the id %d, %v", random, id, err)
		}
	}
}
