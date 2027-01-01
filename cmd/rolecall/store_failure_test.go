package main

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	_ "modernc.org/sqlite"
)

// sqliteExportWorkspace is exportWorkspace imported into SQLite, without the malformed
// record the import would refuse. Each statement then runs against its database.
func sqliteExportWorkspace(t *testing.T, statements ...string) string {
	t.Helper()
	root := exportWorkspace(t)
	if err := os.RemoveAll(filepath.Join(root, "jobs", "SWE", "bad")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(`{"tracks":["SWE"]}`+"\n"), 0o600); err != nil {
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

// A database the read cannot use fails the export: no file, no "malformed" records.
func TestExportFailsWhenTheDatabaseCannotBeRead(t *testing.T) {
	root := sqliteExportWorkspace(t, "DROP TABLE browser_submissions")
	out := filepath.Join(t.TempDir(), "out.json")
	var stdout, stderr bytes.Buffer
	err := exportCommand([]string{"--dir", root, "--format", "json", "--out", out}, &stdout, &stderr, testClock)
	if err == nil {
		t.Fatalf("export succeeded on an unreadable database; stderr %q", stderr.String())
	}
	if strings.Contains(err.Error()+stderr.String(), "meta.yml") {
		t.Errorf("blamed meta.yml for a database failure: %v %q", err, stderr.String())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("wrote the output file: %v", err)
	}
}

// One record the store cannot read is skipped and counted; the rest still export.
func TestExportSkipsOneUnreadableSQLiteRecord(t *testing.T) {
	root := sqliteExportWorkspace(t, "UPDATE applications SET closes='soon' WHERE folder='jobs/SWE/lead'")
	var stdout, stderr bytes.Buffer
	if err := exportCommand([]string{"--dir", root}, &stdout, &stderr, testClock); err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(&stdout).ReadAll()
	if err != nil || len(records) != 4 {
		t.Fatalf("records = %v %v", records, err)
	}
	if !strings.Contains(stderr.String(), "Skipped 1 Application") || strings.Contains(stderr.String(), "meta.yml") {
		t.Errorf("skip not reported, or blamed on meta.yml: %q", stderr.String())
	}
}

func TestDoctorFailsWhenApplicationsCannotBeRead(t *testing.T) {
	writeConfig(t, "")
	root := sqliteExportWorkspace(t, "DROP TABLE browser_submissions")
	err := runDoctor(root, false)
	if err == nil || !strings.Contains(err.Error(), "read Applications") {
		t.Fatalf("doctor on an unreadable database: %v", err)
	}
}

// A SQLite record's repeated Status entry is named by its folder: there is no meta.yml to
// edit, and its history cannot be edited.
func TestRepeatedStatusWarningNamesTheFolderInSQLite(t *testing.T) {
	root := t.TempDir()
	entry := store.StatusEntry{Status: store.StatusLead, At: "2026-01-01T09:00+00:00"}
	apps := []store.Application{{Folder: filepath.Join(root, "jobs", "SWE", "fern"), StatusLog: []store.StatusEntry{entry, entry}}}
	legacy := repeatedStatusWarnings(apps, root, false)
	sqlite := repeatedStatusWarnings(apps, root, true)
	if len(legacy) != 1 || !strings.Contains(legacy[0], "jobs/SWE/fern/meta.yml") {
		t.Errorf("legacy = %q", legacy)
	}
	if len(sqlite) != 1 || !strings.Contains(sqlite[0], "jobs/SWE/fern ") || strings.Contains(sqlite[0], "meta.yml") || strings.Contains(sqlite[0], "delete") {
		t.Errorf("sqlite = %q", sqlite)
	}
}

// Export never upgrades: on a database an older Rolecall wrote it says, in one line, to
// open the Workspace once, and writes nothing.
func TestExportAsksToUpgradeAnOlderDatabase(t *testing.T) {
	root := sqliteExportWorkspace(t, "PRAGMA user_version=1")
	out := filepath.Join(t.TempDir(), "out.csv")
	var stdout, stderr bytes.Buffer
	err := exportCommand([]string{"--dir", root, "--out", out}, &stdout, &stderr, testClock)
	if !errors.Is(err, store.ErrOlderWorkspace) || !strings.Contains(err.Error(), "Open the Workspace once in Rolecall") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("export on an older database: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("wrote the output file: %v", err)
	}
}
