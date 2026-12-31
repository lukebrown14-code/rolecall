package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
)

// The import reads the records from files and leaves those files where they are. Nothing reads
// them again, but v0.7.4 and an Editor can still write them, and the Owner would then not see that
// change anywhere in Rolecall. So the files are compared with the copies that the import kept in
// originalDir, and the Owner is told of each one that differs, until they dismiss it.

// oldRecordsSeenFile, in originalDir, holds what the Owner need not be told again, as a
// seenOldRecords. Backups and copies of the Workspace carry it with the files it is about.
const oldRecordsSeenFile = "changed-records.json"

const oldRecordsVersion = 1

type seenOldRecords struct {
	Version int `json:"version"`
	// Seen has the recordSum of each file that the Owner knows of, by its path with slashes, or
	// unreadSum after unreadMark for one that they know cannot be read.
	Seen map[string]string `json:"seen"`
}

// oldRecords is what is known of the files. Every Store handed out for a Workspace shares it.
type oldRecords struct {
	mu sync.Mutex
	// imported is what the import read, or nil before the first look that could read it all.
	imported map[string]string
	// looked is each file as it was last read, so that one is read again only when it changed.
	looked map[string]lookedRecord
	// start is what seenOldRecords should hold and could not be written.
	start map[string]string
}

// unreadSum stands for the recordSum of what cannot be read. In seenOldRecords its name ends with
// unreadMark, which no file's does, so that it takes no other sum's place.
const (
	unreadSum  = "unread"
	unreadMark = "/"
)

// OldRecord is an old record file that the Owner is told of.
type OldRecord struct {
	// Path is as a message shows it.
	Path string
	// Unread is true when the file, or the folder at Path, cannot be read, so that nobody knows
	// whether it changed.
	Unread bool
	// Key is for DismissOldRecords. It stands for the file with the text that it had.
	Key string
}

// changedRecord is an old record file to tell the Owner of: its recordSum, or unreadSum. unread is true
// too when only the copy that the import kept cannot be read.
type changedRecord struct {
	sum    string
	unread bool
}

func oldRecord(name string, is changedRecord) OldRecord {
	key := sha256.Sum256([]byte(name + "\x00" + is.sum))
	return OldRecord{Path: DisplayText(name), Unread: is.unread, Key: hex.EncodeToString(key[:])}
}

type lookedRecord struct {
	stamp fileStamp
	sum   string
}

// recordSum sets a file's text apart. A copy that only changed its line endings has the same.
func recordSum(data []byte) string {
	sum := sha256.Sum256(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(sum[:])
}

// oldRecordFiles are the files under root that an import reads records from, by their path with
// slashes. Documents, notes and the rest that stays in use are not among them. unread are the
// files and folders that could not be looked at.
func oldRecordFiles(root string) (found map[string]fileStamp, unread []string) {
	found = map[string]fileStamp{}
	look := func(name string) {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
		switch {
		case err == nil && info.Mode().IsRegular():
			found[name] = fileStamp{size: info.Size(), modTime: info.ModTime().UnixNano()}
		case err != nil && !errors.Is(err, os.ErrNotExist):
			unread = append(unread, name)
		}
	}
	names := []string{legacyWorkspaceFile, path.Join(jobsSegment, rolesFile)}
	for _, name := range append(ProfileDocuments(), formAnswersFile) {
		names = append(names, path.Join(profileDir, name))
	}
	for _, name := range names {
		look(name)
	}
	folders := func(dir string) (names []string) {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			unread = append(unread, dir)
		}
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != ManualSweepsDir { // so no link is followed
				names = append(names, path.Join(dir, entry.Name()))
			}
		}
		return names
	}
	for _, track := range folders(jobsSegment) {
		for _, application := range folders(track) {
			look(path.Join(application, metaFile))
		}
	}
	return found, unread
}

// sums is the recordSum of each of the files in the Workspace now, or unreadSum.
func (o *oldRecords) sums(root string) map[string]string {
	files, unread := oldRecordFiles(root)
	now, looked := map[string]string{}, make(map[string]lookedRecord, len(files))
	for _, name := range unread {
		now[name] = unreadSum
	}
	for name, stamp := range files {
		is, ok := o.looked[name]
		if !ok || is.stamp != stamp {
			data, err := readRegular(filepath.Join(root, filepath.FromSlash(name)))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				now[name] = unreadSum // and it is tried again at the next look
				continue
			}
			is = lookedRecord{stamp, recordSum(data)}
		}
		looked[name], now[name] = is, is.sum
	}
	o.looked = looked
	return now
}

// ChangedOldRecords are the old record files that are not as the import read them, or that cannot be
// read, but for what the Owner has dismissed.
func (s *Store) ChangedOldRecords() []OldRecord {
	if !s.Imported() || s.old == nil {
		return nil
	}
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	now := s.old.changed(s.root, s.oldRecordsSeen())
	var told []OldRecord
	for _, name := range slices.Sorted(maps.Keys(now)) {
		told = append(told, oldRecord(name, now[name]))
	}
	return told
}

// changed are the files to tell the Owner of. The caller holds mu.
func (o *oldRecords) changed(root string, seen map[string]string) map[string]changedRecord {
	imported := o.imported
	if imported == nil {
		imported = (&oldRecords{}).sums(filepath.Join(root, originalDir))
		if !slices.Contains(slices.Collect(maps.Values(imported)), unreadSum) {
			o.imported = imported
		}
	}
	now := o.sums(root)
	// A restore can give a folder another name where the disk cannot hold its own, and a
	// renamed Track moves the folders in it. The file is then where the import read none, and
	// what the import read there is gone from its own place.
	moved := map[string]bool{}
	for name, sum := range imported {
		if _, there := now[name]; !there {
			moved[sum] = true
		}
	}
	changed := map[string]changedRecord{}
	for name, sum := range now {
		was, read := imported[name]
		for in := path.Dir(name); !read && in != "."; in = path.Dir(in) {
			read = imported[in] == unreadSum // the folder that its copy is in
			was = imported[in]
		}
		switch {
		case sum == unreadSum && seen[name+unreadMark] == unreadSum:
		case was == sum && sum != unreadSum, !read && moved[sum], seen[name] == sum, o.start[name] == sum:
		default:
			changed[name] = changedRecord{sum, sum == unreadSum || was == unreadSum}
		}
	}
	return changed
}

// DismissOldRecords records that the Owner knows of the files with these Keys. One that has
// changed since it was shown, or was not shown, is still told of.
func (s *Store) DismissOldRecords(keys []string) error {
	return s.exclusively(func(s *Store) error {
		s.old.mu.Lock()
		defer s.old.mu.Unlock()
		seen := s.oldRecordsSeen()
		next := map[string]string{}
		maps.Copy(next, s.old.start)
		maps.Copy(next, seen)
		known := false
		for name, is := range s.old.changed(s.root, seen) {
			if !slices.Contains(keys, oldRecord(name, is).Key) {
				continue
			}
			known = true
			if is.sum == unreadSum {
				name += unreadMark
			}
			next[name] = is.sum
		}
		if !known {
			return nil
		}
		// A Workspace that no import made may have no such folder (noRecoveryFolder).
		if err := s.fs().Mkdir(filepath.Join(s.root, originalDir), privateDirMode); err == nil {
			if err := s.flushRoot(); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return err
		}
		return s.saveOldRecordsSeen(next)
	})
}

// noRecoveryFolder reports that no import made originalDir and none is marked by it: there is none, or
// it has nothing but what DismissOldRecords wrote, and there are no records that an import would read.
func (s *Store) noRecoveryFolder() bool {
	entries, err := os.ReadDir(filepath.Join(s.root, originalDir))
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || len(entries) != 1 || entries[0].Name() != oldRecordsSeenFile {
		return false
	}
	legacy, err := s.hasLegacyRecords()
	return err == nil && !legacy
}

// startOldRecords notes the old record files as they are when no import kept a copy to compare
// them with: an older release's restore left none. appeared is true when they were not there at
// the last open, so the Owner is told of them all. It runs as the Workspace is opened.
func (s *Store) startOldRecords(appeared bool) {
	original := filepath.Join(s.root, originalDir)
	if _, err := os.Lstat(original); err != nil {
		return
	}
	for _, name := range []string{legacyWorkspaceFile, profileDir, jobsSegment, oldRecordsSeenFile} {
		if _, err := os.Lstat(filepath.Join(original, name)); !errors.Is(err, os.ErrNotExist) {
			return
		}
	}
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	now := map[string]string{}
	if !appeared {
		now = s.old.sums(s.root)
		maps.DeleteFunc(now, func(_, sum string) bool { return sum == unreadSum })
	}
	if s.saveOldRecordsSeen(now) != nil {
		s.old.start = now
	}
}

// oldRecordsSeen reads oldRecordsSeenFile. One that is missing or damaged only means that the
// Owner is told again.
func (s *Store) oldRecordsSeen() map[string]string {
	data, err := readRegular(filepath.Join(s.root, originalDir, oldRecordsSeenFile))
	var seen seenOldRecords
	if err != nil || json.Unmarshal(data, &seen) != nil || seen.Version != oldRecordsVersion {
		return nil
	}
	return seen.Seen
}

func (s *Store) saveOldRecordsSeen(seen map[string]string) error {
	path := filepath.Join(s.root, originalDir, oldRecordsSeenFile)
	if err := s.unlinked(path); err != nil {
		return err
	}
	data, err := json.Marshal(seenOldRecords{Version: oldRecordsVersion, Seen: seen})
	if err != nil {
		return err
	}
	return s.atomicWrite(path, data, privateFileMode)
}
