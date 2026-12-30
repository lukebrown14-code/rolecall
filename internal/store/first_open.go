package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// firstOpenKey is the preference that records that this Rolecall has opened the Workspace,
// so the full backup before the first open (ADR-0025) is saved once, whichever program
// opens it and wherever the Owner moves the backup. It travels with the records: a backup
// saved before it was written, restored, is backed up in its turn. It is no setting, so no
// settings read holds it.
const firstOpenKey = "first_open"

const backupFailed = "Rolecall could not back up the Workspace, so it did not open it. Fix the problem and retry opening: %w"

type firstOpen struct {
	// Backup is where the backup was saved, or "" for a Workspace that needed none.
	Backup string `json:"backup,omitempty"`
	// Seen is true once the Owner has dismissed the notice that says where it is.
	Seen bool `json:"seen,omitempty"`
}

func writeFirstOpen(db execer, record firstOpen) error {
	b, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", firstOpenKey, string(b))
	return err
}

// readFirstOpen is the record, and whether there is one.
func (s *Store) readFirstOpen() (record firstOpen, found bool, err error) {
	var raw string
	err = s.db.QueryRow("SELECT value FROM preferences WHERE name=?", firstOpenKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return record, false, nil
	}
	if err != nil {
		return record, false, err
	}
	return record, true, json.Unmarshal([]byte(raw), &record)
}

// FirstOpenBackup is where the backup taken before the first open was saved, or "" when
// none was, and whether the Owner has dismissed the notice about it.
func (s *Store) FirstOpenBackup() (path string, seen bool) {
	if !s.Imported() {
		return "", false
	}
	record, _, err := s.readFirstOpen()
	if err != nil {
		return "", false
	}
	return record.Backup, record.Seen
}

// DismissFirstOpenBackup records that the Owner has read where the backup is.
func (s *Store) DismissFirstOpenBackup() error {
	return s.exclusively(func(s *Store) error {
		record, found, err := s.readFirstOpen()
		if err != nil || !found {
			return err
		}
		record.Seen = true
		return writeFirstOpen(s.db, record)
	})
}

// backupBeforeOpening saves a restorable copy beside the Workspace before this Rolecall
// changes anything in it: the first time it opens it (ADR-0025), and before an upgrade
// step (ADR-0021). copied is the copy already saved before an import, or "". Rolecall
// never removes these copies.
func (s *Store) backupBeforeOpening(copied string) error {
	version, err := databaseVersion(s.db)
	if err != nil {
		return err
	}
	_, opened, err := s.readFirstOpen()
	if err != nil {
		return err
	}
	// An import has just been made from the files copied holds, so it needs no second copy.
	first := !opened || copied != ""
	if version < schemaVersion || (first && copied == "") {
		if copied, err = s.backupBeside(version, s.Backup); err != nil {
			return err
		}
	}
	if !first {
		return nil
	}
	return writeFirstOpen(s.db, firstOpen{Backup: copied})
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
// cannot read, before the import changes it. It returns "" when there is nothing to
// import, so that no other folder is ever copied.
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
	// Version 0 is the Workspace before the database.
	return s.backupBeside(0, s.copyFolder)
}

// copyFolder copies everything in the Workspace folder to dest, which appears only once
// the copy is complete, on disk and the same as the Workspace.
func (s *Store) copyFolder(dest string) error {
	root, err := resolve(s.root)
	if err != nil {
		return err
	}
	return publishCopy([]string{root}, dest, func(stage string) error {
		copied, err := folderFiles(root, stage)
		if err != nil {
			return err
		}
		// External editors do not take the Workspace lock.
		for _, folder := range []string{root, stage} {
			now, err := folderFiles(folder, "")
			if err != nil {
				return err
			}
			if !maps.Equal(copied, now) {
				return errors.New("Workspace files changed during backup. Retry after saving edits")
			}
		}
		return nil
	})
}

// folderFiles is selectedWorkspaceFiles for every file under root but the lock, the
// Owner's own included. A link among the Workspace's parts is refused, as the import
// refuses it; one elsewhere is copied as the link it is.
func folderFiles(root, dest string) (map[string][sha256.Size]byte, error) {
	files := map[string][sha256.Size]byte{}
	batch := &durableBatch{}
	parts := append(workspaceNames(), originalDir, versionsDir)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || rel == lockFile {
			return err
		}
		target := filepath.Join(dest, rel)
		part, _, _ := strings.Cut(rel, string(filepath.Separator))
		switch {
		case entry.IsDir():
			files[rel+string(filepath.Separator)] = [sha256.Size]byte{}
			if dest == "" {
				return nil
			}
			batch.dir(filepath.Dir(target))
			batch.dir(target)
			return os.Mkdir(target, privateDirMode)
		case entry.Type().IsRegular():
			files[rel], err = copyFile(path, dest, target, batch)
			return err
		case slices.Contains(parts, part):
			return fmt.Errorf("%s: expected regular Workspace file", rel)
		case entry.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			files[rel] = sha256.Sum256([]byte("link " + link))
			if dest == "" {
				return nil
			}
			batch.dir(filepath.Dir(target))
			return os.Symlink(link, target)
		}
		return nil // a pipe or socket holds nothing to keep
	})
	if err != nil {
		return nil, err
	}
	return files, batch.sync()
}

// copyFile hashes the file at path and, unless dest is "", copies it to target, keeping
// its modification time.
func copyFile(path, dest, target string, batch *durableBatch) (sum [sha256.Size]byte, err error) {
	input, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer func() { _ = input.Close() }()
	h := sha256.New()
	if dest == "" {
		_, err = io.Copy(h, input)
		return [sha256.Size]byte(h.Sum(nil)), err
	}
	info, err := input.Stat()
	if err != nil {
		return sum, err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
	if err != nil {
		return sum, err
	}
	_, err = io.Copy(io.MultiWriter(out, h), input)
	if err = errors.Join(err, out.Close()); err != nil {
		return sum, err
	}
	batch.file(target)
	batch.dir(filepath.Dir(target))
	return [sha256.Size]byte(h.Sum(nil)), os.Chtimes(target, info.ModTime(), info.ModTime())
}
