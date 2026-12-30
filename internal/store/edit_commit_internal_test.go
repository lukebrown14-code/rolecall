package store

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// commits is SQLite's count of the transactions that have changed the database, from the
// file's header. Each one waits for the disk while the Workspace lock is held.
func commits(t *testing.T, s *Store) uint32 {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.Root(), databaseName))
	if err != nil {
		t.Fatal(err)
	}
	return binary.BigEndian.Uint32(data[24:28])
}

func TestAnEditAndTheVersionItReplacesAreOneTransaction(t *testing.T) {
	s, folder := lockBench(t)
	edit := ApplicationEdit{Fields: map[string]string{"title": "Principal Engineer"}}
	before := commits(t, s)
	if version, err := s.EditApplication(folder, edit, "test"); err != nil || version == 0 {
		t.Fatalf("version %d, %v", version, err)
	}
	if got := commits(t, s) - before; got != 1 {
		t.Errorf("an edit committed %d times, want once", got)
	}

	if _, err := s.db.Exec("CREATE TRIGGER refused BEFORE UPDATE ON applications BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
		t.Fatal(err)
	}
	kept, err := s.ApplicationChanges(folder)
	if err != nil {
		t.Fatal(err)
	}
	edit.Fields["title"] = "Staff Engineer"
	if _, err := s.EditApplication(folder, edit, "test"); err == nil {
		t.Fatal("the edit was made")
	}
	if after, err := s.ApplicationChanges(folder); err != nil || len(after) != len(kept) {
		t.Errorf("a refused edit left %d versions, want %d (%v)", len(after), len(kept), err)
	}
}
