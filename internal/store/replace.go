package store

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// How a file of the Owner's is replaced or deleted. A confirmed copy of what it holds is made
// first, where the Owner can get it back; only then is it touched. A write is confirmed once the
// disk has flushed the file and every folder that leads to it. A disk that fails to do so stops
// the change. One that has no way to flush a folder is let off, and the copy is then as safe as
// that disk makes any file.

// ErrNotDurable is a change that was stopped because the disk failed to confirm a write. What
// was there is still there.
var ErrNotDurable = errors.New("the disk did not confirm that a file was saved, so the change was not made and the file that was there is still in use")

// Where a file that was replaced is kept, as an UnfinishedError says it.
const (
	keptInHistory = "its version history"
	keptBeside    = "the .previous folder beside it"
	keptDeleted   = "the list of deleted items, which an AI client can restore from"
	keptInNotes   = "the same file, above the new note"
)

// cannotConfirm reports err as that of a file system with no way to flush a folder. A flush that
// failed is something else.
func cannotConfirm(err error) bool {
	return dirSyncUnsupported(err) || errors.Is(err, errors.ErrUnsupported)
}

// confirmFolders flushes the entries of each folder. confirmed is false when the disk has no way
// to do it, and err is a flush that failed.
func confirmFolders(files FileSystem, dirs ...string) (confirmed bool, err error) {
	confirmed = true
	for _, dir := range dirs {
		if err := fsOrOS(files).SyncDir(dir); cannotConfirm(err) {
			confirmed = false
		} else if err != nil {
			return false, err
		}
	}
	return confirmed, nil
}

// confirm flushes every folder from the one path is in up to the Workspace, so that a file there
// is found after a power cut. A flush that fails is ErrNotDurable.
func (s *Store) confirm(path string) error {
	root := filepath.Clean(s.root)
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := confirmFolders(s.files, dir); err != nil {
			return &os.PathError{Op: opWrite, Path: path, Err: fmt.Errorf("%w: %w", ErrNotDurable, err)}
		}
		if rel, err := filepath.Rel(root, dir); err != nil || rel == "." || !filepath.IsLocal(rel) {
			return nil
		}
	}
}

// confirmRecords makes what was just committed to the database last. SQLite flushes the database
// itself, but not that its journal is gone, and a journal that comes back undoes the change.
func (s *Store) confirmRecords() error { return s.confirm(filepath.Join(s.root, databaseName)) }

// stagedFile is a whole, flushed temporary file beside the path it is to have.
type stagedFile struct {
	files      FileSystem
	temp, path string
}

func stageFile(files FileSystem, path string, data []byte, mode os.FileMode) (*stagedFile, error) {
	files = fsOrOS(files)
	f, err := files.CreateTemp(filepath.Dir(path), ".meta-*")
	if err != nil {
		return nil, err
	}
	staged := &stagedFile{files: files, temp: f.Name(), path: path}
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = cmp.Or(err, f.Close()); err != nil {
		staged.drop()
		return nil, err
	}
	return staged, nil
}

// place gives the file its name, over whatever has it.
func (f *stagedFile) place() error { return f.files.Rename(f.temp, f.path) }

// drop takes the temporary file away. It does nothing once the file is in place.
func (f *stagedFile) drop() {
	if f != nil {
		_ = f.files.Remove(f.temp)
	}
}

// publishFile writes data to path whole, and confirms it. prepare is asked just before the file
// gets its name, and given the temporary one. ErrNotDurable is a file that is in place but not
// confirmed. After any other error, path is as it was.
func (s *Store) publishFile(path string, data []byte, mode os.FileMode, prepare func(temp string) error) error {
	staged, err := stageFile(s.files, path, data, mode)
	if err != nil {
		return err
	}
	defer staged.drop()
	if prepare != nil {
		if err := prepare(staged.temp); err != nil {
			return err
		}
	}
	if err := staged.place(); err != nil {
		return err
	}
	return s.confirm(path)
}

// earlierFile is a file as it was before Rolecall replaced it. A nil one is no file.
type earlierFile struct {
	path string
	data []byte
	at   time.Time
	mode os.FileMode
}

func readEarlier(path string) (*earlierFile, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := readRegular(path)
	if err != nil {
		return nil, err
	}
	return &earlierFile{path: path, data: data, at: info.ModTime(), mode: info.Mode().Perm()}, nil
}

// exchange publishes data at path in place of old, which the caller has confirmed a copy of. When
// the disk does not confirm the new file, old is put back as it was, or with no old the new file
// is taken away, and the error is ErrNotDurable. When that fails too the error is an
// UnfinishedError: the new file is in use, and kept says where the old one is.
func (s *Store) exchange(path string, data []byte, mode os.FileMode, old *earlierFile, kept string, prepare func(temp string) error) error {
	err := s.publishFile(path, data, mode, prepare)
	if !errors.Is(err, ErrNotDurable) {
		return err
	}
	if back := s.putFileBack(path, data, old); back != nil {
		return &UnfinishedError{InUse: filepath.Base(path), Kept: kept, Cause: errors.Join(err, back)}
	}
	return err
}

// putFileBack undoes the publishing of data at path, unless another program has changed the file
// since.
func (s *Store) putFileBack(path string, data []byte, old *earlierFile) error {
	ours := func() error {
		now, err := readIfPresent(path)
		if err == nil && !bytes.Equal(now, data) {
			err = &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
		}
		return err
	}
	if old == nil {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err := ours(); err != nil {
			return err
		}
		return s.fs().Remove(path)
	}
	err := s.publishFile(old.path, old.data, old.mode, func(temp string) error {
		if err := ours(); err != nil {
			return err
		}
		return dateFile(temp, old.at)
	})
	if errors.Is(err, ErrNotDurable) {
		return nil // it is in place, and a copy of it was confirmed
	}
	return err
}

// dateFile gives a file about to be published the time it had before.
func dateFile(temp string, at time.Time) error { return os.Chtimes(temp, at, at) }

// keepBeside makes a confirmed copy of old in .previous/ beside it, for a file that has no other
// history. The name has part of the contents' digest, so a copy never replaces another.
func (s *Store) keepBeside(old *earlierFile) error {
	const longestStem, digestBytes = 200, 6
	dir, err := realDir(filepath.Dir(old.path), s.fs(), previousDir)
	if err != nil {
		return err
	}
	ext := filepath.Ext(old.path)
	stem := strings.TrimSuffix(filepath.Base(old.path), ext)
	if len(stem) > longestStem {
		stem = strings.ToValidUTF8(stem[:longestStem], "")
	}
	sum := sha256.Sum256(old.data)
	path := filepath.Join(dir, fmt.Sprintf("%s-%x%s", stem, sum[:digestBytes], ext))
	// Written anew even when it is there: an earlier try may have left it unconfirmed.
	return s.publishFile(path, old.data, privateFileMode, func(temp string) error { return dateFile(temp, old.at) })
}

// unfinished reports a change that was made while a step after it failed.
func unfinished(err error) bool {
	_, ok := errors.AsType[*UnfinishedError](err)
	return ok
}
