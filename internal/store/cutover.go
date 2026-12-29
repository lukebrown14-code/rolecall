package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/thirdparty/fsnotify"
)

const (
	legacyWorkspaceFile = "workspace.json"
	profileDir          = "profile"
	databaseName        = "rolecall.sqlite"
	originalDir         = ".rolecall-original"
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
	err = s.exclusively(func(locked *Store) error {
		if _, err := os.Lstat(filepath.Join(s.root, databaseName)); errors.Is(err, os.ErrNotExist) {
			err := locked.cutover(report)
			report(ImportProgress{Step: ImportDone})
			if err != nil {
				return fmt.Errorf("Workspace migration stopped. Original files retained. Fix the problem and retry opening: %w", err)
			}
		} else if err != nil {
			return err
		}
		if err := locked.openDatabase(true); err != nil {
			return err
		}
		if err := locked.markImported(); err != nil {
			_ = locked.Close()
			return err
		}
		if err := locked.backupBeforeUpgrade(); err != nil {
			_ = locked.Close()
			return fmt.Errorf("Rolecall could not back up the Workspace, so it was not upgraded. Fix the problem and retry opening: %w", err)
		}
		if err := locked.upgradeWorkspace(); err != nil {
			_ = locked.Close()
			return fmt.Errorf("upgrade Workspace: %w", err)
		}
		if err := locked.tightenModes(); err != nil {
			_ = locked.Close()
			return err
		}
		s.applications, s.settingsDB = locked.applications, locked.settingsDB
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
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

// backupBeforeUpgrade saves a restorable copy beside the Workspace before the first upgrade
// step changes the database (ADR-0021). A current database needs none. Rolecall never
// removes these copies.
func (s *Store) backupBeforeUpgrade() error {
	version, err := databaseVersion(s.applications)
	if err != nil || version >= schemaVersion {
		return err
	}
	root, err := resolve(s.root)
	if err != nil {
		return err
	}
	return s.Backup(fmt.Sprintf("%s-backup-v%d-%s", root, version, time.Now().Format("20060102-150405.000")))
}

// Upgrade only on writer startup, which holds the Workspace lock. Inspection must leave
// older databases intact.
func (s *Store) upgradeWorkspace() error {
	if err := s.migrate(); err != nil {
		return err
	}
	return s.recoverDocuments()
}

func (s *Store) Close() error {
	if s.applications != nil {
		return s.applications.Close()
	}
	if s.settingsDB != nil {
		return s.settingsDB.Close()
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
	s.applications, s.settingsDB = db, db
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

func (s *Store) cutover(report func(ImportProgress)) error {
	original := filepath.Join(s.root, originalDir)
	if err := s.unlinked(original); err != nil {
		return err
	}
	if _, err := os.Lstat(original); errors.Is(err, os.ErrNotExist) {
		if err = s.prepareOriginal(original, report); err != nil {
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
	if err = verifyOriginal(s.root, original); err != nil {
		return err
	}
	if err = s.publishImportedVersions(original); err != nil {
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
	const versions = ".versions"
	imported, err := selectedWorkspaceFiles(original, "", versions)
	if err != nil || len(imported) == 0 {
		return err
	}
	dest := filepath.Join(s.root, versions)
	if _, err := os.Lstat(dest); err == nil {
		current, err := selectedWorkspaceFiles(s.root, "", versions)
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
	copied, err := selectedWorkspaceFiles(original, stage, versions)
	if err != nil {
		return err
	}
	if !maps.Equal(imported, copied) {
		return errors.New("imported Document versions changed during publication")
	}
	if err := os.Rename(filepath.Join(stage, versions), dest); err != nil {
		return err
	}
	return s.fs().SyncDir(s.root)
}

func (s *Store) prepareOriginal(original string, report func(ImportProgress)) (err error) {
	stage, err := os.MkdirTemp(s.root, ".rolecall-import-")
	if err != nil {
		return err
	}
	defer func() {
		// Report the repairable source, not a temporary path that no longer exists.
		if err != nil {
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
	if err = importDatabase(stage, report); err != nil {
		return err
	}
	report(ImportProgress{Step: ImportChecking})
	if err = verifyOriginal(s.root, stage); err != nil {
		return err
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
			return err
		}
		if legacy {
			break
		}
	}
	if !legacy {
		return nil
	}
	if err := os.Mkdir(original, privateDirMode); err != nil {
		return err
	}
	return s.fs().SyncDir(s.root)
}

func verifyOriginal(root, original string) error {
	src, err := workspaceFiles(root, "")
	if err != nil {
		return err
	}
	dst, err := workspaceFiles(original, "")
	if err != nil {
		return err
	}
	if !maps.Equal(src, dst) {
		return errors.New("Workspace files changed during migration")
	}
	return nil
}

// Copy the Workspace contract, including managed and submitted files. Never
// follow links or copy unrelated directories alongside a Workspace.
func workspaceFiles(root, dest string, extra ...string) (map[string][sha256.Size]byte, error) {
	return selectedWorkspaceFiles(root, dest, append(workspaceNames(), extra...)...)
}

// workspaceNames are the parts of the Workspace contract at its root.
func workspaceNames() []string {
	return []string{legacyWorkspaceFile, profileDir, jobsSegment, "cv", "templates", "brand.typ", ".gitignore"}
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

// commitFallbackInterval is the slow fallback poll used when fsnotify is watching the
// Workspace folder for database writes, avoiding 5x/sec idle PRAGMA data_version queries.
const commitFallbackInterval = 5 * time.Second

// WatchCommits observes commits from every writer, including other processes.
// SQLite data_version is comparable only on the same connection. Reserve one
// before the first HTTP request so there's no gap in which to miss a commit.
func (s *Store) WatchCommits(done <-chan struct{}, interval time.Duration, refresh func()) error {
	db := s.applications
	if db == nil {
		db = s.settingsDB
	}
	if db == nil {
		return nil
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		return err
	}
	version := func() (int64, error) {
		var v int64
		err := conn.QueryRowContext(context.Background(), "PRAGMA data_version").Scan(&v)
		return v, err
	}
	last, err := version()
	if err != nil {
		_ = conn.Close()
		return err
	}
	var fsw *fsnotify.Watcher
	if w, err := fsnotify.NewWatcher(); err == nil {
		if err := w.Add(s.root); err == nil {
			fsw = w
		} else {
			_ = w.Close()
		}
	}
	go func() {
		defer func() { _ = conn.Close() }()
		if fsw != nil {
			defer func() { _ = fsw.Close() }()
			s.watchCommitsFS(done, fsw, interval, last, version, refresh)
			return
		}
		s.pollCommits(done, interval, last, version, refresh)
	}()
	return nil
}

func isDatabaseFile(name string) bool {
	base := filepath.Base(name)
	return base == databaseName || base == databaseName+"-wal"
}

func (s *Store) watchCommitsFS(done <-chan struct{}, fsw *fsnotify.Watcher, interval time.Duration, last int64, version func() (int64, error), refresh func()) {
	fallback := max(interval, commitFallbackInterval)
	tick := time.NewTicker(fallback)
	defer tick.Stop()
	check := s.commitCheck(last, version, refresh)
	var pending <-chan time.Time
	var timer *time.Timer
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			pending = nil
		}
	}
	defer stopTimer()
	for {
		select {
		case <-done:
			return
		case ev, ok := <-fsw.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod || !isDatabaseFile(ev.Name) {
				continue
			}
			if timer == nil {
				timer = time.NewTimer(interval)
				pending = timer.C
			}
		case _, ok := <-fsw.Errors:
			if !ok {
				return
			}
			check()
		case <-pending:
			timer = nil
			pending = nil
			check()
		case <-tick.C:
			check()
		}
	}
}

// pollCommits calls refresh each time version, asked every interval until done, moves on
// from last.
func (s *Store) pollCommits(done <-chan struct{}, interval time.Duration, last int64, version func() (int64, error), refresh func()) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	check := s.commitCheck(last, version, refresh)
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			check()
		}
	}
}

// commitCheck returns a check that calls refresh when version has moved on since the one
// before. A failing check is recorded in the activity log once, until it succeeds or fails
// another way, so a lasting fault does not fill the log.
func (s *Store) commitCheck(last int64, version func() (int64, error), refresh func()) func() {
	failed := ""
	return func() {
		v, err := version()
		if err != nil {
			if err.Error() != failed {
				failed = err.Error()
				s.RecordActivity(Activity{Event: "background", Source: "commit_watch", Outcome: "failed", Error: failed})
			}
			return
		}
		failed = ""
		if v != last {
			last = v
			refresh()
		}
	}
}
