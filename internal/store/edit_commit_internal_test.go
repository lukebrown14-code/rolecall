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
	t.Parallel()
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

// An edit of the record and of the Interest, or of the Interest alone, is all made or not
// at all.
func TestAnInterestThatCannotBeSavedLeavesNothingOfTheEdit(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	high := RatingHigh
	for name, edit := range map[string]ApplicationEdit{
		"with the record": {Fields: map[string]string{"title": "Principal Engineer"}, Interest: &high},
		"alone":           {Interest: &high},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := s.db.Exec("CREATE TRIGGER refused BEFORE INSERT ON application_assessments BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
				t.Fatal(err)
			}
			was := title(t, s, folder)
			if _, err := s.EditApplication(folder, edit, "test"); err == nil {
				t.Fatal("the edit was made")
			}
			if got := title(t, s, folder); got != was {
				t.Errorf("title = %q, want %q", got, was)
			}
			if kept, err := s.ApplicationChanges(folder); err != nil || len(kept) != 0 {
				t.Errorf("%d versions kept (%v)", len(kept), err)
			}
			if _, err := s.db.Exec("DROP TRIGGER refused"); err != nil {
				t.Fatal(err)
			}
		})
	}
	before := commits(t, s)
	edit := ApplicationEdit{Fields: map[string]string{"title": "Staff Engineer"}, Interest: &high}
	if _, err := s.EditApplication(folder, edit, "test"); err != nil {
		t.Fatal(err)
	}
	if got := commits(t, s) - before; got != 1 {
		t.Errorf("an edit of both committed %d times, want once", got)
	}
	if a, err := s.Rescan(folder); err != nil || a.OwnerInterest != high || a.Title != "Staff Engineer" {
		t.Errorf("saved %+v (%v)", a, err)
	}
}
