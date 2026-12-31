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
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

const (
	keptUpdateBackups  = 3
	updateBackupMarker = "rolecall-update-backup.txt"
	updateWorkspaceID  = ".rolecall-update-id"
	workspaceIDLength  = 26
)

// UpdateBackup is a saved, restorable copy. It stays separate from backups of
// successful updates until the installer has accepted the package.
type UpdateBackup struct {
	owner    *Store
	path     string
	identity string
	prefix   string
	// unconfirmed is true when the disk cannot confirm the backup. No older one then goes for it.
	unconfirmed bool
}

// BackupForUpdate saves a fresh whole backup before any update files are fetched.
func (s *Store) BackupForUpdate(ctx context.Context) (UpdateBackup, error) {
	var backup UpdateBackup
	err := s.Exclusively(ctx, func(held *Store) error {
		root, err := resolve(held.root)
		if err != nil {
			return err
		}
		identity, err := held.updateIdentity()
		if err != nil {
			return err
		}
		version, err := databaseVersion(held.db)
		if err != nil {
			return err
		}
		watch, err := watchDatabase(held.db, held.opened.path, held.opened.file)
		if err != nil {
			return err
		}
		defer func() { _ = watch.conn.Close() }()
		// Keep one retention set across database formats.
		prefix := strings.TrimSuffix(backupPrefix(root, 0), "v0-") + "update-"
		dest := prefix + time.Now().UTC().Format("20060102-150405.000000000-") + rand.Text()
		saved, err := held.saveWholeBackup(dest, version, true, false, watch, identity)
		if err != nil {
			return err
		}
		held.noteBackup(saved.exposed)
		backup = UpdateBackup{owner: s, path: dest, identity: identity, prefix: prefix, unconfirmed: saved.unconfirmed}
		backup.retire(false)
		return nil
	})
	return backup, err
}

func (s *Store) updateIdentity() (string, error) {
	path := filepath.Join(s.root, updateWorkspaceID)
	data, err := readRegular(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		id := rand.Text()
		return id, s.atomicWrite(path, []byte(id+"\n"), privateFileMode)
	case err != nil:
		return "", err
	default:
		id, newline := strings.CutSuffix(string(data), "\n")
		if !newline || len(id) < workspaceIDLength || strings.ContainsFunc(id, func(r rune) bool {
			return !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567", r)
		}) {
			return "", errors.New("the Workspace's update ID is damaged")
		}
		return id, nil
	}
}

// HandedOver records a successful handoff. Neither recording it nor retiring an
// older copy can undo the installer's acceptance of the verified download.
func (b UpdateBackup) HandedOver(ctx context.Context) {
	_ = b.owner.Exclusively(ctx, func(held *Store) error {
		id, err := readRegular(filepath.Join(held.root, updateWorkspaceID))
		if err != nil || string(id) != b.identity+"\n" {
			return err
		}
		seal, list, err := sealAndList(b.path)
		if err != nil || !isUpdateBackup(b.identity, b.path, b.path, false) {
			return err
		}
		if err := held.atomicWrite(filepath.Join(b.path, updateBackupMarker), updateBackupMark(b.identity, b.path, list, seal, true), privateFileMode); err != nil {
			return err
		}
		b.retire(true)
		return nil
	})
}

// Retire only the excess checked copies of this Workspace and of this outcome.
// Inaccessible or modified folders are left for the Owner.
func (b UpdateBackup) retire(handedOver bool) {
	if b.unconfirmed {
		return
	}
	parent, stem := filepath.Dir(b.prefix), filepath.Base(b.prefix)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	slices.Reverse(entries)
	kept := 1 // The copy from this attempt is always kept.
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), stem) {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		if path == b.path || !isUpdateBackup(b.identity, path, path, handedOver) {
			continue
		}
		if kept < keptUpdateBackups {
			kept++
		} else {
			b.retireOne(path, handedOver)
		}
	}
}

func isUpdateBackup(id, path, original string, handedOver bool) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	marker, err := readRegular(filepath.Join(path, updateBackupMarker))
	if err != nil {
		return false
	}
	seal, data, err := sealAndList(path)
	if err != nil || !bytes.Equal(marker, updateBackupMark(id, original, data, seal, handedOver)) {
		return false
	}
	list, err := parseBackupList(data)
	if err != nil || (string(seal) != wholeSeal && string(seal) != backupDigest(list.sums())) {
		return false
	}
	extra, err := list.unlisted(path)
	if err != nil || !slices.Equal(extra, []string{updateBackupMarker}) {
		return false
	}
	for name, entry := range list.entries {
		stored := filepath.Join(path, filepath.FromSlash(entry.stored))
		switch entry.kind {
		case notHeld:
			if entry.unstorable() {
				if !list.isNothingNew(path, stored) {
					return false
				}
				continue
			}
			// Under what the backup holds as no folder, there is nothing to look for.
			if i := strings.LastIndex(name, "/"); i > 0 && list.entries[name[:i]].kind != heldFolder {
				continue
			}
			if _, err := os.Lstat(stored); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		case heldFolder:
			info, err := os.Lstat(stored)
			if err != nil || !info.IsDir() {
				return false
			}
		case heldLink:
			link, err := os.Readlink(stored)
			if err != nil || link != entry.is {
				return false
			}
		}
	}
	_, err = list.checkCopy(path, "", nil)
	return err == nil
}

// isNothingNew reports that at, the place in backup of what its disk could not store, has nothing, or
// what the backup holds under a name that the disk takes for the same one.
func (l backupList) isNothingNew(backup, at string) bool {
	info, err := identify(at)
	if err != nil {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || badName(err)
	}
	for _, e := range l.entries {
		if e.kind == notHeld {
			continue
		}
		if held, err := identify(filepath.Join(backup, filepath.FromSlash(e.stored))); err == nil && os.SameFile(held, info) {
			return true
		}
	}
	return false
}

const updateBackupMarkHead = "Rolecall update backup v"

// updateBackupMarkForm is the whole of what updateBackupMark writes.
var updateBackupMarkForm = regexp.MustCompile(`\A` + updateBackupMarkHead + `2\n[A-Z2-7]+\n(?:[0-9a-f]{64}\n){3}(?:true|false)\n\z`)

// isUpdateMark reports that name, in the backup at source, is an update backup's mark, not a file
// of that name that someone else put there.
func isUpdateMark(source, name string) bool {
	if name != updateBackupMarker {
		return false
	}
	data, err := readRegular(filepath.Join(source, name))
	return err == nil && updateBackupMarkForm.Match(data)
}

func updateBackupMark(id, dest string, list, seal []byte, handedOver bool) []byte {
	return fmt.Appendf(nil, updateBackupMarkHead+"2\n%s\n%x\n%x\n%x\n%t\n", id, sha256.Sum256([]byte(dest)), sha256.Sum256(list), sha256.Sum256(seal), handedOver)
}

func (b UpdateBackup) retireOne(path string, handedOver bool) {
	if info, err := os.Lstat(path); err != nil || info.Mode().Perm()&0o200 == 0 {
		return
	}
	pending, exposed, err := private.MkdirTemp(filepath.Dir(path), ".rolecall-retiring-")
	if err != nil {
		return
	}
	b.owner.noteBackup(exposed)
	defer func() { _ = os.Remove(pending) }()
	moved := filepath.Join(pending, filepath.Base(path))
	// The Workspace is locked, and a later update tries again, so a busy copy is not waited for.
	if err := publishOnce(path, moved); err != nil {
		return
	}
	// Recheck after the rename in case the Owner put a different backup at path.
	if !isUpdateBackup(b.identity, moved, path, handedOver) || os.RemoveAll(moved) != nil {
		_ = publishNew(moved, path)
	}
}
