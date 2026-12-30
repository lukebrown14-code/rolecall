package store_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestNotesUndoPreservesALaterEdit(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := filepath.Join(s.Root(), "jobs", "SWE", "orbit")
	original, err := s.ReadNotes(folder)
	if err != nil {
		t.Fatal(err)
	}
	before, first, err := s.AddNote(folder, "Call", "Discuss the role", original.Revision())
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := s.AddNote(folder, "Follow up", "Confirm a time", first)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutNotesBack(folder, before, first); !errors.Is(err, store.ErrNotesChanged) {
		t.Fatalf("stale undo returned %v, want ErrNotesChanged", err)
	}
	if got, err := s.ReadNotes(folder); err != nil || got.Revision() != second {
		t.Fatalf("later note changed after refused undo, err = %v", err)
	}
}
