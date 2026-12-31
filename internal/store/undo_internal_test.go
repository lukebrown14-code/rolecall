package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The change and what its Undo needs are one transaction: when the read after the change
// fails, the change is not there either, so a refusal is never of a change that landed.
func TestUndoableSavesNothingItCannotUndo(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	back, err := s.Undoable(func(s *Store) error {
		if err := s.SetTracks([]string{"SWE", "Data", "Design"}); err != nil {
			return err
		}
		_, err := s.tx.Exec("DROP TABLE paused_tracks")
		return err
	}, "changed since", "Design")
	if err == nil || back != nil {
		t.Fatalf("Undoable = %v, want the failed read", err)
	}
	if names, err := s.Tracks(); err != nil || len(names) != 2 {
		t.Errorf("Tracks = %v %v, want the two there were", names, err)
	}
}

// Only a change to the Sources needs the settings history, so damage to it stops no other.
func TestUndoableReadsTheHistoryOnlyForSources(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	if _, err := s.db.Exec("INSERT INTO preferences VALUES(?,'5') ON CONFLICT(name) DO UPDATE SET value='5'", settingsHistoryKey); err != nil {
		t.Fatal(err)
	}
	back, err := s.Undoable(func(s *Store) error { return s.SetTrackPaused("SWE", true) }, "changed since")
	if err != nil {
		t.Fatal(err)
	}
	if err := back(); err != nil {
		t.Error(err)
	}
	if paused, err := s.PausedTracks(); err != nil || len(paused) != 0 {
		t.Errorf("PausedTracks = %v, %v", paused, err)
	}
}

// An Undo that would not know all a Track held is never made.
func TestUndoableRefusesATrackItWasNotTold(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	back, err := s.Undoable(func(s *Store) error { return s.AddTrack("Design") }, "changed since")
	if names, _ := s.Tracks(); err == nil || back != nil || len(names) != 2 {
		t.Errorf("Undoable = %v and Tracks = %v", err, names)
	}
}

func TestRevertKeepsNullAndEmpty(t *testing.T) {
	t.Parallel()
	object := func(values ...any) map[string]any {
		out := map[string]any{}
		for i := 0; i < len(values); i += 2 {
			out[values[i].(string)] = values[i+1]
		}
		return out
	}
	was := object("rules", object("null", nil, "empty", object(), "age", "1", "theirs", "a"))
	left := object("rules", object("null", "5", "empty", object("a", "1"), "age", "2", "theirs", "a"))
	now := object("rules", object("null", "5", "empty", object("a", "1"), "age", "2", "theirs", "b", "new", nil))
	want := object("rules", object("null", nil, "empty", object(), "age", "1", "theirs", "b", "new", nil))
	if got, ok := Revert(was, left, now); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Revert = %v, %v, want %v", got, ok, want)
	}
}

func TestUndoableStillRefusesAChangeOverALaterOne(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	s, _ := lockBench(t)
	for _, random := range []string{"0", "1", "-1", "9223372036854775807", "(-9223372036854775807-1)"} {
		var id int64
		if err := s.db.QueryRow("SELECT " + strings.Replace(newTrackID, "random()", random, 1)).Scan(&id); err != nil || id < 1 || id >= 1<<53 {
			t.Errorf("random %s gives the id %d, %v", random, id, err)
		}
	}
}
