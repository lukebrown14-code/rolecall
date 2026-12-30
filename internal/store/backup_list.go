package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// backupListName is the list in a whole backup of every file and folder the Workspace
// folder had, whether the backup holds it or not. Nothing is left out without a line here.
const backupListName = "rolecall-backup-files.txt"

const backupListHead = `Rolecall backup list v1
# Every file and folder that was in the Workspace folder when this backup was saved.
# Fields: kind, path, SHA-256 or where a link leads, name in this backup, why it is not held in full.
# SQLite's working files are not listed: rolecall.sqlite here holds what was in them.
`

const (
	heldFile   = "file"
	heldFolder = "folder"
	heldLink   = "link"
	// notHeld is something the backup has nothing of.
	notHeld = "not-held"
	// differsLine names a file that is not as the database records it.
	differsLine = "differs"
	listEnd     = "end"
	listFields  = 5
)

// backupEntry is one line of a backupList.
type backupEntry struct {
	kind string
	// is the SHA-256 of a file, or where a link leads.
	is string
	// stored is the entry's name in the backup, which is not its own when a file of the
	// backup's has that name.
	stored string
	// why says what the backup lacks of the entry, or is "" when it lacks nothing.
	why string
}

// backupList is what a whole backup holds, by path relative to the Workspace, with slashes.
type backupList struct {
	entries map[string]backupEntry
	// differs are the files that were not as the database records them.
	differs []string
}

func (l backupList) bytes() []byte {
	var out bytes.Buffer
	out.WriteString(backupListHead)
	line := func(fields ...string) {
		for i, field := range fields {
			// Quoted, so that any name a file can have reads back as it was.
			fields[i] = strconv.Quote(field)
		}
		out.WriteString(strings.Join(fields, "\t") + "\n")
	}
	for _, name := range slices.Sorted(maps.Keys(l.entries)) {
		e := l.entries[name]
		line(e.kind, name, e.is, e.stored, e.why)
	}
	for _, name := range l.differs {
		line(differsLine, name, "", "", "")
	}
	sum := sha256.Sum256(out.Bytes())
	line(listEnd, hex.EncodeToString(sum[:]), "", "", "")
	return out.Bytes()
}

var errBackupList = errors.New(backupListName + " is damaged")

func parseBackupList(data []byte) (backupList, error) {
	l := backupList{entries: map[string]backupEntry{}}
	rest, ok := bytes.CutPrefix(data, []byte(backupListHead))
	if !ok {
		return l, errBackupList
	}
	for len(rest) > 0 {
		start := len(data) - len(rest)
		text, after, ended := bytes.Cut(rest, []byte("\n"))
		fields := strings.Split(string(text), "\t")
		if !ended || len(fields) != listFields {
			return l, errBackupList
		}
		for i, field := range fields {
			var err error
			if fields[i], err = strconv.Unquote(field); err != nil {
				return l, errBackupList
			}
		}
		rest = after
		kind, name := fields[0], fields[1]
		switch kind {
		case listEnd:
			sum := sha256.Sum256(data[:start])
			if name != hex.EncodeToString(sum[:]) || len(rest) > 0 {
				return l, errBackupList
			}
			return l, l.safe()
		case differsLine:
			l.differs = append(l.differs, name)
		case heldFile, heldFolder, heldLink, notHeld:
			l.entries[name] = backupEntry{kind: kind, is: fields[2], stored: fields[3], why: fields[4]}
		default:
			return l, errBackupList
		}
	}
	return l, errBackupList // without its last line, it was cut short
}

// safe refuses a list that would read or write outside the backup and the restored folder.
func (l backupList) safe() error {
	for name, e := range l.entries {
		if !localName(name) || !localName(e.stored) {
			return errBackupList
		}
		if parent := path.Dir(name); parent != "." && l.entries[parent].kind != heldFolder {
			return errBackupList
		}
	}
	return nil
}

// NotHeld is a file or folder that a backup does not hold in full, and why.
type NotHeld struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

func (l backupList) notHeld() []NotHeld {
	var found []NotHeld
	for _, name := range slices.Sorted(maps.Keys(l.entries)) {
		if why := l.entries[name].why; why != "" {
			found = append(found, NotHeld{name, why})
		}
	}
	return found
}

// sums are the files and folders held, as workspaceFiles gives them.
func (l backupList) sums() map[string][sha256.Size]byte {
	sums := map[string][sha256.Size]byte{}
	for name, e := range l.entries {
		rel := filepath.FromSlash(name)
		switch e.kind {
		case heldFolder:
			sums[rel+string(filepath.Separator)] = [sha256.Size]byte{}
		case heldFile:
			var sum [sha256.Size]byte
			if _, err := hex.Decode(sum[:], []byte(e.is)); err == nil {
				sums[rel] = sum
			}
		}
	}
	return sums
}

// checkCopy reads every file the list says backup holds, and is an error naming the first that
// is missing or different. It writes them under dest, by their own names, unless dest is "",
// and returns the links that could not be made there.
func (l backupList) checkCopy(backup, dest string) (unmade []NotHeld, err error) {
	batch := &durableBatch{}
	to := restoreNames(l.restored())
	// Sorted, a folder comes before what is in it.
	for _, name := range slices.Sorted(maps.Keys(l.entries)) {
		e := l.entries[name]
		stored, target := storedPath(backup, e.stored), ""
		if dest != "" && e.kind != notHeld {
			target = filepath.Join(dest, filepath.FromSlash(to[name]))
		}
		switch e.kind {
		case heldFolder:
			if dest == "" {
				continue
			}
			if err := os.Mkdir(target, privateDirMode); err != nil {
				return nil, err
			}
			batch.dir(filepath.Dir(target))
			batch.dir(target)
		case heldFile:
			sum, err := copyHashed(stored, target, batch)
			if unread := (unreadable{}); errors.As(err, &unread) {
				return nil, fmt.Errorf("%s: %w", name, unread.err)
			}
			if err != nil {
				return nil, err
			}
			if sum != e.is {
				return nil, fmt.Errorf("%s is not as it was saved", name)
			}
		case heldLink:
			if dest == "" {
				continue
			}
			if err := os.Symlink(e.is, target); err != nil {
				unmade = append(unmade, NotHeld{name, "the link to " + e.is + " could not be made"})
				continue
			}
			batch.dir(filepath.Dir(target))
		}
	}
	return unmade, batch.sync()
}

// restored are the names of what a restore writes.
func (l backupList) restored() []string {
	var names []string
	for name, e := range l.entries {
		if e.kind != notHeld {
			names = append(names, name)
		}
	}
	return names
}

// unlisted are the files and folders in backup that the list does not name, such as one put
// there since. What is in an unlisted folder goes with it.
func (l backupList) unlisted(backup string) ([]string, error) {
	listed := map[string]bool{".": true, backupListName: true, backupSeal: true}
	for _, e := range l.entries {
		listed[e.stored] = true
	}
	var found []string
	backup = verbatim(backup)
	err := filepath.WalkDir(backup, func(at string, entry fs.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(backup, at)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if walkErr != nil && rel == "." {
			return walkErr
		}
		if listed[rel] || listed[writtenName(rel)] {
			return nil
		}
		found = append(found, rel)
		if entry.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return found, err
}

// paths are the backup's own names for the files and folders the list says it holds.
func (l backupList) paths(backup string) (files, folders []string) {
	files, folders = []string{filepath.Join(backup, backupListName), filepath.Join(backup, backupSeal)}, []string{backup}
	for _, e := range l.entries {
		switch at := filepath.Join(backup, filepath.FromSlash(e.stored)); e.kind {
		case heldFile:
			files = append(files, at)
		case heldFolder:
			folders = append(folders, at)
		}
	}
	return files, folders
}

// stamps are what a stat says of each file the backup holds, and that each folder is there.
func (l backupList) stamps(backup string) (map[string]fileStamp, error) {
	files, folders := l.paths(backup)
	stamps := map[string]fileStamp{}
	for i, path := range slices.Concat(files, folders) {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(backup, path)
		if err != nil {
			return nil, err
		}
		stamp := fileStamp{mode: info.Mode()}
		if i < len(files) {
			stamp.size, stamp.modTime = info.Size(), info.ModTime().UnixNano()
		}
		stamps[rel] = stamp
	}
	return stamps, nil
}

// changeTimes are the change times of the files the backup holds, or nil when one is not known.
func (l backupList) changeTimes(backup string) map[string]int64 {
	files, _ := l.paths(backup)
	times := map[string]int64{}
	for _, path := range files {
		at, known := changeTime(path)
		if !known {
			return nil
		}
		times[path] = at
	}
	return times
}

// private reports whether only the Owner can read the backup, as one just saved is. Windows
// has no such permissions to look at: a folder there takes those of the one it is in.
func (l backupList) private(backup string) bool {
	if runtime.GOOS == windowsOS {
		return true
	}
	files, folders := l.paths(backup)
	for _, path := range slices.Concat(files, folders) {
		if info, err := os.Lstat(path); err != nil || info.Mode().Perm()&othersBits != 0 {
			return false
		}
	}
	return true
}

// sync makes the backup durable, its own entry in the folder it is in included.
func (l backupList) sync(backup string) error {
	files, folders := l.paths(backup)
	return (&durableBatch{files: files, dirs: append(folders, filepath.Dir(backup))}).sync()
}
