package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The guards on the SQLite write path (editRecord). Public writes hold the
// Workspace lock across read and update, so these call the unexported change directly to
// reach the state a second writer that skipped the lock would leave.

// sqliteFern opens the restart fixture as a SQLite Workspace and returns its one folder.
func sqliteFern(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, filepath.Join(root, "jobs/SWE/fern")
}

// retitle sets the title to title.
func retitle(title string) recordEdit {
	return func(r *applicationColumnsRow, _ Application) error { return r.set(keyTitle, title) }
}

func title(t *testing.T, s *Store, folder string) string {
	t.Helper()
	a, err := s.Rescan(folder)
	if err != nil || a == nil {
		t.Fatalf("rescan: %v %v", a, err)
	}
	return a.Title
}

// A change built on a read another writer has since replaced is refused, and the other
// writer's change stands.
func TestSQLiteStaleRevisionIsAConflict(t *testing.T) {
	s, folder := sqliteFern(t)
	other, err := OpenWorkspace(s.root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	_, err = s.editRecord(folder, "", func(r *applicationColumnsRow, was Application) error {
		if _, err := other.editRecord(folder, "", retitle("Theirs")); err != nil {
			return err
		}
		return retitle("Mine")(r, was)
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write: %v, want ErrConflict", err)
	}
	if got := title(t, s, folder); got != "Theirs" {
		t.Errorf("title = %q, want the other writer's", got)
	}
}

// An edit may only append to the Status history: one that drops or alters an entry is
// refused and the stored history is unchanged.
func TestSQLiteStatusHistoryRewriteIsRefused(t *testing.T) {
	for name, rewrite := range map[string]func([]StatusEntry) []StatusEntry{
		"dropped": func([]StatusEntry) []StatusEntry {
			return []StatusEntry{{Status: StatusShortlisted, At: "2026-09-25"}}
		},
		"altered": func(log []StatusEntry) []StatusEntry {
			log[0].At = "2026-09-01"
			return log
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			_, err := s.editRecord(folder, "", func(r *applicationColumnsRow, _ Application) error {
				r.history = rewrite(r.history)
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "Status history") {
				t.Fatalf("rewrite: %v", err)
			}
			a, err := s.Rescan(folder)
			if err != nil {
				t.Fatal(err)
			}
			if len(a.StatusLog) != 1 || a.StatusLog[0].At != "2026-09-24" || a.Status != StatusLead {
				t.Errorf("history = %v", a.StatusLog)
			}
		})
	}
}

// While a browser submission is open, the Status changes only with its attempt.
func TestSQLiteStatusChangeDuringSubmissionIsRefused(t *testing.T) {
	s, folder := sqliteFern(t)
	if err := os.Mkdir(filepath.Join(folder, outDir), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Resume.pdf", "Cover Letter.pdf"} {
		if err := os.WriteFile(filepath.Join(folder, outDir, name), []byte("%PDF-1.7\n"+name+"\n%%EOF"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"}); err != nil {
		t.Fatal(err)
	}
	shortlist := func(r *applicationColumnsRow, _ Application) error {
		r.history = append(r.history, StatusEntry{Status: StatusShortlisted, At: "2026-09-25"})
		return nil
	}
	if _, err := s.editRecord(folder, "", shortlist); !errors.Is(err, ErrSubmission) {
		t.Fatalf("Status change during a submission: %v, want ErrSubmission", err)
	}
	if a, err := s.Rescan(folder); err != nil || a.Status != StatusLead {
		t.Errorf("status = %v %v", a, err)
	}
	// A change that leaves the Status alone still goes through.
	if _, err := s.editRecord(folder, "", retitle("Renamed")); err != nil {
		t.Fatal(err)
	}
}

// A write changes only what it names: every other column keeps its stored value exactly,
// not the value its text form reads back as.
func TestSQLiteWriteKeepsOtherColumnsAsStored(t *testing.T) {
	s, folder := sqliteFern(t)
	stored := "caf\xe9 board" // not UTF-8: it reads as "caf� board"
	if _, err := s.applications.Exec("UPDATE applications SET source=?, pay_min=? WHERE folder=?", stored, 120000.5, s.relativePath(folder)); err != nil {
		t.Fatal(err)
	}
	if err := s.Patch(folder, map[string]string{keyTitle: "Retitled"}); err != nil {
		t.Fatal(err)
	}
	var source string
	var pay float64
	if err := s.applications.QueryRow("SELECT CAST(source AS BLOB),pay_min FROM applications WHERE folder=?", s.relativePath(folder)).Scan(&source, &pay); err != nil {
		t.Fatal(err)
	}
	if source != stored || pay != 120000.5 {
		t.Errorf("source = %q, pay_min = %v; want %q and 120000.5 as stored", source, pay, stored)
	}
	if got := title(t, s, folder); got != "Retitled" {
		t.Errorf("title = %q", got)
	}
}

// A write that names a key the record has no column for, or gives a key a value its rules
// refuse, is refused, and the record is as it was.
func TestSQLiteWriteRefusesWhatTheRecordCannotHold(t *testing.T) {
	for name, keys := range map[string]map[string]string{
		"an unknown key":   {"mood": "hopeful"},
		"a bad Fit":        {keyFit: "Superb"},
		"a bad flag":       {keyClosesUnclear: "maybe"},
		"a bad date":       {keyCloses: "2026-13-40"},
		"a bad followup":   {keyFollowedUp: "soon"},
		"a missing title":  {keyTitle: ""},
		"a bad applicants": {keyApplicants: "-3"},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			before, err := s.Rescan(folder)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Patch(folder, keys); err == nil {
				t.Fatalf("Patch(%v) was accepted", keys)
			}
			after, err := s.Rescan(folder)
			if err != nil {
				t.Fatal(err)
			}
			if after.Title != before.Title || after.Fit != before.Fit || after.Closes != before.Closes || after.Revision != before.Revision {
				t.Errorf("the refused write changed the record: %+v", after)
			}
		})
	}
}
