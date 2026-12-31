package store_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	_ "modernc.org/sqlite"
)

// restartDatabase imports the restart fixture into SQLite and runs each statement on it.
func restartDatabase(t *testing.T, statements ...string) string {
	t.Helper()
	root := testenv.ImportedWorkspace(t, "raw:restart-workspace", func(dir string) error {
		return os.CopyFS(dir, os.DirFS("../../../fixtures/restart-workspace"))
	})
	if err := os.WriteFile(filepath.Join(root, ".rolecall-lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// A read the database cannot serve is a store failure, not a row of Malformed records.
func TestScanReturnsADatabaseFailure(t *testing.T) {
	t.Parallel()
	root := restartDatabase(t, "DROP TABLE browser_submissions")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if apps, err := s.Scan(); err == nil {
		t.Fatalf("Scan hid a database failure as %d records", len(apps))
	}
	if a, err := s.ScanFolder(filepath.Join(root, restartFolder)); err == nil {
		t.Fatalf("ScanFolder hid a database failure as %+v", a)
	}
}

// A record whose Status history is broken is one bad record: Scan still succeeds.
func TestScanReportsABrokenStatusHistoryAsOneRecord(t *testing.T) {
	t.Parallel()
	for name, statements := range map[string][]string{
		"does not start at its first entry": {"DROP TRIGGER immutable_update", "UPDATE status_history SET seq=seq+10"},
		// With no submitted files this would be what an old Workspace's empty status_log
		// imports as, a Lead. With them, a Lead would hide that the Application was sent.
		"lost, with submitted files": {"DROP TRIGGER immutable_delete", "DELETE FROM status_history",
			"INSERT OR IGNORE INTO application_sent_files SELECT id,folder||'/sent/resume.md',zeroblob(32) FROM applications"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := restartDatabase(t, statements...)
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			apps, err := s.Scan()
			if err != nil {
				t.Fatalf("Scan failed on one bad record: %v", err)
			}
			if len(apps) != 1 {
				t.Fatalf("apps = %d", len(apps))
			}
			one, err := s.ScanFolder(filepath.Join(root, restartFolder))
			if err != nil || one == nil {
				t.Fatalf("ScanFolder = %+v, %v", one, err)
			}
			for _, a := range []store.Application{apps[0], *one} {
				if _, ok := errors.AsType[*store.ParseError](a.Malformed); !ok {
					t.Errorf("malformed = %#v", a.Malformed)
				}
			}
			if _, err = s.AppendStatus(filepath.Join(root, restartFolder), store.StatusDismissed, time.Now()); err == nil {
				t.Error("a record with a broken history changed Status")
			}
		})
	}
}
