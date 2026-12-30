package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// firstOpenFile records in the Workspace that this Rolecall has opened it, so the backup
// before the first open (ADR-0025) is saved once, whichever program opens it and wherever
// the Owner moves the backup. It is a file of Rolecall's own, outside the database and the
// Workspace's parts, so no import, setting or MCP tool makes one. A backup saved after it
// carries it; the backup it names does not, so that one, restored, is backed up in turn.
const firstOpenFile = databaseName + ".first-open"

// firstOpenMark tells the record from any other file of that name.
const firstOpenMark = "first-open"

const backupFailed = "Rolecall could not back up the Workspace, so it did not open it. Fix the problem and retry opening: %w"

// FirstOpen is what was saved before the Workspace was first opened.
type FirstOpen struct {
	// Backup is where the backup is, or "" for a Workspace that needed none.
	Backup string `json:"backup,omitempty"`
	// Differs are the files that did not match what Rolecall had recorded. The backup
	// holds them as they were found.
	Differs []string `json:"differs,omitempty"`
	// Missed are files of the Owner's own that could not be read, so are not in the backup.
	Missed []string `json:"missed,omitempty"`
	// Seen is true once the Owner has dismissed the notice.
	Seen bool `json:"seen,omitempty"`
}

type firstOpenRecord struct {
	Rolecall string `json:"rolecall"`
	FirstOpen
}

func (s *Store) writeFirstOpen(root string, record FirstOpen) error {
	b, err := json.Marshal(firstOpenRecord{firstOpenMark, record})
	if err != nil {
		return err
	}
	return atomicWrite(s.files, filepath.Join(root, firstOpenFile), append(b, '\n'), privateFileMode)
}

// readFirstOpen is the record, and whether there is one. Anything else in its place is
// none, which costs one more backup and loses nothing.
func (s *Store) readFirstOpen() (FirstOpen, bool) {
	var record firstOpenRecord
	b, err := readRegular(filepath.Join(s.root, firstOpenFile))
	if err != nil || json.Unmarshal(b, &record) != nil || record.Rolecall != firstOpenMark {
		return FirstOpen{}, false
	}
	return record.FirstOpen, true
}

// FirstOpenBackup is what was saved before the first open.
func (s *Store) FirstOpenBackup() FirstOpen {
	record, _ := s.readFirstOpen()
	return record
}

// DismissFirstOpenBackup records that the Owner has read where the backup is.
func (s *Store) DismissFirstOpenBackup() error {
	return s.exclusively(func(s *Store) error {
		record, found := s.readFirstOpen()
		if !found {
			return nil
		}
		record.Seen = true
		return s.writeFirstOpen(s.root, record)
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
// changes anything in it: the first time it opens it (ADR-0025), and before an upgrade
// step (ADR-0021). copied is the copy already saved before an import, or "". Rolecall
// never removes these copies.
func (s *Store) backupBeforeOpening(copied string) error {
	version, err := databaseVersion(s.db)
	if err != nil {
		return err
	}
	upgrade := version < schemaVersion
	_, opened := s.readFirstOpen()
	record := FirstOpen{Backup: copied}
	switch {
	// An import has just been made from the files copied holds.
	case copied != "" && !upgrade:
	case copied == "" && !opened:
		// An upgrade needs records that check out. Without one, the Workspace opens in the
		// release before this, so it must open here: the backup holds it as found.
		record.Backup, err = s.backupBeside(version, func(dest string) (err error) {
			record.Differs, record.Missed, err = s.snapshot(dest, upgrade)
			return err
		})
	case upgrade:
		var dest string
		dest, err = s.backupBeside(version, s.Backup)
		if copied == "" {
			record.Backup = dest
		}
	}
	if err != nil || (opened && copied == "") {
		return err
	}
	return s.writeFirstOpen(s.root, record)
}

// backupBeside names a new backup of a Workspace at version and has save make it.
func (s *Store) backupBeside(version int, save func(dest string) error) (string, error) {
	root, err := resolve(s.root)
	if err != nil {
		return "", err
	}
	dest := fmt.Sprintf("%s-backup-v%d-%s", root, version, time.Now().Format("20060102-150405.000"))
	return dest, save(dest)
}

// copyBeforeImport saves a copy of a Workspace from before the database, which Backup
// cannot read, before the import changes it, or finds one an earlier try saved of the
// files as they still are. It returns "" when there is nothing to import, so that no
// other folder is ever copied.
func (s *Store) copyBeforeImport() (string, error) {
	records, err := s.hasLegacyRecords()
	if err != nil || !records {
		return "", err
	}
	// A recovery folder without its database is refused by the import, not resumed.
	original := filepath.Join(s.root, originalDir)
	if _, err := os.Lstat(original); err == nil {
		if _, err := os.Lstat(filepath.Join(original, databaseName)); errors.Is(err, os.ErrNotExist) {
			return "", nil
		} else if err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	root, err := resolve(s.root)
	if err != nil {
		return "", err
	}
	// Version 0 is the Workspace before the database.
	const beforeDatabase = 0
	wanted := importCopy(root)
	if earlier, err := earlierCopy(root, beforeDatabase, wanted); err != nil || earlier != "" {
		return earlier, err
	}
	return s.backupBeside(beforeDatabase, func(dest string) error { return copyFolder(root, dest, wanted) })
}
