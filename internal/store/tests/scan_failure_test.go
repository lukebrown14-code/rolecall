package store_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	_ "modernc.org/sqlite"
)

// restartDatabase imports the restart fixture into SQLite and runs each statement on it.
func restartDatabase(t *testing.T, statements ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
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
	// A history that does not start at its first entry. One with no entry at all is what an
	// old Workspace's empty status_log imports as, and is a Lead.
	root := restartDatabase(t, "DROP TRIGGER immutable_update", "UPDATE status_history SET seq=seq+10")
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
	if _, ok := errors.AsType[*store.ParseError](apps[0].Malformed); !ok {
		t.Errorf("malformed = %#v", apps[0].Malformed)
	}
}
