package store

import (
	"crypto/sha256"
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

// wholeSeal covers every file of a backup that holds the whole folder, the Owner's own
// files among them. backupSeal covers the Workspace's parts, as every release reads it.
const wholeSeal = "rolecall-backup-all.sha256"

// asFoundSeal replaces the digest in backupSeal when the records and the files disagreed:
// only a restore that reads wholeSeal can tell such a backup from a damaged one.
const asFoundSeal = "Rolecall backup as found v1\n"

// sideFiles come and go with an open database, and hold nothing a snapshot lacks.
var sideFiles = []string{databaseName + "-wal", databaseName + "-shm", databaseName + "-journal"}

// tree says which files of a folder a copy takes, and what it does with those it cannot.
type tree struct {
	// skip reports a path, relative to the folder, that the copy leaves out.
	skip func(rel string, entry fs.DirEntry) bool
	// links takes a link among the Workspace's parts as the link it is, and reports it.
	// Without it, as for an import, such a link stops the copy.
	links bool
}

// treeCopy is what one walk of a tree found.
type treeCopy struct {
	files map[string][sha256.Size]byte
	// odd are links and special files among the Workspace's parts.
	odd []string
	// missed are files of the Owner's own, outside the parts, that could not be read.
	missed []string
}

// workspacePart reports a path in one of the parts Rolecall reads or writes. Every other
// file is the Owner's own.
func workspacePart(rel string) bool {
	part, _, _ := strings.Cut(rel, string(filepath.Separator))
	return slices.Contains(append(workspaceNames(), originalDir, versionsDir, resumeSourcesDir, databaseName), part)
}

// ownFiles reports the files at a folder's root that are no part of what a snapshot of
// it holds: the lock, the seals and the database's side files, and the activity log, which
// grows while it is copied and so is copied apart.
func ownFiles(rel string, entry fs.DirEntry) bool {
	return rel == lockFile || rel == backupSeal || rel == wholeSeal || slices.Contains(sideFiles, rel) ||
		slices.Contains(activityNames, rel) && entry.Type().IsRegular()
}

// importCopy is what the copy before an import takes: everything in a folder that is
// plainly a Rolecall Workspace, and otherwise only the parts an import reads, so that a
// folder that merely has a file of the same name is not copied.
func importCopy(root string) tree {
	known := knownWorkspace(root)
	return tree{skip: func(rel string, entry fs.DirEntry) bool {
		return ownFiles(rel, entry) || !known && !workspacePart(rel)
	}}
}

// knownWorkspace reports a folder that holds a Profile or an Application as Rolecall
// writes them.
func knownWorkspace(root string) bool {
	if info, err := os.Lstat(filepath.Join(root, profileDir, masterProfileName)); err == nil && info.Mode().IsRegular() {
		return true
	}
	found, err := filepath.Glob(filepath.Join(globLiteral(root), jobsSegment, "*", "*", metaFile))
	return err == nil && len(found) > 0
}

func globLiteral(path string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(path)
}

// walk hashes the files t takes from root, and copies them under dest unless dest is "".
// Every copy is durable when it returns.
func (t tree) walk(root, dest string) (treeCopy, error) {
	found := treeCopy{files: map[string][sha256.Size]byte{}}
	batch := &durableBatch{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if walkErr != nil {
			if rel != "." && errors.Is(walkErr, fs.ErrPermission) && !workspacePart(rel) {
				found.missed = append(found.missed, filepath.ToSlash(rel))
				return nil
			}
			return walkErr
		}
		if rel == "." {
			return nil
		}
		if t.skip(rel, entry) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, rel)
		switch {
		case entry.IsDir():
			found.files[rel+string(filepath.Separator)] = [sha256.Size]byte{}
			if dest == "" {
				return nil
			}
			batch.dir(filepath.Dir(target))
			batch.dir(target)
			return os.Mkdir(target, privateDirMode)
		case entry.Type().IsRegular():
			sum, err := copyFile(path, dest, target, batch)
			if errors.Is(err, fs.ErrPermission) && !workspacePart(rel) {
				found.missed = append(found.missed, filepath.ToSlash(rel))
				return nil
			}
			found.files[rel] = sum
			return err
		}
		if workspacePart(rel) {
			if !t.links {
				return fmt.Errorf("%s: expected regular Workspace file", rel)
			}
			found.odd = append(found.odd, filepath.ToSlash(rel))
		}
		if entry.Type()&fs.ModeSymlink == 0 {
			return nil // a pipe or socket holds nothing to keep
		}
		link, err := os.Readlink(path)
		if err != nil {
			return err
		}
		found.files[rel] = sha256.Sum256([]byte("link " + link))
		if dest == "" {
			return nil
		}
		batch.dir(filepath.Dir(target))
		return os.Symlink(link, target)
	})
	if err != nil {
		return treeCopy{}, err
	}
	return found, batch.sync()
}

// mirror copies what t takes from root to stage, and checks the copy and the folder
// against what was read, byte for byte. The activity log is copied after, as it is then.
func (t tree) mirror(root, stage string) (treeCopy, error) {
	copied, err := t.walk(root, stage)
	if err != nil {
		return treeCopy{}, err
	}
	// External editors do not take the Workspace lock.
	for _, folder := range []string{root, stage} {
		now, err := t.walk(folder, "")
		if err != nil {
			return treeCopy{}, err
		}
		if !maps.Equal(copied.files, now.files) {
			return treeCopy{}, errors.New("Workspace files changed during backup. Retry after saving edits")
		}
	}
	for _, name := range activityNames {
		if info, err := os.Lstat(filepath.Join(root, name)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := readRegular(filepath.Join(root, name))
		if err != nil {
			return treeCopy{}, err
		}
		if err := atomicWrite(nil, filepath.Join(stage, name), data, privateFileMode); err != nil {
			return treeCopy{}, err
		}
	}
	return copied, nil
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

// copyFolder copies what t takes from root to dest, which appears only once the copy is
// complete, on disk and the same as the folder.
func copyFolder(root, dest string, t tree) error {
	return publishCopy([]string{root}, dest, func(stage string) error {
		_, err := t.mirror(root, stage)
		return err
	})
}

// earlierCopy is a copy of a Workspace at version, saved beside root by an earlier try,
// that still holds exactly what t takes from it, or "".
func earlierCopy(root string, version int, t tree) (string, error) {
	entries, err := os.ReadDir(filepath.Dir(root))
	if errors.Is(err, fs.ErrPermission) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	prefix := fmt.Sprintf("%s-backup-v%d-", filepath.Base(root), version)
	var now treeCopy
	for _, entry := range slices.Backward(entries) {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		if now.files == nil {
			if now, err = t.walk(root, ""); err != nil {
				return "", err
			}
		}
		path := filepath.Join(filepath.Dir(root), entry.Name())
		// One that cannot be read is not verified, so is not used.
		if copied, err := t.walk(path, ""); err == nil && maps.Equal(now.files, copied.files) {
			return path, nil
		}
	}
	return "", nil
}

// snapshot saves the whole folder to dest, the Owner's own files too, with the database as
// one consistent copy. With strict, records that disagree with the files stop it, as they
// stop Backup; without, they are saved as found and reported in differs.
func (s *Store) snapshot(dest string, strict bool) (differs, missed []string, err error) {
	root, err := resolve(s.root)
	if err != nil {
		return nil, nil, err
	}
	err = publishCopy([]string{root}, dest, func(stage string) error {
		db := filepath.Join(stage, databaseName)
		if _, err := s.db.Exec("VACUUM INTO ?", db); err != nil {
			return err
		}
		if err := os.Chmod(db, privateFileMode); err != nil {
			return err
		}
		// SQLite does not flush what VACUUM INTO writes.
		if err := syncFile(db); err != nil {
			return err
		}
		if backupCopying != nil {
			backupCopying()
		}
		copied, err := tree{skip: func(rel string, entry fs.DirEntry) bool {
			return rel == databaseName || ownFiles(rel, entry)
		}, links: !strict}.mirror(root, stage)
		if err != nil {
			return err
		}
		missed = copied.missed
		if !strict {
			differs = append(copied.odd, disagreements(stage, copied.files)...)
		}
		if len(differs) == 0 {
			err = verifyCopy(stage, nil)
		} else {
			err = atomicWrite(nil, filepath.Join(stage, backupSeal), []byte(asFoundSeal), privateFileMode)
		}
		if err != nil {
			return err
		}
		all, err := wholeTree(true).walk(stage, "")
		if err != nil {
			return err
		}
		return atomicWrite(nil, filepath.Join(stage, wholeSeal), []byte(backupDigest(all.files)), privateFileMode)
	})
	return differs, missed, err
}

// wholeTree is every file wholeSeal covers.
func wholeTree(links bool) tree {
	return tree{skip: func(rel string, _ fs.DirEntry) bool {
		return rel == lockFile || rel == backupSeal || rel == wholeSeal || slices.Contains(sideFiles, rel)
	}, links: links}
}

// disagreements are the files under stage that are not as its database records them.
func disagreements(stage string, files map[string][sha256.Size]byte) []string {
	db, err := workspaceDB(stage)
	if err != nil {
		return []string{databaseName}
	}
	defer func() { _ = db.Close() }()
	var found []string
	if checkIntegrity(db) != nil {
		found = append(found, databaseName)
	}
	wrong, err := mismatches(db, files)
	if err != nil {
		return append(found, databaseName)
	}
	for _, m := range wrong {
		found = append(found, filepath.ToSlash(m.path))
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// restoreWhole copies a backup that holds a whole folder to stage, and checks it.
func restoreWhole(source, stage string, seal, whole []byte) error {
	asFound := string(seal) == asFoundSeal
	copied, err := wholeTree(asFound).walk(source, stage)
	if err != nil {
		return err
	}
	if backupDigest(copied.files) != string(whole) || len(copied.missed) > 0 {
		return errors.New("backup is damaged or incomplete")
	}
	if !asFound {
		return verifyCopy(stage, seal)
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return err
	}
	return errors.Join(checkDatabase(db, true), db.Close())
}
