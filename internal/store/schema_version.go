package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// The database schema version is SQLite's user_version (ADR-0018). A writer opening the
// Workspace runs, in order, each step in migrations the database has not had; each step
// runs once, in one transaction that also advances the version. Readers rely on the
// version alone: they never look for tables or columns to guess a shape.
//
// legacyVersion is every database written before the ladder (f10a597 and earlier builds),
// whatever shape it has. Its one step finds that shape once.
const legacyVersion = 1

// schemaVersion is the version this build writes and reads.
var schemaVersion = legacyVersion + len(migrations)

// additiveVersion is the version from which each step only adds empty tables or columns. Such a
// step leaves every record as it was, so a Workspace whose files have drifted from its records
// still opens, as it did in the release that wrote it. A step to a later version that changes
// what is there must raise this.
const additiveVersion = 5

// ErrNewerWorkspace reports a database a newer Rolecall has upgraded. This build cannot
// read it safely, so it neither reads nor writes it.
var ErrNewerWorkspace = errors.New("rolecall.sqlite was written by a newer Rolecall")

// ErrOlderWorkspace reports a database a writer has not upgraded yet. Inspection (doctor,
// export) never upgrades, so it asks the Owner to open the Workspace first.
var ErrOlderWorkspace = errors.New("rolecall.sqlite is from an older Rolecall")

// migrations[i] takes a database from version legacyVersion+i to legacyVersion+i+1.
// Append a step for each schema change; never edit or reorder one that has shipped. A new
// import already has the current shape and starts at schemaVersion.
var migrations = []func(*Store, *sql.Tx) error{
	(*Store).upgradeLegacyShape, // 1 → 2
	(*Store).createDeletedItems, // 2 → 3
	(*Store).upgradeSkippedAds,  // 3 → 4
	(*Store).createFormRecords,  // 4 → 5
	(*Store).addOffer,           // 5 → 6
}

// ErrUpgradedWhileOpen refuses a write from a Rolecall that was already running when a newer
// one upgraded the database. Only a restart loads the new program.
var ErrUpgradedWhileOpen = errors.New("a newer Rolecall has upgraded this Workspace, so nothing was changed; quit and reopen Rolecall, or reconnect it in your AI client")

// refuseIfUpgraded is ErrUpgradedWhileOpen when the open database is now newer than this
// build. Opening checks the version once, and a program can stay open through an update.
func (s *Store) refuseIfUpgraded() error {
	if !s.Imported() {
		return nil
	}
	version, err := databaseVersion(s.db)
	if err != nil {
		if s.opened != nil {
			err = s.opened.unread(err)
		}
		return err
	}
	if version > schemaVersion {
		return ErrUpgradedWhileOpen
	}
	return nil
}

type queryRower interface {
	QueryRow(string, ...any) *sql.Row
}

func databaseVersion(db queryRower) (int, error) {
	var version int
	err := db.QueryRow("PRAGMA user_version").Scan(&version)
	return version, err
}

// checkVersion refuses a version this build cannot use. A writer upgrades an older one;
// inspection (writer false) refuses it.
func checkVersion(version int, writer bool) error {
	switch {
	case version > schemaVersion:
		return fmt.Errorf("%w (Workspace version %d; this Rolecall reads up to version %d). Install that Rolecall again, or restore a backup made with this one", ErrNewerWorkspace, version, schemaVersion)
	case version < legacyVersion:
		return fmt.Errorf("incomplete or unsupported Workspace version %d", version)
	case !writer && version < schemaVersion:
		return fmt.Errorf("%w (Workspace version %d; this Rolecall uses version %d). Open the Workspace once in Rolecall to upgrade it, then retry", ErrOlderWorkspace, version, schemaVersion)
	}
	return nil
}

// A domain-only import is never a live Workspace. The version is stamped only after both
// importers have verified their records on the private copy.
func checkDatabase(db *sql.DB, writer bool) error {
	version, err := databaseVersion(db)
	if err != nil {
		return err
	}
	if err = checkVersion(version, writer); err != nil {
		return err
	}
	_, err = db.Exec(`SELECT 1 FROM applications, tracks, status_history, application_contacts,
 application_sent_files, preferences, setting_items, profile_sections, profile_records, profile_versions, role_catalogue, target_roles, role_aliases LIMIT 0`)
	return err
}

// migrate runs each step the database has not had, under the Workspace lock.
func (s *Store) migrate() error {
	for {
		done, err := s.migrateOnce()
		if err != nil || done {
			return err
		}
	}
}

// migrateOnce runs the next step in its own transaction, or reports that none is left.
func (s *Store) migrateOnce() (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	version, err := databaseVersion(tx)
	if err != nil {
		return false, err
	}
	if err = checkVersion(version, true); err != nil || version == schemaVersion {
		return true, err
	}
	if err = migrations[version-legacyVersion](s, tx); err != nil {
		return false, fmt.Errorf("upgrade to Workspace version %d: %w", version+1, err)
	}
	// The version is part of the database header, so it commits or rolls back with the step.
	if _, err = tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", version+1)); err != nil {
		return false, err
	}
	return false, tx.Commit()
}

// upgradeLegacyShape brings a database from before the ladder to the f10a597 shape. Those
// builds stamped every database version 1 and upgraded by looking for each table and
// column, so a version-1 database may lack any of these. Each part looks once, here.
func (s *Store) upgradeLegacyShape(tx *sql.Tx) error {
	if err := s.upgradeApplicationTx(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(trackSettingsSchema); err != nil {
		return err
	}
	return createOnboarding(tx)
}

// addOffer is the step to version 6. It only adds two empty columns.
func (s *Store) addOffer(tx *sql.Tx) error {
	_, err := tx.Exec(offerSchema)
	return err
}
