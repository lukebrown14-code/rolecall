package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	keptUpdateBackups  = 3
	updateBackupMarker = "rolecall-update-backup.txt"
)

// BackupForUpdate saves a fresh whole backup before retiring older update backups.
// The marker inside each backup binds it to its original path and contents list.
func (s *Store) BackupForUpdate(ctx context.Context) (string, error) {
	var dest string
	err := s.Exclusively(ctx, func(held *Store) error {
		root, err := resolve(held.root)
		if err != nil {
			return err
		}
		version, err := databaseVersion(held.db)
		if err != nil {
			return err
		}
		dbPath := filepath.Join(root, databaseName)
		info, err := os.Lstat(dbPath)
		if err != nil {
			return err
		}
		watch, err := watchDatabase(held.db, dbPath, info)
		if err != nil {
			return err
		}
		defer func() { _ = watch.conn.Close() }()
		// Keep one retention set across database formats.
		prefix := strings.TrimSuffix(backupPrefix(root, 0), "v0-") + "update-"
		dest = prefix + time.Now().UTC().Format("20060102-150405.000000000-") + rand.Text()
		if _, err := held.saveWholeBackup(dest, version, true, watch, true); err != nil {
			return err
		}
		return retireUpdateBackups(root, prefix, dest)
	})
	if err != nil {
		return "", err
	}
	return dest, nil
}

func retireUpdateBackups(root, prefix, latest string) error {
	parent, stem := filepath.Dir(prefix), filepath.Base(prefix)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	var older []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), stem) {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		if path != latest && isUpdateBackup(root, path, path) {
			older = append(older, path)
		}
	}
	slices.Reverse(older)
	for _, path := range older[min(len(older), keptUpdateBackups-1):] {
		if err := retireUpdateBackup(root, path); err != nil {
			return err
		}
	}
	return nil
}

func isUpdateBackup(root, path, original string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	marker, err := readRegular(filepath.Join(path, updateBackupMarker))
	if err != nil {
		return false
	}
	list, err := readRegular(filepath.Join(path, backupListName))
	return err == nil && bytes.Equal(marker, updateBackupMark(root, original, list))
}

func updateBackupMark(root, dest string, list []byte) []byte {
	return fmt.Appendf(nil, "Rolecall update backup v1\n%x\n%x\n%x\n", sha256.Sum256([]byte(root)), sha256.Sum256([]byte(dest)), sha256.Sum256(list))
}

func retireUpdateBackup(root, path string) error {
	pending, err := os.MkdirTemp(filepath.Dir(path), ".rolecall-retiring-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(pending) }()
	moved := filepath.Join(pending, filepath.Base(path))
	if err := publishNew(path, moved); err != nil {
		return err
	}
	// Recheck after the rename. The Owner may have put a different backup at path.
	if !isUpdateBackup(root, moved, path) {
		return errors.Join(errors.New("a backup moved while Rolecall was tidying old update backups"), publishNew(moved, path))
	}
	return os.RemoveAll(moved)
}
