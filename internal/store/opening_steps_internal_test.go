package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"

	"modernc.org/sqlite"
)

// These let the tests beside this file, which need testenv, reach into a first open. This
// package's own tests cannot import testenv.

// OpeningSteps are the steps of a first open, in order.
func OpeningSteps() []string { return openingSteps }

// OpeningHooks run as a Workspace is opened, or a copy published. An error fails what they run in.
type OpeningHooks struct {
	// Step runs at each step. at is the Workspace, or the name that a copy is about to get.
	Step func(at, step string) error
	// Sync runs in place of making each folder durable.
	Sync func(path string) error
}

// openingHooks are the OpeningHooks of each folder, so that tests can run side by side.
var openingHooks sync.Map

// inspectConnection observes the driver settings and leaves syncing enabled.
// Only sequential tests set it.
var inspectConnection func(sqlite.ExecQuerierContext, string)

func init() {
	hooksFor := func(path string) (hooks OpeningHooks, hooked bool) {
		for ; ; path = filepath.Dir(path) {
			if hooks, ok := openingHooks.Load(path); ok {
				return hooks.(OpeningHooks), true
			}
			if path == filepath.Dir(path) {
				return OpeningHooks{}, false
			}
		}
	}
	openingStep = func(at, step string) error {
		if hooks, _ := hooksFor(at); hooks.Step != nil {
			return hooks.Step(at, step)
		}
		return nil
	}
	// These tests open hundreds of Workspaces, so they do not wait for the disk each time. The
	// tests in the tests folder flush files and folders, dir_sync_*_test.go flushes real folders,
	// and the programs that cmd/rolecall/tests starts sync SQLite too.
	flushFolder = func(path string) error {
		if hooks, _ := hooksFor(path); hooks.Sync != nil {
			return hooks.Sync(path)
		}
		_, err := os.Stat(path)
		return err
	}
	flushFile = func(*os.File) error { return nil }
	probeDirectorySync = func(string) (bool, error) { return true, nil }
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
		if inspectConnection != nil {
			inspectConnection(conn, dsn)
			return nil
		}
		// It fails on a database that is damaged or locked, which is for the test to see.
		_, _ = conn.ExecContext(context.Background(), "PRAGMA synchronous=OFF", nil)
		return nil
	})
}

// HookOpening runs hooks for everything in the folder beside, until the next call for it.
func HookOpening(beside string, hooks OpeningHooks) { openingHooks.Store(beside, hooks) }

// Opened reports whether this Rolecall has marked root's database as opened.
func Opened(root string) (bool, error) {
	db, err := workspaceDB(root)
	if err != nil {
		return false, err
	}
	defer func(db *sql.DB) { _ = db.Close() }(db)
	opened, _, err := openedIn(db)
	return opened, err
}

// BackupAsFound saves the backup that a build with no upgrade step for root's database saves
// at its first open: whatever is wrong with the records is in it, and stops nothing.
func BackupAsFound(root string) error {
	s, err := openFolder(root, nil)
	if err != nil {
		return err
	}
	if s.db, err = workspaceDB(root); err != nil {
		return err
	}
	defer func(db *sql.DB) { _ = db.Close() }(s.db)
	version, err := databaseVersion(s.db)
	if err != nil {
		return err
	}
	_, err = s.backupWhole(version, false, nil)
	return err
}

// Unopen makes root's database as one that this Rolecall has never opened, at version.
func Unopen(root string, version int) error {
	statements := []string{"DELETE FROM preferences WHERE name LIKE 'first_open_backup%'", "PRAGMA application_id=0"}
	if version == 2 {
		// What the step from 2 to 3 adds.
		statements = append(statements, "DROP TABLE deleted_items", "PRAGMA user_version=2")
	}
	db, err := workspaceDB(root)
	if err != nil {
		return err
	}
	defer func(db *sql.DB) { _ = db.Close() }(db)
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

// AfterMigration runs after inside each upgrade of a database, once its step has written.
func AfterMigration(after func() error) (undo func()) {
	was := migrations
	migrations = nil
	for _, step := range was {
		migrations = append(migrations, func(s *Store, tx *sql.Tx) error {
			if err := step(s, tx); err != nil {
				return err
			}
			return after()
		})
	}
	return func() { migrations = was }
}
