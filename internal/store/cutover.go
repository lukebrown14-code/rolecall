package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

const (
	legacyWorkspaceFile = "workspace.json"
	profileDir          = "profile"
	databaseName        = "rolecall.sqlite"
	originalDir         = ".rolecall-original"
	// versionsDir holds each Document version's snapshot (document_versions), beside the
	// database, so a backup copies and checks it with the database.
	versionsDir = ".versions"
)

// ImportProgress is how far the one-time import of a legacy Workspace has got: Step is
// one of ImportCopying, ImportApplications and ImportChecking, and during
// ImportApplications Done of Total Applications are imported. ImportDone comes last,
// whether the import succeeded or not.
type ImportProgress struct {
	Step        string
	Done, Total int
}

// The steps of the one-time import, in order.
const (
	ImportCopying      = "copying"
	ImportApplications = "importing"
	ImportChecking     = "checking"
	ImportDone         = "done"
)

// OpenWorkspace is the startup path for all writers. Take the same lock as a
// normal write and recheck the destination after any competing startup finishes.
func OpenWorkspace(root string) (*Store, error) { return OpenWorkspaceReporting(root, nil, nil) }

// OpenWorkspaceReporting is OpenWorkspace telling report, when it is not nil, how a
// one-time import of a legacy Workspace is going. It is not called when nothing is imported.
// writing, when it is not nil, is called once: after the checks and the wait for the lock,
// before anything in the Workspace can change. A program that is ending may never return from it.
func OpenWorkspaceReporting(root string, report func(ImportProgress), writing func()) (*Store, error) {
	// First, so that nothing else looks into the folder.
	if err := RefuseWSL(root); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(filepath.Join(root, backupSeal)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("this folder holds %[1]s, so Rolecall takes it for a backup and does not open it. "+
			"If it is a backup, restore this backup to a new Workspace before opening it. "+
			"Open another Workspace, or choose Create new Workspace. "+
			"There, use Settings → Backup and export → Restore a copy. "+
			"Then open the restored folder with Settings → Folders and editor → Switch Workspace. "+
			"If %[1]s is a file of your own, rename it and open the folder again", backupSeal)
	}
	if err := refuseProgramFolder(root); err != nil {
		return nil, err
	}
	s, err := openFolder(root, nil)
	if err != nil {
		return nil, err
	}
	if err := s.refuseOtherFolder(); err != nil {
		return nil, err
	}
	if report == nil {
		report = func(ImportProgress) {}
	}
	held := false
	err = s.exclusively(func(locked *Store) error {
		held = true
		// Once, before the first try: each one may save a backup or finish an import.
		if writing != nil {
			writing()
		}
		imported := false
		for try := 1; ; try++ {
			first, err := locked.open(report, &imported)
			if errors.Is(err, errChanged) && try < copyTries {
				continue // every step starts again from what is there now
			}
			if err == nil {
				locked.checkAllSent()
				s.db, s.opened, s.unrecorded = locked.db, locked.opened, first
			}
			return err
		}
	})
	if !held && errors.Is(err, ErrLocked) {
		err = openingLocked{err}
	}
	if err != nil {
		if s.db != nil { // opened, and then replaced
			_ = s.db.Close()
		}
		return nil, err
	}
	return s, nil
}

const migrationStopped = "Workspace migration stopped. Original files retained. Fix the problem and retry opening: %w"

// open opens the Workspace for OpenWorkspace, under its lock. A first open saves a whole backup
// before it changes anything. It returns what to tell of that backup only when the database
// cannot hold it. imported is set once an import has made the database.
func (s *Store) open(report func(ImportProgress), imported *bool) (unrecorded *FirstOpen, err error) {
	defer func() {
		if err != nil && s.db != nil {
			_ = s.db.Close()
			s.db = nil
		}
	}()
	backupError := func(err error) error {
		nothing := "Nothing was changed. "
		if *imported {
			nothing = "Its records were imported, and its files were not changed. "
		}
		return fmt.Errorf(backupFailed, nothing, err)
	}
	if err := atStep(s.root, stepStart); err != nil {
		return nil, err
	}
	var first *savedBackup
	made, imported256 := &madeByOpening{}, ""
	if _, err := os.Lstat(filepath.Join(s.root, databaseName)); errors.Is(err, os.ErrNotExist) {
		if first, err = s.copyBeforeImport(); err != nil {
			return nil, backupError(err)
		}
		imported256, err = s.cutover(report, first, made)
		report(ImportProgress{Step: ImportDone})
		if err != nil {
			return nil, fmt.Errorf(migrationStopped, err)
		}
		*imported = true
		if err := atStep(s.root, stepImported); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if err := s.foreignLog(); err != nil {
		return nil, err
	} else if err := s.finishLink(); err != nil {
		return nil, err
	}
	if imported256 != "" {
		// Last, as SQLite takes in a log that it finds.
		if err := s.withdrawFromLog(); err != nil {
			return nil, fmt.Errorf(migrationStopped, err)
		}
	}
	if err := s.openDatabase(true); err != nil {
		return nil, err
	}
	watch, err := watchDatabase(s.db, s.opened.path, s.opened.file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = watch.conn.Close() }()
	if imported256 != "" {
		// Another program may have found the database before this one did.
		if now, err := s.databaseDigest(s.db, s.root); err != nil {
			return nil, err
		} else if now != imported256 {
			return nil, fmt.Errorf("%s %w", databaseName, errChanged)
		}
	}
	if err := atStep(s.root, stepOpened); err != nil {
		return nil, err
	}
	// Before anything below changes the Workspace. An import from an older release's
	// interrupted one may still need upgrading: the backup before it holds that too.
	var exposed error
	if first != nil {
		exposed = first.exposed
	} else if first, exposed, err = s.backupBeforeOpening(watch); err != nil {
		return nil, backupError(err)
	}
	// Once the backup is saved, and before any write: SQLite puts the records it replaces in a
	// journal, which others can read in a folder that is open to them.
	s.keepPrivate()
	files := &checkedSync{FileSystem: s.fs()}
	defer func(was FileSystem) { s.files = was }(s.files)
	s.files = files
	if marked, err := s.markImported(); err != nil {
		return nil, err
	} else if marked {
		made.original = true
	}
	if err := atStep(s.root, stepRecovery); err != nil {
		return nil, err
	}
	if first != nil {
		if err := watch.unchanged(); err != nil {
			return nil, err
		}
	}
	writes, err := s.upgradeWrites()
	if err != nil {
		return nil, err
	}
	if err := s.upgradeWorkspace(); err != nil {
		return nil, fmt.Errorf("upgrade Workspace: %w", err)
	}
	if writes {
		if err := watch.restart(); err != nil {
			return nil, err
		}
	}
	if err := s.tightenModes(); err != nil {
		return nil, err
	}
	s.noteBackup(exposed)
	if err := atStep(s.root, stepUpgraded); err != nil {
		return nil, err
	}
	if first == nil {
		s.startOldRecords(made.original)
		return nil, nil
	}
	if err := errors.Join(files.failed, s.syncFolders()); err != nil {
		return nil, fmt.Errorf("make the Workspace durable: %w", err)
	}
	if err := atStep(s.root, stepSynced); err != nil {
		return nil, err
	}
	// Read before the database is locked, as it can take long.
	if err := first.readAgain(); err != nil {
		return nil, err
	}
	if err := atStep(s.root, stepReadAgain); err != nil {
		return nil, err
	}
	root, err := resolve(s.root)
	if err != nil {
		return nil, err
	}
	// Last, so that an open that stops part way is still not the first. The backup is saved, so
	// a database that cannot be written, which opens all the same, is no reason to stop: the
	// next open finds that backup again.
	record := recordOf(first.path, first.list)
	record.Unconfirmed = first.unconfirmed
	// Set when an earlier try imported or upgraded, and then stopped.
	record.Earlier = s.backupFromBefore(first.path)
	unwritten, err := markFirstOpen(watch, record, func(db queryRower) error {
		if made.versions, err = recordedVersions(db); err != nil {
			return err
		}
		if err := errors.Join(first.stillHolds(root, made), first.stillRead()); err != nil {
			return err
		}
		return errors.Join(atStep(s.root, stepCompared), watch.unchangedIn(db))
	})
	if err != nil {
		return nil, err
	}
	s.startOldRecords(false)
	if unwritten != nil {
		return &record, nil
	}
	return nil, nil
}

// finishLink takes the database's other name away. A crash can leave it, in the recovery folder,
// on a disk where publishNew links the database to its new name first. A recovery folder that is
// a link may lead to the Workspace itself, where the other name is the database's only one.
func (s *Store) finishLink() error {
	staged := filepath.Join(s.root, originalDir, databaseName)
	other, err := os.Lstat(staged)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	file, err := os.Lstat(filepath.Join(s.root, databaseName))
	if err != nil || !os.SameFile(file, other) {
		return err
	}
	if err := s.unlinked(staged); err != nil {
		return fmt.Errorf("%w. Move the link out of the Workspace folder, then open the Workspace again", err)
	}
	return dropName(staged, filepath.Join(s.root, databaseName))
}

// dropName takes away name, one of a file's two names. It is an error, and nothing is taken
// away, unless keep is there as another entry for the same file: one entry can be reached by two
// paths.
func dropName(name, keep string) error {
	var files, folders [2]os.FileInfo
	for i, path := range []string{name, keep} {
		var err error
		if files[i], err = os.Lstat(path); err != nil {
			return err
		}
		if folders[i], err = os.Stat(filepath.Dir(path)); err != nil {
			return err
		}
	}
	if !os.SameFile(files[0], files[1]) {
		return fmt.Errorf("%s %w", filepath.Base(keep), errChanged)
	}
	if os.SameFile(folders[0], folders[1]) && strings.EqualFold(filepath.Base(name), filepath.Base(keep)) {
		return fmt.Errorf("%s and %s are the same folder. Move one out of the Workspace folder, then open the Workspace again", filepath.Dir(name), filepath.Dir(keep))
	}
	return os.Remove(name)
}

// upgradeWrites reports whether upgradeWorkspace has anything to write in the database.
func (s *Store) upgradeWrites() (bool, error) {
	version, err := databaseVersion(s.db)
	if err != nil || version < schemaVersion {
		return true, err
	}
	var pending bool
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM document_versions WHERE pending=1)").Scan(&pending)
	return pending, err
}

// syncFolders makes durable what opening renamed or made in the Workspace: the database, the
// recovery folder and the Document versions. An earlier try may have stopped before it did.
func (s *Store) syncFolders() error {
	batch := &durableBatch{}
	batch.dir(s.root)
	for _, name := range []string{originalDir, versionsDir} {
		err := filepath.WalkDir(filepath.Join(s.root, name), func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err == nil && entry.IsDir() {
				batch.dir(path)
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return batch.sync()
}

// flushRoot makes what opening put in the Workspace folder durable. A disk that cannot flush a
// folder is let off: an import leaves the files it read as they are, so nothing is lost with it.
func (s *Store) flushRoot() error {
	_, err := confirmFolders(s.files, s.root)
	return err
}

// tightenModes makes the Workspace private (ADR-0005) when a writer opens one copied or
// restored with looser modes: the root, which closes everything below it to other users,
// and the files Rolecall keeps whole Workspace state in. Only group and other bits are
// cleared, so a stricter mode stays. A path owned by another user is left for doctor. Windows has
// no such modes: see keepPrivate.
func (s *Store) tightenModes() error {
	if private.Windows != nil {
		return nil
	}
	for _, name := range []string{".", databaseName, databaseName + "-wal", databaseName + "-shm", lockFile, originalDir} {
		path := filepath.Join(s.root, name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		mode := info.Mode()
		if mode&os.ModeSymlink != 0 || mode.Perm()&othersBits == 0 {
			continue
		}
		if err = os.Chmod(path, mode.Perm()&^othersBits); err != nil && !errors.Is(err, os.ErrPermission) {
			return err
		}
	}
	return nil
}

// Upgrade only on writer startup, which holds the Workspace lock. Inspection must leave
// older databases intact.
func (s *Store) upgradeWorkspace() error {
	if err := s.migrate(); err != nil {
		return err
	}
	// Before recoverDocuments, which asks what each Document holds.
	s.settleAllHolds()
	return s.recoverDocuments()
}

// Close waits for every write in progress, whoever asked for it, then closes the database. A
// write that begins later is refused. A change given to Exclusively must not call it: see there.
// It also stops what WatchCommits started, without waiting for a refresh that is running.
// A Store that failed to open is nil, and has nothing to release.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.locked {
		return errCloseInside
	}
	s.watches.begin() // no watcher starts from here on
	s.lock.close()
	if s.Imported() {
		return s.watches.close(s.db)
	}
	return nil
}

// openDatabase opens rolecall.sqlite for a writer, which upgrades an older version next,
// or for inspection (writer false), which needs the current one.
func (s *Store) openDatabase(writer bool) error {
	opened, err := s.rememberDatabase()
	if err != nil {
		return err
	}
	address, err := workspaceDBAddress(s.root, rollbackJournal)
	if err != nil {
		return err
	}
	db, err := openNoticed(address, opened)
	if err != nil {
		return err
	}
	if err = checkDatabase(db, writer); err != nil {
		_ = db.Close()
		if errors.Is(err, ErrNewerWorkspace) || errors.Is(err, ErrOlderWorkspace) {
			return err
		}
		return fmt.Errorf("cannot open rolecall.sqlite. Check the Workspace or restore a complete copy: %w", err)
	}
	s.db, s.opened = db, opened
	return nil
}

func importDatabase(root string, report func(ImportProgress)) error {
	if err := MigrateSettingsSQLite(root); err != nil {
		return err
	}
	// The import writes into a staging folder nothing reads until it is published, so its
	// Document versions are made durable together once it finishes.
	batch := &durableBatch{}
	if err := migrateApplications(root, deferredFiles{batch: batch}, report); err != nil {
		return err
	}
	if err := batch.sync(); err != nil {
		return err
	}
	db, err := workspaceDB(root)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := checkIntegrity(db); err != nil {
		return err
	}
	// The importers write the current shape, so a new import needs no ladder step.
	if _, err = db.Exec(deletedItemsSchema); err != nil {
		return err
	}
	if _, err = db.Exec(fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)); err != nil {
		return err
	}
	return checkDatabase(db, true)
}

// errDatabaseCheck is a database that was read and did not pass a check.
var errDatabaseCheck = errors.New("the database did not pass its check")

func checkIntegrity(db *sql.DB) error {
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("%w: database integrity check failed", errDatabaseCheck)
	}
	var invalid bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return fmt.Errorf("%w: unmatched database references", errDatabaseCheck)
	}
	return nil
}

// cutover imports the records, and publishes the database it makes. It returns that database's
// databaseDigest, and says in made what it put in the Workspace.
func (s *Store) cutover(report func(ImportProgress), saved *savedBackup, made *madeByOpening) (string, error) {
	original := filepath.Join(s.root, originalDir)
	if err := s.unlinked(original); err != nil {
		return "", err
	}
	staged := filepath.Join(original, databaseName)
	imported := ""
	if _, err := os.Lstat(original); errors.Is(err, os.ErrNotExist) {
		if imported, err = s.prepareOriginal(original, report, saved); err != nil {
			return "", err
		}
		made.original, made.copied = true, true
	} else if err != nil {
		return "", err
	} else if _, err := os.Lstat(staged); err == nil {
		// A crash after publishing the recovery directory but before moving the database
		// leaves this same step to finish on the next startup.
		if sum, err := copyHashed(staged, "", nil); err != nil {
			return "", err
		} else if saved == nil || saved.list.entries[originalDir+"/"+databaseName].is != sum {
			return "", fmt.Errorf("%s/%s %w", originalDir, databaseName, errChanged)
		}
	}

	if _, err := os.Lstat(staged); err != nil {
		return "", fmt.Errorf("missing rolecall.sqlite beside an existing recovery copy. Restore the database before reopening: %w", err)
	}
	report(ImportProgress{Step: ImportChecking})
	if err := atStep(s.root, stepStaged); err != nil {
		return "", err
	}
	db, err := workspaceDB(original)
	if err != nil {
		return "", err
	}
	digest := ""
	if err = checkDatabase(db, true); err == nil {
		digest, err = s.databaseDigest(db, s.root)
	}
	if err = errors.Join(err, db.Close()); err != nil {
		return "", err
	}
	if err := finishStagedDatabase(original); err != nil {
		return "", err
	}
	if imported != "" && imported != digest {
		return "", fmt.Errorf("%s/%s %w", originalDir, databaseName, errChanged)
	}
	// An import that an earlier try left ready is of the files as they were then.
	files, err := workspaceFiles(original, "")
	if err != nil {
		return "", err
	}
	if changed, how, err := importChanged(s.root, files); err != nil {
		return "", err
	} else if changed != "" {
		return "", fmt.Errorf("Workspace files changed during migration: %s "+how, DisplayText(changed), originalDir)
	}
	if err = saved.importsSame(files); err != nil {
		return "", err
	}
	// Not before: a folder whose records cannot be imported may be no Workspace, and stays as others
	// use it. What was made in it so far is private by itself.
	s.keepPrivate()
	if err = s.publishImportedVersions(original); err != nil {
		return "", err
	}
	if err = atStep(s.root, stepVersions); err != nil {
		return "", err
	}
	if _, err = os.Lstat(filepath.Join(s.root, databaseName)); err == nil {
		return "", appeared(databaseName, fs.ErrExist)
	}
	if log, err := s.strayLog(); err != nil {
		return "", err
	} else if log != "" {
		return "", fmt.Errorf(logAlone, log, databaseName)
	}
	if err = atStep(s.root, stepAppearing); err != nil {
		return "", err
	}
	if err = publishNew(staged, filepath.Join(s.root, databaseName)); err != nil {
		return "", appeared(databaseName, err)
	}
	made.published = true
	return digest, s.flushRoot()
}

const (
	logAlone  = "%s is there without its database. Put %s back beside it, or move it out of the Workspace folder"
	notItsLog = "%[1]s is not the log of the %[2]s beside it. Move %[1]s out of the Workspace folder before you open the Workspace again, or its changes go into your records"
)

// strayLog is the name of a log that is not the imported database's, or "". SQLite would take
// it for that database's own, and write what is in it to it.
func (s *Store) strayLog() (string, error) {
	for _, name := range []string{databaseName + "-wal", databaseName + "-journal"} {
		if info, err := os.Lstat(filepath.Join(s.root, name)); err == nil && info.Size() > 0 {
			return name, nil
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "", nil
}

// withdrawFromLog is an error for a strayLog once the imported database is published, and before
// it is opened. It puts the database back in the recovery folder, so that the next open stops at
// the log too. foreignLog stops that open when the database could not be put back.
func (s *Store) withdrawFromLog() error {
	log, err := s.strayLog()
	if err != nil || log == "" {
		return err
	}
	if err := publishNew(filepath.Join(s.root, databaseName), filepath.Join(s.root, originalDir, databaseName)); err != nil {
		return fmt.Errorf(notItsLog+": %[3]w", log, databaseName, err)
	}
	return errors.Join(fmt.Errorf(logAlone, log, databaseName), s.syncFolders())
}

// foreignLog is an error for an imported database that Rolecall has not marked as opened, with a
// write-ahead log that is not its own. No release of Rolecall keeps such a log, and a program
// that does has SQLite say so in the database's header first. A rollback journal cannot be told
// apart: a release that stopped part way through a write leaves one, which SQLite needs.
// What cannot be read may be such a log, so it stops the open too.
func (s *Store) foreignLog() error {
	log := databaseName + "-wal"
	if info, err := os.Lstat(filepath.Join(s.root, log)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if info.Size() == 0 {
		return nil
	}
	if imported, err := os.ReadDir(filepath.Join(s.root, originalDir)); errors.Is(err, os.ErrNotExist) {
		return nil // no import made this database
	} else if err != nil {
		return err
	} else if len(imported) == 0 || len(imported) == 1 && imported[0].Name() == oldRecordsSeenFile {
		return nil
	}
	// Read apart from SQLite, which would take the log in.
	file, err := os.Open(filepath.Join(s.root, databaseName))
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	var header [100]byte // https://www.sqlite.org/fileformat.html#the_database_header
	if _, err := io.ReadFull(file, header[:]); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil // too short for a database, which SQLite reports
	} else if err != nil {
		return err
	}
	const writeVersion, applicationID, rollback = 18, 68, 1
	mark := int64(binary.BigEndian.Uint32(header[applicationID:])) - openedByV1
	if header[writeVersion] != rollback || mark >= 0 && mark <= mostFirstOpenKeys {
		return nil
	}
	return fmt.Errorf(notItsLog, log, databaseName)
}

// appeared is errChanged for a publishNew that found name taken: another program made it.
func appeared(name string, err error) error {
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s %w", name, errChanged)
	}
	return err
}

// Publish version files before the database that references them. Keep the
// original import intact so a retry can verify a previously published copy.
func (s *Store) publishImportedVersions(original string) error {
	imported, err := selectedWorkspaceFiles(original, "", versionsDir)
	if err != nil || len(imported) == 0 {
		return err
	}
	dest := filepath.Join(s.root, versionsDir)
	if _, err := os.Lstat(dest); err == nil {
		current, err := selectedWorkspaceFiles(s.root, "", versionsDir)
		if err != nil {
			return err
		}
		if !maps.Equal(imported, current) {
			return errors.New("existing Document versions differ from the recovery copy")
		}
		return s.flushRoot()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := s.privateStage(s.root, ".rolecall-versions-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	copied, err := selectedWorkspaceFiles(original, stage, versionsDir)
	if err != nil {
		return err
	}
	if !maps.Equal(imported, copied) {
		return errors.New("imported Document versions changed during publication")
	}
	if err := publishNew(filepath.Join(stage, versionsDir), dest); err != nil {
		return appeared(versionsDir, err)
	}
	return s.flushRoot()
}

func (s *Store) prepareOriginal(original string, report func(ImportProgress), saved *savedBackup) (digest string, err error) {
	stage, err := s.privateStage(s.root, ".rolecall-import-")
	if err != nil {
		return "", err
	}
	defer func() {
		// Report the repairable source, not a temporary path that no longer exists.
		if err != nil && !errors.Is(err, errChanged) {
			err = errors.New(strings.ReplaceAll(err.Error(), stage+string(filepath.Separator), s.root+string(filepath.Separator)))
		}
		_ = os.RemoveAll(stage)
	}()
	report(ImportProgress{Step: ImportCopying})
	files, err := workspaceFiles(s.root, stage)
	if err != nil {
		return "", err
	}
	// A new Workspace has no legacy records. Losing its database must
	// never look like an invitation to publish an empty replacement.
	legacy := false
	for path := range files {
		if legacyRecord(path) {
			legacy = true
			break
		}
	}
	if !legacy {
		return "", errNoRecords
	}
	if err = saved.importsSame(files); err != nil {
		return "", err
	}
	if err = atStep(s.root, stepTaken); err != nil {
		return "", err
	}
	if err = importDatabase(stage, report); err != nil {
		return "", err
	}
	report(ImportProgress{Step: ImportChecking})
	if changed, _, err := importChanged(s.root, files); err != nil {
		return "", err
	} else if changed != "" {
		return "", fmt.Errorf("%s %w", DisplayText(changed), errChanged)
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return "", err
	}
	digest, err = s.databaseDigest(db, s.root)
	if err = errors.Join(err, db.Close()); err != nil {
		return "", err
	}
	if err = finishStagedDatabase(stage); err != nil {
		return "", err
	}
	if err = publishNew(stage, original); err != nil {
		return "", appeared(originalDir, err)
	}
	return digest, s.flushRoot()
}

var errNoRecords = errors.New("no rolecall.sqlite or legacy Workspace records found. Restore a complete Workspace or create a new Workspace in the Desktop app")

// refuseOtherFolder is errNoRecords for a folder with nothing of a Workspace to open, so that not even
// a lock file is made there. What it cannot look at it leaves to opening, which says why.
func (s *Store) refuseOtherFolder() error {
	if _, err := os.Lstat(filepath.Join(s.root, databaseName)); !errors.Is(err, os.ErrNotExist) || !s.noRecoveryFolder() {
		return nil
	}
	if records, err := s.hasLegacyRecords(); err != nil || records {
		return nil
	}
	return fmt.Errorf(migrationStopped, errNoRecords)
}

func legacyRecord(rel string) bool {
	return rel == legacyWorkspaceFile || filepath.Base(rel) == metaFile || rel == filepath.Join(profileDir, masterProfileName)
}

// A restore made before backups carried the recovery directory has a database
// beside legacy records but no recovery directory, so losing the database
// would re-import stale records. Mark it as imported. The original records are
// not recoverable from it; the marker only makes a later loss require a restore.
func (s *Store) markImported() (marked bool, err error) {
	original := filepath.Join(s.root, originalDir)
	if _, err := os.Lstat(original); !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	legacy, err := s.hasLegacyRecords()
	if err != nil || !legacy {
		return false, err
	}
	if err := os.Mkdir(original, privateDirMode); err != nil {
		return false, appeared(originalDir, err)
	}
	return true, s.flushRoot()
}

// hasLegacyRecords reports whether the folder holds records an import reads.
func (s *Store) hasLegacyRecords() (bool, error) {
	legacy := false
	for _, name := range []string{legacyWorkspaceFile, profileDir, jobsSegment} {
		err := filepath.WalkDir(filepath.Join(s.root, name), func(path string, _ fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(s.root, path)
			if err != nil {
				return err
			}
			if legacyRecord(rel) {
				legacy = true
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			return false, err
		}
		if legacy {
			break
		}
	}
	return legacy, nil
}

// How a file is not as the import read it, and what the Owner does about it.
const (
	importEdited  = "is not as it was imported. Your new text is still in it. Copy that to another folder, put the file back as it is in %s, open the Workspace again, then make the change in Rolecall"
	importAdded   = "was added after the import read the files, so it is not in %s or in your records. Move it to another folder, open the Workspace again, then add what is in it in Rolecall"
	importRemoved = "was removed or renamed after the import read it. Put it back from the copy in %s, open the Workspace again, then make the change in Rolecall"
)

// importChanged is the first file under root that is not as the import read it into files, and
// how it differs, or "".
func importChanged(root string, files map[string][sha256.Size]byte) (name, how string, err error) {
	now, err := workspaceFiles(root, "")
	if err != nil {
		return "", "", err
	}
	for _, sums := range []map[string][sha256.Size]byte{files, now} {
		for _, name := range slices.Sorted(maps.Keys(sums)) {
			was, before := files[name]
			is, after := now[name]
			switch name := filepath.ToSlash(name); {
			case !after:
				return name, importRemoved, nil
			case !before:
				return name, importAdded, nil
			case was != is:
				return name, importEdited, nil
			}
		}
	}
	return "", "", nil
}

// Copy the Workspace contract, including managed and submitted files. Never
// follow links or copy unrelated directories alongside a Workspace.
func workspaceFiles(root, dest string, extra ...string) (map[string][sha256.Size]byte, error) {
	return selectedWorkspaceFiles(root, dest, append(workspaceNames(), extra...)...)
}

// workspaceNames are the parts of the Workspace contract at its root.
func workspaceNames() []string {
	return []string{legacyWorkspaceFile, profileDir, jobsSegment, cvDir, templatesDir, brandFile, gitignoreFile}
}

// selectedWorkspaceFiles hashes the named parts of the Workspace at root, and copies them
// under dest unless dest is "". Every copy is durable when it returns: the copies are
// written first and synced together, which costs far less than a sync after each.
func selectedWorkspaceFiles(root, dest string, names ...string) (map[string][sha256.Size]byte, error) {
	return copyWorkspaceFiles(root, dest, func(rel string) string { return rel }, names...)
}

// copyWorkspaceFiles is selectedWorkspaceFiles writing each file at to(its path) under dest.
// What it gives stays keyed by the path under root.
func copyWorkspaceFiles(root, dest string, to func(string) string, names ...string) (map[string][sha256.Size]byte, error) {
	const copyBufSize = 32 << 10
	copyBuf := make([]byte, copyBufSize)
	files := make(map[string][sha256.Size]byte)
	batch := &durableBatch{}
	for _, name := range names {
		path := filepath.Join(root, name)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			target := filepath.Join(dest, to(rel))
			if entry.IsDir() {
				files[rel+string(filepath.Separator)] = [sha256.Size]byte{}
				if dest != "" {
					batch.dir(filepath.Dir(target))
					batch.dir(target)
					return os.Mkdir(target, privateDirMode)
				}
				return nil
			}
			if !entry.Type().IsRegular() {
				return stopImport(path, &advised{err: errors.New("expected regular Workspace file"), do: fixLink})
			}
			input, err := os.Open(path)
			if err != nil {
				return err
			}
			defer func() { _ = input.Close() }()
			h := sha256.New()
			if dest != "" {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
				if err != nil {
					return err
				}
				_, err = io.CopyBuffer(io.MultiWriter(out, h), input, copyBuf)
				if err = errors.Join(err, out.Close()); err != nil {
					return err
				}
				batch.file(target)
				if err = os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
					return err
				}
			} else if _, err = io.CopyBuffer(h, input, copyBuf); err != nil {
				return err
			}
			files[rel] = [sha256.Size]byte(h.Sum(nil))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, batch.sync()
}
