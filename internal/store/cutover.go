package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
func OpenWorkspace(root string) (*Store, error) { return OpenWorkspaceReporting(root, nil) }

// OpenWorkspaceReporting is OpenWorkspace telling report, when it is not nil, how a
// one-time import of a legacy Workspace is going. It is not called when nothing is imported.
func OpenWorkspaceReporting(root string, report func(ImportProgress)) (*Store, error) {
	if _, err := os.Lstat(filepath.Join(root, backupSeal)); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("restore this backup to a new Workspace before opening it")
	}
	if err := refuseProgramFolder(root); err != nil {
		return nil, err
	}
	s, err := openFolder(root, nil)
	if err != nil {
		return nil, err
	}
	if report == nil {
		report = func(ImportProgress) {}
	}
	held := false
	err = s.exclusively(func(locked *Store) error {
		held = true
		imported := false
		for try := 1; ; try++ {
			first, err := locked.open(report, &imported)
			if errors.Is(err, errChanged) && try < copyTries {
				continue // every step starts again from what is there now
			}
			if err == nil {
				s.db, s.unrecorded = locked.db, first
			}
			return err
		}
	})
	if !held && errors.Is(err, ErrLocked) {
		err = openingLocked{err}
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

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
	if err := atStep(stepStart); err != nil {
		return nil, err
	}
	var first *savedBackup
	if _, err := os.Lstat(filepath.Join(s.root, databaseName)); errors.Is(err, os.ErrNotExist) {
		if first, err = s.copyBeforeImport(); err != nil {
			return nil, backupError(err)
		}
		err = s.cutover(report, first)
		report(ImportProgress{Step: ImportDone})
		if err != nil {
			return nil, fmt.Errorf("Workspace migration stopped. Original files retained. Fix the problem and retry opening: %w", err)
		}
		*imported = true
		if err := atStep(stepImported); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := s.openDatabase(true); err != nil {
		return nil, err
	}
	watch, err := watchDatabase(s.db)
	if err != nil {
		return nil, err
	}
	defer func() { _ = watch.conn.Close() }()
	if err := atStep(stepOpened); err != nil {
		return nil, err
	}
	// Before anything below changes the Workspace. An import from an older release's
	// interrupted one may still need upgrading: the backup before it holds that too.
	if first == nil {
		if first, err = s.backupBeforeOpening(watch); err != nil {
			return nil, backupError(err)
		}
	}
	if err := s.markImported(); err != nil {
		return nil, err
	}
	if err := atStep(stepRecovery); err != nil {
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
	if err := atStep(stepUpgraded); err != nil {
		return nil, err
	}
	if first == nil {
		return nil, nil
	}
	if err := s.syncFolders(); err != nil {
		return nil, fmt.Errorf("make the Workspace durable: %w", err)
	}
	if err := atStep(stepSynced); err != nil {
		return nil, err
	}
	if err := watch.unchanged(); err != nil {
		return nil, err
	}
	root, err := resolve(s.root)
	if err != nil {
		return nil, err
	}
	if err := first.stillHolds(root, true); err != nil {
		return nil, err
	}
	// Last, so that an open that stops part way is still not the first. The backup is saved, so
	// a database that cannot be written, which opens all the same, is no reason to stop: the
	// next open finds that backup again.
	record := recordOf(first.path, first.list)
	if s.markOpened(record) != nil {
		return &record, nil
	}
	return nil, nil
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

// tightenModes makes the Workspace private (ADR-0005) when a writer opens one copied or
// restored with looser modes: the root, which closes everything below it to other users,
// and the files Rolecall keeps whole Workspace state in. Only group and other bits are
// cleared, so a stricter mode stays. A path owned by another user is left for doctor.
func (s *Store) tightenModes() error {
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
	return s.recoverDocuments()
}

// Close waits for every write in progress, whoever asked for it, then closes the database. A
// write that begins later is refused. A change given to Exclusively must not call it: see there.
func (s *Store) Close() error {
	if s.locked {
		return errCloseInside
	}
	s.lock.close()
	if s.Imported() {
		return s.db.Close()
	}
	return nil
}

// openDatabase opens rolecall.sqlite for a writer, which upgrades an older version next,
// or for inspection (writer false), which needs the current one.
func (s *Store) openDatabase(writer bool) error {
	db, err := workspaceDB(s.root)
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
	s.db = db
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

func checkIntegrity(db *sql.DB) error {
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("database integrity check failed")
	}
	var invalid bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("unmatched database references")
	}
	return nil
}

func (s *Store) cutover(report func(ImportProgress), saved *savedBackup) error {
	original := filepath.Join(s.root, originalDir)
	if err := s.unlinked(original); err != nil {
		return err
	}
	if _, err := os.Lstat(original); errors.Is(err, os.ErrNotExist) {
		if err = s.prepareOriginal(original, report, saved); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	// A crash after publishing the recovery directory but before moving
	// the database leaves this same step to finish on the next startup.
	staged := filepath.Join(original, databaseName)
	if _, err := os.Lstat(staged); err != nil {
		return fmt.Errorf("missing rolecall.sqlite beside an existing recovery copy. Restore the database before reopening: %w", err)
	}
	db, err := workspaceDB(original)
	if err != nil {
		return err
	}
	err = checkDatabase(db, true)
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	report(ImportProgress{Step: ImportChecking})
	if err = atStep(stepStaged); err != nil {
		return err
	}
	// An import that an earlier try left ready is of the files as they were then.
	files, err := workspaceFiles(original, "")
	if err != nil {
		return err
	}
	if changed, err := importChanged(s.root, files); err != nil {
		return err
	} else if changed != "" {
		return fmt.Errorf("Workspace files changed during migration: %s is not as it was imported. Put it back as it is in %s, then open the Workspace again", DisplayText(changed), originalDir)
	}
	if err = saved.importsSame(files); err != nil {
		return err
	}
	if err = s.publishImportedVersions(original); err != nil {
		return err
	}
	if err = atStep(stepVersions); err != nil {
		return err
	}
	// Another program may have put a database there since the import began.
	if _, err = os.Lstat(filepath.Join(s.root, databaseName)); err == nil {
		return fmt.Errorf("%s %w", databaseName, errChanged)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.Rename(staged, filepath.Join(s.root, databaseName)); err != nil {
		return err
	}
	return s.fs().SyncDir(s.root)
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
		return s.fs().SyncDir(s.root)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(s.root, ".rolecall-versions-")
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
	if err := os.Rename(filepath.Join(stage, versionsDir), dest); err != nil {
		return err
	}
	return s.fs().SyncDir(s.root)
}

func (s *Store) prepareOriginal(original string, report func(ImportProgress), saved *savedBackup) (err error) {
	stage, err := os.MkdirTemp(s.root, ".rolecall-import-")
	if err != nil {
		return err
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
		return err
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
		return errors.New("no rolecall.sqlite or legacy Workspace records found. Restore a complete Workspace or create a new Workspace in the Desktop app")
	}
	if err = saved.importsSame(files); err != nil {
		return err
	}
	if err = atStep(stepTaken); err != nil {
		return err
	}
	if err = importDatabase(stage, report); err != nil {
		return err
	}
	report(ImportProgress{Step: ImportChecking})
	if changed, err := importChanged(s.root, files); err != nil {
		return err
	} else if changed != "" {
		return fmt.Errorf("%s %w", DisplayText(changed), errChanged)
	}
	if err = os.Rename(stage, original); err != nil {
		return err
	}
	return s.fs().SyncDir(s.root)
}

func legacyRecord(rel string) bool {
	return rel == legacyWorkspaceFile || filepath.Base(rel) == metaFile || rel == filepath.Join(profileDir, masterProfileName)
}

// A restore made before backups carried the recovery directory has a database
// beside legacy records but no recovery directory, so losing the database
// would re-import stale records. Mark it as imported. The original records are
// not recoverable from it; the marker only makes a later loss require a restore.
func (s *Store) markImported() error {
	original := filepath.Join(s.root, originalDir)
	if _, err := os.Lstat(original); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	legacy, err := s.hasLegacyRecords()
	if err != nil || !legacy {
		return err
	}
	if err := os.Mkdir(original, privateDirMode); err != nil {
		return err
	}
	return s.fs().SyncDir(s.root)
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

// importChanged is the first file or folder under root that is not as the import read it into
// files, or "".
func importChanged(root string, files map[string][sha256.Size]byte) (string, error) {
	now, err := workspaceFiles(root, "")
	if err != nil {
		return "", err
	}
	for _, sums := range []map[string][sha256.Size]byte{files, now} {
		for _, name := range slices.Sorted(maps.Keys(sums)) {
			was, before := files[name]
			if is, after := now[name]; was != is || before != after {
				return filepath.ToSlash(name), nil
			}
		}
	}
	return "", nil
}

// Copy the Workspace contract, including managed and submitted files. Never
// follow links or copy unrelated directories alongside a Workspace.
func workspaceFiles(root, dest string, extra ...string) (map[string][sha256.Size]byte, error) {
	return selectedWorkspaceFiles(root, dest, append(workspaceNames(), extra...)...)
}

// workspaceNames are the parts of the Workspace contract at its root.
func workspaceNames() []string {
	return []string{legacyWorkspaceFile, profileDir, jobsSegment, cvDir, "templates", "brand.typ", gitignoreFile}
}

// selectedWorkspaceFiles hashes the named parts of the Workspace at root, and copies them
// under dest unless dest is "". Every copy is durable when it returns: the copies are
// written first and synced together, which costs far less than a sync after each.
func selectedWorkspaceFiles(root, dest string, names ...string) (map[string][sha256.Size]byte, error) {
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
			target := filepath.Join(dest, rel)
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
				return fmt.Errorf("%s: expected regular Workspace file", rel)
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
