package store

import "database/sql"

// OpeningSteps are the steps of a first open, in order, for the tests beside this file that
// need testenv, which this package's own tests cannot import.
func OpeningSteps() []string { return openingSteps }

// AtOpeningStep runs at as each step of a first open is reached. An error fails that step.
func AtOpeningStep(at func(step string) error) { openingStep = at }

// SyncingDir runs at before each folder is made durable. An error stands in for a failure.
func SyncingDir(at func(path string) error) { syncingDir = at }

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
