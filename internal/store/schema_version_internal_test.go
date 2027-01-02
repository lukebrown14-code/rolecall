package store

import (
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The schema version ladder (schema_version.go). Each prior shape is made from a current
// database by undoing what an upgrade added, then stamped with the version it had.

// currentDatabase imports the restart fixture, closes it and returns its root.
func currentDatabase(t *testing.T) string {
	t.Helper()
	root := copyRestartImported(t)
	forgetSetupBackups(t, root)
	return root
}

// forgetSetupBackups removes what importing a fixture saved, so a test counts only the
// backups of what it does next.
func forgetSetupBackups(t *testing.T, root string) {
	t.Helper()
	for _, backup := range backupsOf(t, root) {
		if err := os.RemoveAll(backup); err != nil {
			t.Fatal(err)
		}
	}
}

func execAll(t *testing.T, root string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, databaseName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func versionOf(t *testing.T, root string) int {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, databaseName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	v, err := databaseVersion(db)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func hasTable(t *testing.T, root, name string) bool {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, databaseName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var found bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=?)", name).Scan(&found); err != nil {
		t.Fatal(err)
	}
	return found
}

// The shapes a version-1 database has had, each older one built on the one after it.
var (
	// f10a597, the first release with the shared database: today's tables, version 1.
	shapeF10a597 = slices.Concat(newFormTables, []string{oldSkipShape, "DROP TABLE deleted_items", "PRAGMA user_version=1"})
	// Before onboarding and Track settings.
	shapeBeforeSettings = append(slices.Clip(shapeF10a597),
		"DROP TABLE interview_answers", "DROP TABLE onboarding", "DROP TABLE resume_sources",
		"DROP TABLE paused_tracks", "DROP TABLE track_positioning", "DROP TABLE search_preferences",
		"DROP TABLE skipped_ads", "DROP TABLE discovery_thresholds")
	// Before events, assessments, submissions, attachments and the cover letter rule.
	shapeBeforeEvents = append(slices.Clip(shapeBeforeSettings),
		"DROP TABLE browser_submissions", "DROP TABLE application_assessments",
		"DROP TABLE interview_preparation", "DROP TABLE application_event_revisions",
		"DROP TABLE application_events",
		"ALTER TABLE document_versions DROP COLUMN attachment_name",
		"ALTER TABLE applications DROP COLUMN cover_letter_requirement")
	// Before Shortlisted and Accepted were Statuses.
	shapeNarrowHistory = append(slices.Clip(shapeBeforeEvents),
		"DROP TRIGGER immutable_update", "DROP TRIGGER immutable_delete",
		"ALTER TABLE status_history RENAME TO wide_history",
		strings.NewReplacer("'Shortlisted',", "", "'Accepted',", "").Replace(applicationHistorySchema),
		"INSERT INTO status_history SELECT * FROM wide_history", "DROP TABLE wide_history")
)

// A writer upgrades a database of each earlier shape to the current version, and the
// result reads and accepts what the latest shape allows.
func TestEveryPriorShapeUpgrades(t *testing.T) {
	t.Parallel()
	for name, shape := range map[string][]string{
		"f10a597": shapeF10a597, "before settings": shapeBeforeSettings,
		"before events": shapeBeforeEvents, "narrow history": shapeNarrowHistory,
	} {
		t.Run(name, func(t *testing.T) {
			root := currentDatabase(t)
			execAll(t, root, shape...)
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if v, err := databaseVersion(s.db); err != nil || v != schemaVersion {
				t.Fatalf("version = %d %v, want %d", v, err, schemaVersion)
			}
			if err := checkDatabase(s.db, false); err != nil {
				t.Fatal(err)
			}
			apps, err := s.Scan()
			if err != nil || len(apps) != 1 || apps[0].Malformed != nil {
				t.Fatalf("scan = %+v %v", apps, err)
			}
			if _, err := s.Onboarding(); err != nil {
				t.Errorf("onboarding: %v", err)
			}
			if _, err := s.db.Exec("INSERT INTO status_history SELECT application_id,2,'Shortlisted','2026-09-25',0,NULL FROM status_history"); err != nil {
				t.Errorf("Shortlisted refused after upgrade: %v", err)
			}
			if _, err := s.db.Exec("UPDATE status_history SET status='Accepted'"); err == nil {
				t.Error("Status history is mutable after upgrade")
			}
		})
	}
}

// A step that fails leaves the database as it was: version and shape.
func TestAFailedUpgradeStepChangesNothing(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	execAll(t, root, append(slices.Clip(shapeBeforeEvents), "UPDATE applications SET folder='../outside/x/y'")...)
	if s, err := OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("upgraded a database with an invalid Application path")
	}
	if v := versionOf(t, root); v != 1 {
		t.Errorf("version = %d after a failed step, want 1", v)
	}
	if hasTable(t, root, "browser_submissions") || hasTable(t, root, "onboarding") {
		t.Error("a failed step kept part of its change")
	}
}

// Once upgraded, a database is trusted by its version: reopening runs no step, so a
// table dropped since stays dropped.
func TestReopeningRunsNoStep(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	execAll(t, root, shapeF10a597...)
	for range 2 {
		s, err := OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		if v := versionOf(t, root); v != schemaVersion {
			t.Fatalf("version = %d", v)
		}
	}
	execAll(t, root, "DROP TABLE paused_tracks")
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if hasTable(t, root, "paused_tracks") {
		t.Error("reopening reran an upgrade step")
	}
}

// A new import starts at the current version: it needs no step.
func TestANewImportIsCurrent(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	if v := versionOf(t, root); v != schemaVersion {
		t.Errorf("version = %d, want %d", v, schemaVersion)
	}
}

// A database newer than this build is refused by a writer and by inspection.
func TestANewerDatabaseIsRefused(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	execAll(t, root, "PRAGMA user_version="+strconv.Itoa(schemaVersion+1))
	if s, err := OpenWorkspace(root); !errors.Is(err, ErrNewerWorkspace) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("writer: %v", err)
	}
	if s, err := Open(root); !errors.Is(err, ErrNewerWorkspace) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("inspection: %v", err)
	}
	if v := versionOf(t, root); v != schemaVersion+1 {
		t.Errorf("version changed to %d", v)
	}
}

// A program that was open while a newer Rolecall upgraded the database stops writing, to the
// database and to files, until it is restarted.
func TestAnOpenStoreStopsWritingAfterAnUpgrade(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	apps, err := s.Scan()
	if err != nil || len(apps) == 0 {
		t.Fatalf("Scan = %d Applications, %v", len(apps), err)
	}
	if err := s.SetSearchArea([]string{"Before"}, RemoteNo); err != nil {
		t.Fatalf("a write before the upgrade: %v", err)
	}
	execAll(t, root, "PRAGMA user_version="+strconv.Itoa(schemaVersion+1))

	if err := s.SetSearchArea([]string{"After"}, RemoteNo); !errors.Is(err, ErrUpgradedWhileOpen) {
		t.Errorf("a settings write: %v, want ErrUpgradedWhileOpen", err)
	}
	ran := false
	if err := s.Exclusively(t.Context(), func(*Store) error { ran = true; return nil }); !errors.Is(err, ErrUpgradedWhileOpen) || ran {
		t.Errorf("Exclusively: %v, ran %t; want it refused before the change runs", err, ran)
	}
	if err := s.EnsureNotes(apps[0].Folder); !errors.Is(err, ErrUpgradedWhileOpen) {
		t.Errorf("a file write: %v, want ErrUpgradedWhileOpen", err)
	}
	if ws, err := s.Settings(); err != nil || len(ws.Places) != 1 || ws.Places[0] != "Before" {
		t.Errorf("Places = %v, %v; want the ones saved before the upgrade", ws.Places, err)
	}
}

// Inspection never upgrades: an older database is refused with what to do, and kept.
func TestInspectionRefusesAnOlderDatabase(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	execAll(t, root, shapeF10a597...)
	s, err := Open(root)
	if !errors.Is(err, ErrOlderWorkspace) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("inspection: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if !strings.Contains(err.Error(), "Open the Workspace once in Rolecall") {
		t.Errorf("message = %v", err)
	}
	if v := versionOf(t, root); v != 1 {
		t.Errorf("version changed to %d", v)
	}
}

func TestSkippedAdsUpgradeFromVersion3(t *testing.T) {
	t.Parallel()
	root := populated(t)
	execAll(t, root, append(slices.Clone(newFormTables), oldSkipShape, "PRAGMA user_version=3")...)
	before, files := databaseContents(t, root), ownerFiles(t, root)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	ad := SkippedAd{Track: "SWE", URL: "https://example.test/jobs/1", Company: "Fern", Title: "Engineer"}
	got, err := s.DiscoverySkip(ad, "An ad.")
	if err != nil || got != (SkippedAd{Track: "SWE", AdKey: skipKey(ad.URL, "", "", ""), Reason: "too junior"}) {
		t.Fatalf("legacy skip = %+v, %v", got, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, root) != schemaVersion || !maps.Equal(files, ownerFiles(t, root)) {
		t.Fatal("upgrade failed or changed files")
	}
	backups := backupsOf(t, root)
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err = RestoreBackup(backups[0], restored); err != nil {
		t.Fatal(err)
	}
	if versionOf(t, restored) != 3 || !maps.Equal(before, databaseContents(t, restored)) {
		t.Fatal("backup did not restore version 3 intact")
	}
	execAll(t, root, append(slices.Clone(newFormTables), oldSkipShape)...)
	if !maps.Equal(before, databaseContents(t, root)) {
		t.Fatal("upgrade changed existing data or definitions")
	}
}
