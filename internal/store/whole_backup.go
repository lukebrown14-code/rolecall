package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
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

// A whole backup is the one saved before this Rolecall first opens a Workspace (ADR-0025).
// It holds the Workspace folder as it was found: Rolecall's files and the Owner's own, right
// or wrong. What it cannot hold it names, in backupListName, with the reason.

// wholeSeal is backupSeal's text in a whole backup that a release from before the list would
// not restore in full, so that such a release refuses it. One that such a release does
// restore in full has the seal that it checks.
const wholeSeal = `Rolecall backup v2
This backup holds more than Rolecall 0.11 and earlier can restore. Restore it with Rolecall 1.0
or later. To use it without that: copy this folder, delete this file from the copy, and open
the copy.
`

// copyTries is how often a whole backup starts again because files changed meanwhile. A file
// that never stops changing is then kept as it was last read, and named.
const copyTries = 3

const (
	keptChanging = "it kept changing, so the backup holds one reading of it"
	appeared     = "it appeared while the backup was being saved"
	notRolecalls = "it is not one of Rolecall's files"
)

// workspacePart reports a path in one of the parts Rolecall reads or writes. Every other
// file is the Owner's own.
func workspacePart(rel string) bool {
	part, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return slices.Contains(workspaceNames(), part) || slices.Contains(sealedNames, part)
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

// unreadable is a failure to read what is being copied, as opposed to writing the copy.
type unreadable struct{ err error }

func (u unreadable) Error() string { return u.err.Error() }
func (u unreadable) Unwrap() error { return u.err }

type sourceReader struct{ io.Reader }

func (r sourceReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = unreadable{err}
	}
	return n, err
}

// reason is err without the path, which the caller names.
func reason(err error) string {
	var at *os.PathError
	if errors.As(err, &at) {
		err = at.Err
	}
	return "it could not be read: " + err.Error()
}

// copyHashed is the SHA-256 of the file at path, copied to target unless that is "". The copy
// is private, and keeps the modification time and whether the Owner can run it.
func copyHashed(path, target string, batch *durableBatch) (string, error) {
	in, err := os.OpenFile(path, os.O_RDONLY|openOwn, 0)
	if err != nil {
		return "", unreadable{err}
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return "", unreadable{err}
	}
	if !info.Mode().IsRegular() {
		return "", unreadable{errors.New("not a regular file")}
	}
	h := sha256.New()
	if target == "" {
		_, err = io.Copy(h, sourceReader{in})
		return hex.EncodeToString(h.Sum(nil)), err
	}
	const ownerRuns = 0o100
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode|info.Mode()&ownerRuns)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(io.MultiWriter(out, h), sourceReader{in})
	if err = errors.Join(err, out.Close()); err != nil {
		return "", errors.Join(err, os.Remove(target))
	}
	batch.file(target)
	batch.dir(filepath.Dir(target))
	return hex.EncodeToString(h.Sum(nil)), os.Chtimes(target, info.ModTime(), info.ModTime())
}

// wholeCopy copies one Workspace folder to one stage.
type wholeCopy struct {
	root string
	// skips reports a file at the folder's root that is copied another way or holds nothing.
	skips func(name string, entry fs.DirEntry) bool
	// partsOnly leaves out all but the Workspace's parts.
	partsOnly bool
	// aliases are names in the backup for what at the folder's root has the name of a file
	// of the backup's own.
	aliases map[string]string
}

func newWholeCopy(root string) (*wholeCopy, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	w := &wholeCopy{root: root, aliases: map[string]string{}}
	taken := map[string]bool{}
	for _, entry := range entries {
		taken[strings.ToLower(entry.Name())] = true
	}
	for _, entry := range entries {
		name := entry.Name()
		// Compared ignoring case, as some disks do.
		if !strings.EqualFold(name, backupListName) && !strings.EqualFold(name, backupSeal) {
			continue
		}
		alias := name + ".yours"
		for taken[strings.ToLower(alias)] {
			alias += "-2"
		}
		taken[strings.ToLower(alias)] = true
		w.aliases[name] = alias
	}
	return w, nil
}

func (w *wholeCopy) stored(rel string) string {
	name := filepath.ToSlash(rel)
	first, rest, nested := strings.Cut(name, "/")
	alias, ok := w.aliases[first]
	switch {
	case !ok:
		return name
	case nested:
		return alias + "/" + rest
	}
	return alias
}

// copyListed lists what is in the folder now, and copies it to stage unless that is "". What
// cannot be read is listed with the reason. An error is a failure to write the copy, or to
// read the folder at all.
func (w *wholeCopy) copyListed(stage string) (map[string]backupEntry, error) {
	found := map[string]backupEntry{}
	batch := &durableBatch{}
	err := filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(w.root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return walkErr
		}
		name := filepath.ToSlash(rel)
		if walkErr != nil {
			// A folder, listed and made a moment ago.
			e := found[name]
			e.why = reason(walkErr)
			found[name] = e
			return nil
		}
		if !strings.Contains(name, "/") {
			if w.skips(name, entry) {
				return nil
			}
			if w.partsOnly && !workspacePart(name) {
				found[name] = backupEntry{kind: notHeld, stored: name, why: notRolecalls}
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}
		e := backupEntry{kind: notHeld, stored: w.stored(rel)}
		target := ""
		if stage != "" {
			target = filepath.Join(stage, filepath.FromSlash(e.stored))
		}
		switch {
		case entry.IsDir():
			e.kind = heldFolder
			if stage != "" {
				if err := os.Mkdir(target, privateDirMode); err != nil {
					return err
				}
				batch.dir(filepath.Dir(target))
				batch.dir(target)
			}
		case entry.Type().IsRegular():
			sum, err := copyHashed(path, target, batch)
			switch unread := (unreadable{}); {
			case errors.As(err, &unread):
				e.why = reason(unread.err)
			case err != nil:
				return err
			default:
				e.kind, e.is = heldFile, sum
			}
		case entry.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				e.why = reason(err)
				break
			}
			e.kind, e.is = heldLink, link
			if w.leadsOut(path, link) {
				e.why = "it is a link to " + link + ", and the backup holds the link, not what it leads to"
			}
			// The list holds the link too, so one that cannot be made here is not lost.
			if stage != "" && os.Symlink(link, target) == nil {
				batch.dir(filepath.Dir(target))
			}
		default:
			e.why = "it is not a file, folder or link"
		}
		found[name] = e
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, batch.sync()
}

// leadsOut reports a link to somewhere that a copy of the folder does not have.
func (w *wholeCopy) leadsOut(path, link string) bool {
	if filepath.IsAbs(link) {
		return true
	}
	lands := filepath.Join(filepath.Dir(path), link)
	if real, err := filepath.EvalSymlinks(lands); err == nil {
		lands = real
	}
	rel, err := filepath.Rel(w.root, lands)
	return err != nil || !filepath.IsLocal(rel)
}

// copyTo copies the folder to stage, and starts again when files change meanwhile: an Editor
// or another program does not take the Workspace lock. keep names what is in stage already.
func (w *wholeCopy) copyTo(stage string, keep []string) (map[string]backupEntry, error) {
	for try := 1; ; try++ {
		held, err := w.copyListed(stage)
		if err != nil {
			return nil, err
		}
		now, err := w.copyListed("")
		if err != nil || maps.Equal(held, now) {
			return held, err
		}
		if try == copyTries {
			for name, e := range now {
				was, ok := held[name]
				switch {
				case !ok:
					held[name] = backupEntry{kind: notHeld, stored: e.stored, why: appeared}
				case was != e && was.why == "":
					was.why = keptChanging
					held[name] = was
				}
			}
			return withFolders(held), nil
		}
		if err := emptyBut(stage, keep); err != nil {
			return nil, err
		}
	}
}

// withFolders drops what appeared in a folder that is not held: the folder's own line says so.
func withFolders(held map[string]backupEntry) map[string]backupEntry {
	for _, name := range slices.Sorted(maps.Keys(held)) {
		if i := strings.LastIndex(name, "/"); i > 0 && held[name[:i]].kind != heldFolder {
			delete(held, name)
		}
	}
	return held
}

func emptyBut(dir string, keep []string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !slices.Contains(keep, entry.Name()) {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// errKept stops a backup that an earlier one already is.
var errKept = errors.New("an earlier backup holds the same")

// backupWhole saves a whole backup of the Workspace, at version, beside it, or finds one an
// earlier try saved that holds the same. A Workspace from before the database has version 0.
// With upgrading, records that disagree with the files stop it, as they stop Backup: an
// upgrade needs records that check out.
func (s *Store) backupWhole(version int, upgrading bool) (FirstOpen, error) {
	dest, err := s.nameBackup(version)
	if err != nil {
		return FirstOpen{}, err
	}
	root, err := resolve(s.root)
	if err != nil {
		return FirstOpen{}, err
	}
	record := FirstOpen{Backup: dest}
	err = publishCopy([]string{root}, dest, func(stage string) error {
		w, err := newWholeCopy(root)
		if err != nil {
			return err
		}
		var sqlite, keep []string
		database := map[string]backupEntry{} // rolecall.sqlite, when it is copied apart
		if s.db == nil {
			w.partsOnly = !knownWorkspace(root)
		} else {
			sum, err := copyDatabase(s.db, stage)
			if err != nil {
				return err
			}
			if sum == "" {
				// The files themselves, but for the index SQLite makes again.
				sqlite = []string{databaseName + "-shm"}
			} else {
				sqlite = []string{databaseName, databaseName + "-wal", databaseName + "-shm", databaseName + "-journal"}
				keep = []string{databaseName}
				database[databaseName] = backupEntry{kind: heldFile, is: sum, stored: databaseName}
			}
		}
		w.skips = func(name string, entry fs.DirEntry) bool {
			if name == lockFile {
				info, err := entry.Info()
				return err == nil && info.Mode().IsRegular() && info.Size() == 0
			}
			return entry.Type().IsRegular() && slices.Contains(sqlite, name)
		}
		if backupCopying != nil {
			backupCopying()
		}
		earlier, list, err := w.earlier(dest, version, database)
		if err != nil {
			return err
		}
		if earlier != "" {
			record = recordOf(earlier, list)
			return errKept
		}
		list = backupList{}
		if list.entries, err = w.copyTo(stage, keep); err != nil {
			return err
		}
		maps.Copy(list.entries, database)
		if s.db != nil {
			if list.differs, err = disagreements(stage, list, len(database) > 0, upgrading); err != nil {
				return err
			}
		}
		if err := sealWhole(stage, list); err != nil {
			return err
		}
		if err := atomicWrite(nil, filepath.Join(stage, backupListName), list.bytes(), privateFileMode); err != nil {
			return err
		}
		if _, err := list.checkCopy(stage, ""); err != nil {
			return fmt.Errorf("the backup did not read back: %w", err)
		}
		record = recordOf(dest, list)
		return nil
	})
	if errors.Is(err, errKept) {
		err = nil
	}
	return record, err
}

// nameBackup names a new backup of a Workspace at version, beside it.
func (s *Store) nameBackup(version int) (string, error) {
	root, err := resolve(s.root)
	if err != nil {
		return "", err
	}
	return backupPrefix(root, version) + time.Now().Format("20060102-150405.000"), nil
}

// backupPrefix is how the name of each backup of root at version starts. A very long folder
// name is cut, as a name has a limit on its length.
func backupPrefix(root string, version int) string {
	const longest = 200
	parent, name := filepath.Split(root)
	if len(name) > longest {
		name = strings.ToValidUTF8(name[:longest], "")
	}
	return filepath.Join(parent, fmt.Sprintf("%s-backup-v%d-", name, version))
}

// copyDatabase saves the database to stage as one consistent file and returns its SHA-256. It
// returns "" and leaves nothing for one that SQLite cannot copy because it is damaged, which
// may still open: its files are then copied as they are.
func copyDatabase(db *sql.DB, stage string) (string, error) {
	path := filepath.Join(stage, databaseName)
	if _, err := db.Exec("VACUUM INTO ?", path); err != nil {
		return "", emptyBut(stage, nil)
	}
	if err := os.Chmod(path, privateFileMode); err != nil {
		return "", err
	}
	// SQLite does not flush what VACUUM INTO writes.
	if err := syncFile(path); err != nil {
		return "", err
	}
	return copyHashed(path, "", nil)
}

// earlier is a whole backup at version, saved beside the Workspace before dest, that still
// holds exactly what is in the folder and database now, or "".
func (w *wholeCopy) earlier(dest string, version int, database map[string]backupEntry) (string, backupList, error) {
	parent, prefix := filepath.Dir(dest), filepath.Base(backupPrefix(w.root, version))
	siblings, err := os.ReadDir(parent)
	if err != nil {
		return "", backupList{}, nil // none is known, which costs one more
	}
	var now map[string]backupEntry
	for _, sibling := range slices.Backward(siblings) {
		if !sibling.IsDir() || !strings.HasPrefix(sibling.Name(), prefix) {
			continue
		}
		path := filepath.Join(parent, sibling.Name())
		// One that does not read and check out is passed over.
		data, err := readRegular(filepath.Join(path, backupListName))
		if err != nil {
			continue
		}
		list, err := parseBackupList(data)
		if err != nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(path, backupSeal)); err != nil {
			continue
		}
		if now == nil {
			if now, err = w.copyListed(""); err != nil {
				return "", backupList{}, err
			}
			maps.Copy(now, database)
		}
		if !maps.Equal(now, list.entries) {
			continue
		}
		if _, err := list.checkCopy(path, ""); err == nil {
			return path, list, nil
		}
	}
	return "", backupList{}, nil
}

// disagreements are the files the list holds under stage that are not as its database records
// them. copied is false for a database that SQLite could not copy. With upgrading, the first
// one is an error.
func disagreements(stage string, list backupList, copied, upgrading bool) ([]string, error) {
	if !copied {
		if upgrading {
			return nil, errors.New("rolecall.sqlite is damaged, so it cannot be upgraded")
		}
		return []string{databaseName}, nil
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	files := list.sums()
	if upgrading {
		return nil, validateSnapshot(db, files)
	}
	var found []string
	if checkIntegrity(db) != nil {
		found = append(found, databaseName)
	}
	wrong, err := mismatches(db, files)
	if err != nil {
		found = append(found, databaseName)
	}
	for _, m := range wrong {
		found = append(found, filepath.ToSlash(m.path))
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// sealWhole writes the seal that a release from before the list checks, when that release
// would restore everything in the list, and otherwise wholeSeal.
func sealWhole(stage string, list backupList) error {
	plain := len(list.differs) == 0 && list.entries[databaseName].kind == heldFile
	for name, e := range list.entries {
		plain = plain && workspacePart(name) && e.why == "" && (e.kind == heldFile || e.kind == heldFolder)
	}
	if plain && verifyCopy(stage, nil) == nil {
		return nil
	}
	return atomicWrite(nil, filepath.Join(stage, backupSeal), []byte(wholeSeal), privateFileMode)
}

// restoreWhole copies the whole backup at source, whose list is data, to stage. It reports
// what the backup never held, and what is in it that the list does not name.
func restoreWhole(source, stage string, data []byte, report *RestoreReport) error {
	list, err := parseBackupList(data)
	if err != nil {
		return fmt.Errorf("backup is damaged or incomplete: %w", err)
	}
	unmade, err := list.checkCopy(source, stage)
	if err != nil {
		return fmt.Errorf("backup is damaged or incomplete: %w", err)
	}
	report.NotHeld = append(list.notHeld(), unmade...)
	if report.Unlisted, err = list.unlisted(source); err != nil {
		return err
	}
	if _, ok := list.entries[databaseName]; !ok || slices.Contains(list.differs, databaseName) {
		return nil
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return err
	}
	return errors.Join(checkDatabase(db, true), db.Close())
}
