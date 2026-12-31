package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A commit can report an error and be kept all the same. Its sent copy is then the recorded one,
// so neither what a failed move nor what a failed Undo does after may take it away.
func TestAKeptCommitKeepsItsSentCopy(t *testing.T) {
	s, folder := lockBench(t)
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	r, err := s.Move(folder, StatusApplied, at)
	if err != nil || !r.MadeSent {
		t.Fatalf("Move = %+v, %v", r, err)
	}
	was, err := sentPrint(filepath.Join(folder, sentDir))
	if err != nil {
		t.Fatal(err)
	}
	same := func(dir string) {
		t.Helper()
		if now, err := sentPrint(filepath.Join(folder, dir)); err != nil || now != was {
			t.Errorf("%s has another copy or none: %v", dir, err)
		}
	}
	if moved, err := s.unpublishSent(folder, r, at); err != nil || !moved {
		t.Errorf("unpublishSent = %v, %v; want the move kept", moved, err)
	}
	same(sentDir)
	if _, err := s.UndoMove(folder, StatusDraft, at, s.SentAfter(folder, r)); err != nil {
		t.Fatal(err)
	}
	const undone = sentUndonePrefix + "2026-10-01"
	if kept, err := s.carriedBack(folder, sentRename{sentDir, undone}); err != nil || !kept {
		t.Errorf("carriedBack = %v, %v; want the Undo kept", kept, err)
	}
	same(undone)
	if _, err := os.Lstat(filepath.Join(folder, sentDir)); !os.IsNotExist(err) {
		t.Errorf("sent/ is back: %v", err)
	}
}
