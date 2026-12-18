package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const backupSeal = "rolecall-backup.sha256"

// Hash both names and contents, including empty directories, in portable order.
func backupDigest(files map[string][sha256.Size]byte) string {
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		_, _ = fmt.Fprintf(h, "%q %x\n", filepath.ToSlash(name), files[name])
	}
	return fmt.Sprintf("Rolecall backup v1 %x\n", h.Sum(nil))
}

// Backup takes a SQLite snapshot and copies managed files under one writer lock.
func (s *Store) Backup(dest string) error {
	if s.applications == nil || s.settingsDB == nil {
		return errors.New("open a complete Workspace before backing up")
	}
	return s.exclusively(func(s *Store) error {
		return publishCopy([]string{s.root}, dest, func(stage string) error {
			db := filepath.Join(stage, databaseName)
			if _, err := s.applications.Exec("VACUUM INTO ?", db); err != nil {
				return err
			}
			if err := os.Chmod(db, privateFileMode); err != nil {
				return err
			}
			files, err := workspaceFiles(s.root, stage, ".versions")
			if err != nil {
				return err
			}
			// External editors do not take the Workspace lock.
			current, err := workspaceFiles(s.root, "", ".versions")
			if err != nil {
				return err
			}
			if !maps.Equal(files, current) {
				return errors.New("Workspace files changed during backup. Retry after saving edits")
			}
			snapshot, err := workspaceFiles(stage, "", ".versions", databaseName)
			if err != nil {
				return err
			}
			return atomicWrite(nil, filepath.Join(stage, backupSeal), []byte(backupDigest(snapshot)), privateFileMode)
		})
	})
}

// RestoreBackup publishes a separate Workspace without opening the active one.
func RestoreBackup(source, dest string, protected ...string) error {
	if !filepath.IsAbs(source) {
		return errors.New("enter the full path of the backup folder")
	}
	return publishCopy(append(protected, source), dest, func(stage string) error {
		seal, err := readRegular(filepath.Join(source, backupSeal))
		if err != nil {
			return fmt.Errorf("expected a Rolecall backup folder: %w", err)
		}
		files, err := workspaceFiles(source, stage, ".versions", databaseName)
		if err != nil {
			return err
		}
		if string(seal) != backupDigest(files) {
			return errors.New("backup is damaged or incomplete")
		}
		return nil
	})
}

func publishCopy(protected []string, dest string, copyFiles func(string) error) error {
	if !filepath.IsAbs(dest) {
		return errors.New("choose an absolute path for a new folder")
	}
	dest = filepath.Clean(dest)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return errors.New("destination already exists")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return err
	}
	for _, source := range protected {
		root, err := resolve(source)
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(root, parent); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return errors.New("choose a folder outside the Workspace and backup")
		}
	}
	stage, err := os.MkdirTemp(parent, ".rolecall-copy-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err = copyFiles(stage); err != nil {
		return err
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return err
	}
	if err = errors.Join(validateSnapshot(db, stage), db.Close()); err != nil {
		return err
	}
	if err = os.Rename(stage, dest); err != nil {
		return err
	}
	return osFiles{}.SyncDir(parent)
}

func validateSnapshot(db *sql.DB, root string) error {
	if err := checkDatabase(db); err != nil {
		return err
	}
	if err := checkIntegrity(db); err != nil {
		return err
	}
	rows, err := db.Query("SELECT DISTINCT application_id, lower(hex(digest)) FROM document_versions WHERE pending=0")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var digest string
		if err := rows.Scan(&id, &digest); err != nil {
			return err
		}
		data, err := readRegular(filepath.Join(root, ".versions", fmt.Sprint(id), digest))
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
			return errors.New("damaged Document history")
		}
	}
	return rows.Err()
}
