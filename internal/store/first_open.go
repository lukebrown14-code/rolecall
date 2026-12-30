package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// openedByV1 is the database's application_id once this Rolecall has made or opened it: "Rlc1"
// in ASCII. Earlier releases leave it 0 and ignore it. It is part of the database itself, so
// it goes wherever the records go and nowhere else, no file of the Owner's can take its
// place, and no import, setting or MCP tool writes it. A backup saved before it was written,
// restored, is backed up in its turn.
const openedByV1 = 0x526C6331

// firstOpenKey is the preference that says where the backup before the first open is. It only
// informs the Owner, and means nothing in a database that is not openedByV1. It is no
// setting, so no settings read holds it.
const firstOpenKey = "first_open_backup"

const backupFailed = "Rolecall could not back up the Workspace, so it did not open it. Fix the problem and retry opening: %w"

// FirstOpen is what was saved before the Workspace was first opened.
type FirstOpen struct {
	// Backup is where the backup was saved, or "" for a Workspace that needed none.
	Backup string `json:"backup,omitempty"`
	// Differs are the files that did not match what Rolecall had recorded. The backup
	// holds them as they were found.
	Differs []string `json:"differs,omitempty"`
	// NotHeld are the files the backup does not hold in full.
	NotHeld []NotHeld `json:"not_held,omitempty"`
	// More counts what Differs and NotHeld leave out. The list in the backup has them all.
	More int `json:"more,omitempty"`
	// Seen is true once the Owner has dismissed the notice.
	Seen bool `json:"seen,omitempty"`
	// Gone is true when there is no backup at Backup now: it was moved or deleted, or this
	// is a copy of the Workspace.
	Gone bool `json:"-"`
}

// BackupList is the name of the full list in the backup.
func (FirstOpen) BackupList() string { return backupListName }

// noticeNames is the most files of a kind that the Owner is told by name.
const noticeNames = 20

// recordOf is what the Owner is told of the whole backup at path.
func recordOf(backup string, list backupList) FirstOpen {
	record := FirstOpen{Backup: backup}
	for _, name := range list.differs {
		if !list.lacks(name) {
			record.Differs = append(record.Differs, DisplayText(name))
		}
	}
	for _, n := range list.notHeld() {
		record.NotHeld = append(record.NotHeld, NotHeld{DisplayText(n.Path), DisplayText(n.Why)})
	}
	record.More = max(0, len(record.Differs)-noticeNames) + max(0, len(record.NotHeld)-noticeNames)
	record.Differs = record.Differs[:min(len(record.Differs), noticeNames)]
	record.NotHeld = record.NotHeld[:min(len(record.NotHeld), noticeNames)]
	return record
}

// lacks reports a file that notHeld names, by itself or by a folder it is in.
func (l backupList) lacks(name string) bool {
	for ; name != "."; name = path.Dir(name) {
		if l.entries[name].why != "" {
			return true
		}
	}
	return false
}

// opened reports whether this Rolecall has made or opened the database.
func (s *Store) opened() (bool, error) {
	var id int64
	err := s.db.QueryRow("PRAGMA application_id").Scan(&id)
	return id == openedByV1, err
}

// markOpened records in the database that this Rolecall has opened it, and what it saved first.
func (s *Store) markOpened(record FirstOpen) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if record.Backup != "" {
		if err := writeFirstOpen(tx, record); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA application_id=%d", openedByV1)); err != nil {
		return err
	}
	return tx.Commit()
}

func writeFirstOpen(db execer, record FirstOpen) error {
	b, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", firstOpenKey, string(b))
	return err
}

// readFirstOpen is what the database says was saved, or an empty record.
func (s *Store) readFirstOpen() FirstOpen {
	var record FirstOpen
	var raw string
	if opened, err := s.opened(); err != nil || !opened {
		return record
	}
	if s.db.QueryRow("SELECT value FROM preferences WHERE name=?", firstOpenKey).Scan(&raw) != nil ||
		json.Unmarshal([]byte(raw), &record) != nil {
		return FirstOpen{}
	}
	return record
}

// FirstOpenBackup is what was saved before the first open.
func (s *Store) FirstOpenBackup() FirstOpen {
	if !s.Imported() {
		return FirstOpen{}
	}
	record := s.readFirstOpen()
	if record.Backup == "" && s.unrecorded != nil {
		record = *s.unrecorded
	}
	if record.Backup != "" {
		_, err := os.Lstat(filepath.Join(record.Backup, backupListName))
		record.Gone = errors.Is(err, os.ErrNotExist)
	}
	return record
}

// DismissFirstOpenBackup records that the Owner has read where the backup is.
func (s *Store) DismissFirstOpenBackup() error {
	return s.exclusively(func(s *Store) error {
		record := s.readFirstOpen()
		if record.Backup == "" {
			if s.unrecorded == nil {
				return nil
			}
			record = *s.unrecorded
		}
		record.Seen = true
		return s.markOpened(record)
	})
}

// openingLocked is ErrLocked as a program that is starting reports it: the one writing is
// most likely another that is backing up a large Workspace.
type openingLocked struct{ err error }

func (e openingLocked) Error() string {
	return fmt.Sprintf("another program is still working on this Workspace after %d seconds. It may be saving a backup, which can take a while. Nothing is wrong: wait, then try again", int(lockWait/time.Second))
}

func (e openingLocked) Unwrap() error { return e.err }

// backupBeforeOpening saves a restorable copy beside the Workspace before this Rolecall
// changes anything in it: a whole backup the first time it opens it (ADR-0025), and
// otherwise an ordinary one before an upgrade step (ADR-0021). copied is the whole backup
// already saved before an import, or nil. It returns what to record once the Workspace is
// open, or nil when this is not the first open. Rolecall never removes these copies.
func (s *Store) backupBeforeOpening(copied *FirstOpen) (*FirstOpen, error) {
	version, err := databaseVersion(s.db)
	if err != nil {
		return nil, err
	}
	opened, err := s.opened()
	if err != nil {
		return nil, err
	}
	upgrading := version < schemaVersion
	if !opened && copied == nil {
		record, err := s.backupWhole(version, upgrading)
		return &record, err
	}
	if upgrading {
		dest, err := s.nameBackup(version)
		if err != nil {
			return nil, err
		}
		if err := s.Backup(dest); err != nil {
			return nil, err
		}
	}
	return copied, nil
}

// copyBeforeImport saves a whole backup of a Workspace from before the database, before the
// import changes it. It returns nil when there is nothing to import, so that no other folder
// is ever copied.
func (s *Store) copyBeforeImport() (*FirstOpen, error) {
	records, err := s.hasLegacyRecords()
	if err != nil || !records {
		return nil, err
	}
	// A recovery folder without its database is refused by the import, not resumed.
	original := filepath.Join(s.root, originalDir)
	if _, err := os.Lstat(original); err == nil {
		if _, err := os.Lstat(filepath.Join(original, databaseName)); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	const beforeDatabase = 0
	record, err := s.backupWhole(beforeDatabase, false)
	return &record, err
}

// noteNames is names as a sentence lists them.
func noteNames(names []string) string {
	shown := slices.Clone(names[:min(len(names), noticeNames)])
	for i, name := range shown {
		shown[i] = DisplayText(name)
	}
	if more := len(names) - len(shown); more > 0 {
		shown = append(shown, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(shown, ", ")
}
