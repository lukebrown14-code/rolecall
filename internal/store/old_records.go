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
	// Seen has the recordSum of each file that the Owner knows of, by its path with slashes.
	Seen map[string]string `json:"seen"`
}

// oldRecords is what is known of the files. Every Store handed out for a Workspace shares it.
type oldRecords struct {
	mu sync.Mutex
	// imported is the recordSum of every file that the import read, or nil before the first look.
	imported map[string]bool
	// looked is each file as it was last read, so that one is read again only when it changed.
	looked map[string]lookedRecord
	// start is what seenOldRecords should hold and could not be written.
	start map[string]string
	// told is what the last look found.
	told map[string]string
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
// slashes. Documents, notes and the rest that stays in use are not among them.
func oldRecordFiles(root string) (map[string]fileStamp, error) {
	found := map[string]fileStamp{}
	look := func(name string) error {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name)))
		if errors.Is(err, os.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			return nil
		}
		if err == nil {
			found[name] = fileStamp{size: info.Size(), modTime: info.ModTime().UnixNano()}
		}
		return err
	}
	names := []string{legacyWorkspaceFile, path.Join(jobsSegment, rolesFile)}
	for _, name := range append(ProfileDocuments(), formAnswersFile) {
		names = append(names, path.Join(profileDir, name))
	}
	for _, name := range names {
		if err := look(name); err != nil {
			return nil, err
		}
	}
	folders := func(dir string) ([]string, error) {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		var names []string
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != ManualSweepsDir { // so no link is followed
				names = append(names, path.Join(dir, entry.Name()))
			}
		}
		return names, err
	}
	tracks, err := folders(jobsSegment)
	if err != nil {
		return nil, err
	}
	for _, track := range tracks {
		applications, err := folders(track)
		if err != nil {
			return nil, err
		}
		for _, application := range applications {
			if err := look(path.Join(application, metaFile)); err != nil {
				return nil, err
			}
		}
	}
	return found, nil
}

// sums is the recordSum of each of the files in the Workspace now.
func (o *oldRecords) sums(root string) (map[string]string, error) {
	files, err := oldRecordFiles(root)
	if err != nil {
		return nil, err
	}
	now, looked := map[string]string{}, make(map[string]lookedRecord, len(files))
	for name, stamp := range files {
		is, ok := o.looked[name]
		if !ok || is.stamp != stamp {
			data, err := readRegular(filepath.Join(root, filepath.FromSlash(name)))
			if err != nil {
				return nil, err
			}
			is = lookedRecord{stamp, recordSum(data)}
		}
		looked[name], now[name] = is, is.sum
	}
	o.looked = looked
	return now, nil
}

// ChangedOldRecords are the old record files, by their path as a message shows it, that are not as the
// import read them, but for what the Owner has dismissed. What cannot be read now is left for
// the next look.
func (s *Store) ChangedOldRecords() []string {
	if !s.Imported() || s.old == nil {
		return nil
	}
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	if s.old.imported == nil {
		kept, err := (&oldRecords{}).sums(filepath.Join(s.root, originalDir))
		if err != nil {
			return nil
		}
		s.old.imported = map[string]bool{}
		for _, sum := range kept {
			s.old.imported[sum] = true
		}
	}
	now, err := s.old.sums(s.root)
	if err != nil {
		return nil
	}
	seen := s.oldRecordsSeen()
	// By content too, as a restore can give a folder another name.
	maps.DeleteFunc(now, func(name, sum string) bool {
		return s.old.imported[sum] || seen[name] == sum || s.old.start[name] == sum
	})
	s.old.told = now
	return displayed(slices.Sorted(maps.Keys(now)))
}

// DismissOldRecords records that the Owner knows of what ChangedOldRecords last gave. A file that
// changes again is told of again.
func (s *Store) DismissOldRecords() error {
	return s.exclusively(func(s *Store) error {
		s.old.mu.Lock()
		defer s.old.mu.Unlock()
		if len(s.old.told) == 0 {
			return nil
		}
		// A Workspace that no import made gets the folder at its next open too.
		if _, err := s.markImported(); err != nil {
			return err
		}
		next := map[string]string{}
		maps.Copy(next, s.old.start)
		maps.Copy(next, s.oldRecordsSeen())
		maps.Copy(next, s.old.told)
		if err := s.saveOldRecordsSeen(next); err != nil {
			return err
		}
		s.old.told = nil
		return nil
	})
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
		var err error
		if now, err = s.old.sums(s.root); err != nil {
			return
		}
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
