package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The guards on the SQLite write path (changeWithSubmission). Public writes hold the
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

// retitle sets the title line to title.
func retitle(title string) func([]string) ([]string, error) {
	return func(lines []string) ([]string, error) {
		out := slices.Clone(lines)
		for i, line := range out {
			if strings.HasPrefix(line, "title: ") {
				out[i] = "title: " + title
			}
		}
		return out, nil
	}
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
	_, err = s.changeApplication(folder, func(lines []string) ([]string, error) {
		if _, err := other.changeApplication(folder, retitle("Theirs")); err != nil {
			return nil, err
		}
		return retitle("Mine")(lines)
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
	for name, rewrite := range map[string]func(string) string{
		"dropped": func(string) string { return "" },
		"altered": func(line string) string { return strings.Replace(line, "2026-09-24", "2026-09-01", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			_, err := s.changeApplication(folder, func(lines []string) ([]string, error) {
				var out []string
				for _, line := range lines {
					if strings.HasPrefix(line, "  - {status: Lead") {
						line = rewrite(line)
						if line == "" {
							out = append(out, "  - {status: Shortlisted, at: 2026-09-25}")
							continue
						}
					}
					out = append(out, line)
				}
				return out, nil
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
	shortlist := func(lines []string) ([]string, error) {
		return append(slices.Clone(lines), "  - {status: Shortlisted, at: 2026-09-25}"), nil
	}
	if _, err := s.changeApplication(folder, shortlist); !errors.Is(err, ErrSubmission) {
		t.Fatalf("Status change during a submission: %v, want ErrSubmission", err)
	}
	if a, err := s.Rescan(folder); err != nil || a.Status != StatusLead {
		t.Errorf("status = %v %v", a, err)
	}
	// A change that leaves the Status alone still goes through.
	if _, err := s.changeApplication(folder, retitle("Renamed")); err != nil {
		t.Fatal(err)
	}
}
