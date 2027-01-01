package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	before, err := s.sentStateOf(folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UndoMove(folder, StatusDraft, at, s.SentAfter(folder, r)); err != nil {
		t.Fatal(err)
	}
	const undone = sentUndonePrefix + "2026-10-01"
	if kept, err := s.carriedBack(folder, before, before.renamed(sentRename{sentDir, undone}).moved(StatusDraft, nil), sentRename{sentDir, undone}); err != nil || !kept {
		t.Errorf("carriedBack = %v, %v; want the Undo kept", kept, err)
	}
	same(undone)
	if _, err := os.Lstat(filepath.Join(folder, sentDir)); !os.IsNotExist(err) {
		t.Errorf("sent/ is back: %v", err)
	}
}

// Only the exact packet with its Status is a move that was made.
func TestAMoveCountsOnlyWhenAllOfItIsRecorded(t *testing.T) {
	s, folder := lockBench(t)
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	was, err := s.sentStateOf(folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(folder, StatusApplied, at); err != nil {
		t.Fatal(err)
	}
	packet, err := readSent(filepath.Join(folder, sentDir))
	if err != nil {
		t.Fatal(err)
	}
	other := map[string]frozenFile{}
	for name := range packet {
		other[name] = frozenFile{}
	}
	for name, tc := range map[string]struct {
		want sentState
		made bool
	}{
		"the move":       {was.moved(StatusApplied, packet), true},
		"another packet": {was.moved(StatusApplied, other), false},
		"another Status": {was.moved(StatusDraft, packet), false},
		"two entries":    {was.moved(StatusDraft, nil).moved(StatusApplied, packet), false},
	} {
		if made, err := s.committed(folder, tc.want); err != nil || made != tc.made {
			t.Errorf("%s: committed = %v, %v", name, made, err)
		}
	}
}

// unflushed is the OS with a disk that cannot confirm folder.
type unflushed struct {
	osFiles
	folder string
}

var errUnflushed = errors.New("injected flush failure")

func (f unflushed) SyncDir(path string) error {
	if path == f.folder {
		return errUnflushed
	}
	return nil
}

// A repair at opening that the disk does not confirm is told to the Owner.
func TestARepairThatIsNotOnDiskIsReported(t *testing.T) {
	s, folder := lockBench(t)
	if _, err := s.Move(folder, StatusApplied, time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(folder, sentDir), filepath.Join(folder, sentUndonePrefix+"2026-10-02")); err != nil {
		t.Fatal(err)
	}
	was := s.files
	s.files = unflushed{folder: folder}
	s.checkAllSent()
	s.files = was
	if notes := strings.Join(s.NewPrivacyNotes(), "\n"); !strings.Contains(notes, errUnflushed.Error()) {
		t.Errorf("notes = %q", notes)
	}
	if _, err := s.ReadText(folder, sentDir+"/"+jdFile); err != nil {
		t.Error(err)
	}
}
