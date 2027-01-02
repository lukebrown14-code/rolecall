package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// openedByV1 is the database's application_id once this Rolecall has made or opened it: "Rlc0"
// in ASCII, plus the number of the preference that says where the backup is, or 0 for none.
// Earlier releases leave the application_id 0 and ignore it. It is part of the database
// itself, so it goes wherever the records go and nowhere else, no file of the Owner's can take
// its place, and no import, setting or MCP tool writes it. A backup saved before it was
// written, restored, is backed up in its turn.
const openedByV1 = 0x526C6330

// mostFirstOpenKeys keeps openedByV1 plus a number within its last byte.
const mostFirstOpenKeys = 0xFF - openedByV1&0xFF

// firstOpenKey is the preference with number that says where the backup before the first open
// is. It only informs the Owner, and is Rolecall's only when the application_id gives its
// number: a preference of the Owner's with such a name stays, and the next number is used. It
// is no setting, so no settings read holds it.
func firstOpenKey(number int64) string {
	if number == 1 {
		return "first_open_backup"
	}
	return fmt.Sprintf("first_open_backup-%d", number)
}

const backupFailed = "Rolecall could not back up the Workspace, so it did not open it. %sFix the problem and retry opening: %w"

// FirstOpen is what was saved before the Workspace was first opened.
type FirstOpen struct {
	// Backup is where the backup was saved, or "" for a Workspace that needed none.
	Backup string `json:"backup,omitempty"`
	// Earlier is an older backup, of a folder with this name, from before an import or an upgrade
	// of the database, when Backup was saved after one. An older Rolecall can read what is in it
	// and not what is in Backup. After a try that stopped part way it is this Workspace's, but
	// nothing proves that, so the Owner is told it may be another's.
	Earlier string `json:"earlier,omitempty"`
	// Differs are the files that did not match what Rolecall had recorded. The backup
	// holds them as they were found.
	Differs []string `json:"differs,omitempty"`
	// NotHeld are the files the backup does not hold in full.
	NotHeld []NotHeld `json:"not_held,omitempty"`
	// Unconfirmed is true when the backup's disk cannot confirm that it was saved.
	Unconfirmed bool `json:"unconfirmed,omitempty"`
	// More counts what Differs and NotHeld leave out. The list in the backup has them all.
	More int `json:"more,omitempty"`
	// Seen is true once the Owner has dismissed the notice.
	Seen bool `json:"seen,omitempty"`
	// Gone is true when there is no backup at Backup now: it was moved or deleted, or this
	// is a copy of the Workspace.
	Gone bool `json:"-"`
	// Import is what an import did, from which the fields below are read.
	Import *importNotes `json:"import,omitempty"`
	// TracksAdded are the Tracks an import added, and Skipped the first folders under jobs/
	// it left out, with MoreSkipped for the rest.
	TracksAdded []string `json:"-"`
	Skipped     []string `json:"-"`
	MoreSkipped []string `json:"-"`
	// OldFiles are the first meta.yml files with lines Rolecall does not use, and
	// MoreOldFiles the rest.
	OldFiles     []string `json:"-"`
	MoreOldFiles []string `json:"-"`
}

// BackupList is the path of the full list in the backup.
func (f FirstOpen) BackupList() string { return filepath.Join(f.Backup, backupListName) }

// savedAt is how the time is written at the end of a backup's name.
const savedAt = "20060102-150405.000"

// backupFromBefore is, for a backup of a database that already has this format, the newest whole
// backup of one that did not yet, saved beside a folder with the Workspace's name, or "".
func (s *Store) backupFromBefore(backup string) string {
	root, err := resolve(s.root)
	if err != nil || !strings.HasPrefix(backup, backupPrefix(root, schemaVersion)) {
		return ""
	}
	parent := filepath.Dir(backup)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	newest, at := "", ""
	for _, entry := range entries {
		path := filepath.Join(parent, entry.Name())
		for version := range schemaVersion {
			saved, named := strings.CutPrefix(path, backupPrefix(root, version))
			if _, err := time.Parse(savedAt, saved); !named || err != nil || !entry.IsDir() || saved <= at {
				continue
			}
			if _, err := readWhole(path); err == nil {
				newest, at = path, saved
			}
		}
	}
	return newest
}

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

// openedIn is whether this Rolecall has made or opened the database, and the number of the
// preference that says what it saved first.
func openedIn(db queryRower) (opened bool, number int64, err error) {
	var id int64
	if err := db.QueryRow("PRAGMA application_id").Scan(&id); err != nil {
		return false, 0, err
	}
	number = id - openedByV1
	if number < 0 || number > mostFirstOpenKeys {
		return false, 0, nil
	}
	return true, number, nil
}

// firstOpenKeyIn is the preference in the database that is Rolecall's record of the first
// open, or "" when it has none.
func firstOpenKeyIn(db queryRower) (string, error) {
	_, number, err := openedIn(db)
	if err != nil || number == 0 {
		return "", err
	}
	return firstOpenKey(number), nil
}

// markOpened records in the database that this Rolecall has opened it, and what it saved first.
func (s *Store) markOpened(record FirstOpen) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := writeOpened(tx, record); err != nil {
		return err
	}
	return tx.Commit()
}

// markFirstOpen is markOpened for the first open, on the watch's connection, so that no other
// program writes in the database between the check and the mark. check runs once the mark is
// written and before it is committed, and its error undoes the mark. unwritten is why a
// database that is still unchanged could not be marked.
func markFirstOpen(watch *databaseWatch, record FirstOpen, check func(queryRower) error) (unwritten, err error) {
	tx, err := watch.conn.BeginTx(context.Background(), nil)
	if err != nil {
		return err, check(connRower{watch.conn})
	}
	defer func() { _ = tx.Rollback() }()
	if unwritten = writeOpened(tx, record); unwritten != nil {
		_ = tx.Rollback()
		return unwritten, check(connRower{watch.conn})
	}
	if err := check(tx); err != nil {
		return nil, err
	}
	return tx.Commit(), nil
}

// writeOpened writes in tx what markOpened records.
func writeOpened(tx *sql.Tx, record FirstOpen) error {
	_, number, err := openedIn(tx)
	if err != nil {
		return err
	}
	if record.Backup != "" {
		notes, noted, err := pendingImportNotes(tx)
		if err != nil {
			return err
		}
		if notes != nil {
			record.Import = notes
			if _, err := tx.Exec("DELETE FROM preferences WHERE name=?", noted); err != nil {
				return err
			}
		}
		for taken := number == 0; taken; {
			if number++; number > mostFirstOpenKeys {
				return errors.New("no preference is free for the record of the first open")
			}
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM preferences WHERE name=?)", firstOpenKey(number)).Scan(&taken); err != nil {
				return err
			}
		}
		b, err := json.Marshal(record)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", firstOpenKey(number), string(b)); err != nil {
			return err
		}
	}
	_, err = tx.Exec(fmt.Sprintf("PRAGMA application_id=%d", openedByV1+number))
	return err
}

// readFirstOpen is what the database says was saved, or an empty record.
func (s *Store) readFirstOpen() FirstOpen {
	key, err := firstOpenKeyIn(s.db)
	if err != nil || key == "" {
		return FirstOpen{}
	}
	var record FirstOpen
	var raw string
	if s.db.QueryRow("SELECT value FROM preferences WHERE name=?", key).Scan(&raw) != nil ||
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
		notes := record.Import
		if notes == nil {
			// A notice that could not be recorded leaves them where the import wrote them.
			notes, _, _ = pendingImportNotes(s.db)
		}
		if notes != nil {
			record.TracksAdded = displayNames(notes.Tracks)
			record.Skipped, record.MoreSkipped = named(notes.Folders)
			record.OldFiles, record.MoreOldFiles = named(notes.Files)
		}
	}
	if record.Earlier != "" {
		if _, err := os.Lstat(filepath.Join(record.Earlier, backupListName)); errors.Is(err, os.ErrNotExist) {
			record.Earlier = ""
		}
	}
	return record
}

func displayNames(names []string) []string {
	var shown []string
	for _, name := range names {
		shown = append(shown, DisplayText(name))
	}
	return shown
}

// named splits names into those a notice shows and the rest.
func named(names []string) (first, more []string) {
	shown := displayNames(names)
	at := min(len(shown), noticeNames)
	return shown[:at], shown[at:]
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

// errUnconfirmedBackup stops an upgrade that changes the database's records: the backup is then the
// only copy of them as they were. A step that only adds to the database (additiveVersion) leaves them,
// an import leaves the files it read, and an open without an upgrade replaces no record, so there the
// Workspace itself is the other copy.
var errUnconfirmedBackup = errors.New("this disk cannot confirm that the backup was saved, and an update of the Workspace's format needs one that is. Copy the Workspace folder to a disk that can, such as this computer's own, and open it there")

// backupBeforeOpening saves a restorable copy beside the Workspace before this Rolecall
// changes anything in it: a whole backup the first time it opens it (ADR-0025), and
// otherwise an ordinary one before an upgrade step (ADR-0021). It returns the whole backup,
// or nil when this is not the first open, and why others may read the copy, or nil. Rolecall
// never removes these copies.
func (s *Store) backupBeforeOpening(watch *databaseWatch) (first *savedBackup, exposed, err error) {
	version, err := databaseVersion(s.db)
	if err != nil {
		return nil, nil, err
	}
	opened, _, err := openedIn(s.db)
	if err != nil {
		return nil, nil, err
	}
	rewrites := version < additiveVersion
	if !opened {
		if first, err = s.backupWhole(version, rewrites, watch); err != nil {
			return nil, nil, err
		}
		if rewrites && first.unconfirmed {
			return nil, nil, errUnconfirmedBackup
		}
		return first, first.exposed, nil
	}
	if version == schemaVersion {
		return nil, nil, nil
	}
	if !rewrites {
		saved, err := s.backupWhole(version, false, watch)
		if err != nil {
			return nil, nil, err
		}
		return nil, saved.exposed, nil
	}
	dest, err := s.nameBackup(version)
	if err != nil {
		return nil, nil, err
	}
	made, err := s.backup(dest)
	if err == nil && made.unconfirmed {
		err = errUnconfirmedBackup
	}
	return nil, made.exposed, err
}

// noteBackup notes for the Owner a backup beside the Workspace that others may read, unless what is
// noted of the Workspace itself says it: the two are almost always on one disk.
func (s *Store) noteBackup(exposed error) {
	if private.CannotLimit(exposed) && slices.Contains(s.PrivacyNotes(), private.Note(thisWorkspace, exposed)) {
		return
	}
	s.NotePrivacy(private.Note("The backup Rolecall saved beside this Workspace", exposed), private.CannotLimit(exposed))
}

// copyBeforeImport saves a whole backup of a Workspace from before the database, before the
// import changes it. It returns nil when there is nothing to import, so that no other folder
// is ever copied.
func (s *Store) copyBeforeImport() (*savedBackup, error) {
	records, err := s.hasLegacyRecords()
	if err := errors.Join(err, atStep(s.root, stepLooked)); err != nil || !records {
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
	return s.backupWhole(beforeDatabase, false, nil)
}

// displayed is every one of names as a message shows it. What a backup does not hold, or a
// restore does not bring back, is never left out.
func displayed(names []string) []string {
	shown := make([]string, len(names))
	for i, name := range names {
		shown[i] = DisplayText(name)
	}
	return shown
}

// noteNames is names as a sentence lists them, the first noticeNames of them by name.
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
