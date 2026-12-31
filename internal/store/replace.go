package store

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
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

// confirm flushes the folders first, and then every folder from the one path is in up to the
// Workspace, so that a file there is found after a power cut. A flush that fails is ErrNotDurable.
func (s *Store) confirm(path string, first ...string) error {
	root := filepath.Clean(s.root)
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := confirmFolders(s.files, append(first, dir)...); err != nil {
			return &os.PathError{Op: opWrite, Path: path, Err: fmt.Errorf("%w: %w", ErrNotDurable, err)}
		}
		first = nil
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

// publishFile writes data to path whole, and confirms it. It is for the copies that Rolecall keeps:
// it replaces whatever has the name, and exchange does not. prepare is asked just before the file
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

// exchange publishes data at path in place of old, which the caller has confirmed a copy of, or as a
// new file with no old. prepare is asked just before, and given the temporary file. A file that
// another program made meanwhile where there was none is left, and nothing is changed. One that it
// saved over old is kept in .previous/kept/, and the error is an UnfinishedError that says so: the change
// is made.
//
// When the disk does not confirm the new file, what it replaced is put back as it was, or with no old
// the new file is taken away, and the error is ErrNotDurable. When that fails too the error is an
// UnfinishedError: the new file is in use, and kept says where the old one is.
func (s *Store) exchange(path string, data []byte, mode os.FileMode, old *earlierFile, kept string, prepare func(temp string) error) error {
	h, err := s.newHandover(path)
	if err != nil {
		return err
	}
	defer h.closeHold()
	staged, err := stageFile(s.files, h.at, data, mode)
	if err != nil {
		return err
	}
	if err := staged.place(); err != nil {
		staged.drop()
		return err
	}
	check := func() error {
		if prepare == nil {
			return nil
		}
		return prepare(h.at)
	}
	if err := check(); err != nil {
		h.dropOut()
		return err
	}
	if old == nil {
		return h.giveNewName(data, check)
	}
	err = h.trade()
	switch {
	case errors.Is(err, errNameTaken):
		_ = s.fs().Remove(h.spare)
		if h.isOne(old.data) {
			h.dropOut()
			return changedSince(path, check)
		}
		return h.savedTwice()
	case unfinished(err):
		return err
	case errors.Is(err, fs.ErrNotExist): // another program has just deleted the old one
		h.dropOut()
		return changedSince(path, check)
	case err != nil:
		h.dropOut()
		return err
	}
	if refused, err := h.refuseEntry(data); refused {
		return err
	}
	err = s.confirm(path, h.dir)
	if err == nil {
		return s.stillOurs(path, data, h.compareOut(kept, old.data, data))
	}
	undone, back := h.tradeBack(data, old.data)
	if undone {
		return cmp.Or(back, err)
	}
	left := &UnfinishedError{InUse: filepath.Base(path), Kept: kept, Cause: errors.Join(err, back)}
	if other, ok := errors.AsType[*UnfinishedError](h.compareOut(kept, old.data, data)); ok {
		left.Other = other.Other
	}
	return s.stillOurs(path, data, left)
}

// giveNewName gives the file at h.at its name, which nothing has, and confirms it.
func (h *handover) giveNewName(data []byte, check func() error) error {
	if err := h.s.fs().RenameNew(h.at, h.path); errors.Is(err, fs.ErrExist) {
		h.dropOut()
		return changedSince(h.path, check)
	} else if err != nil {
		h.dropOut()
		return err
	}
	err := h.s.confirm(h.path)
	if err == nil {
		return h.s.stillOurs(h.path, data, nil)
	}
	if back := h.s.takeAway(h.path, "", holding(data), nil); back != nil && !errors.Is(back, fs.ErrNotExist) {
		return h.s.stillOurs(h.path, data, &UnfinishedError{InUse: filepath.Base(h.path), Cause: errors.Join(err, back)})
	}
	return err
}

// sameEntry finds which of n files is the one at path, which info identifies: the one of exactly
// that name, or else the same file under a name that the disk takes for it, by its letter case or
// how its accents are written. Two names can be links to one file, so the name comes first. It is
// -1 for none.
func sameEntry(path string, info os.FileInfo, n int, file func(i int) (name string, info os.FileInfo)) int {
	found := -1
	for i := range n {
		name, at := file(i)
		if !os.SameFile(info, at) {
			continue
		}
		if name == filepath.Base(path) {
			return i
		}
		if found < 0 || strings.EqualFold(name, filepath.Base(path)) {
			found = i
		}
	}
	return found
}

// confirmDeleted flushes the folder of a file that was just deleted. The file stays deleted, so a
// flush that failed is an UnfinishedError with where its copy is.
func (s *Store) confirmDeleted(path, kept string) error {
	if err := s.confirm(path); err != nil {
		return &UnfinishedError{Deleted: filepath.Base(path), Kept: kept, Cause: err}
	}
	return nil
}

// putFileBack undoes the publishing of data at path, unless another program has changed the file
// since. An UnfinishedError is one that is back, with a warning, when Made says so.
func (s *Store) putFileBack(path string, data []byte, old *earlierFile) error {
	if old == nil {
		if err := s.takeAway(path, "", holding(data), nil); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	ours := &earlierFile{path: path, data: data}
	return s.exchange(old.path, old.data, old.mode, ours, "", func(temp string) error {
		now, err := readIfPresent(path)
		if err == nil && !bytes.Equal(now, data) {
			err = &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
		}
		return cmp.Or(err, dateFile(temp, old.at))
	})
}

// dateFile gives a file about to be published the time it had before.
func dateFile(temp string, at time.Time) error { return os.Chtimes(temp, at, at) }

// keepBeside makes a confirmed copy of old in .previous/ beside it, for a file that has no other
// history. The name has part of the contents' digest. One that is taken by anything else, such as a
// copy that was edited since, is left, and the new copy gets another.
func (s *Store) keepBeside(old *earlierFile) error {
	dir, err := realDir(filepath.Dir(old.path), s.fs(), previousDir)
	if err == nil {
		_, err = s.keepCopy(dir, old)
	}
	return err
}

// keepCopy is keepBeside in the folder dir, and returns where the copy is.
func (s *Store) keepCopy(dir string, old *earlierFile) (string, error) {
	for n := 1; ; n++ {
		path := filepath.Join(dir, besideName(old.path, old.data, n))
		// Written anew when the same copy is there: an earlier try may have left it unconfirmed.
		if free, err := freeOrSame(path, old.data); err != nil {
			return "", err
		} else if !free {
			continue
		}
		return path, s.publishFile(path, old.data, privateFileMode, func(temp string) error {
			if free, err := freeOrSame(path, old.data); err != nil || !free {
				return errors.Join(err, &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged})
			}
			return dateFile(temp, old.at)
		})
	}
}

// besideName is the nth name to try for the copy in .previous/ of the file at path that holds data.
func besideName(path string, data []byte, n int) string {
	const longestStem, digestBytes = 200, 6
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(filepath.Base(path), ext)
	if len(stem) > longestStem {
		stem = strings.ToValidUTF8(stem[:longestStem], "")
	}
	sum := sha256.Sum256(data)
	name := fmt.Sprintf("%s-%x", stem, sum[:digestBytes])
	if n > 1 {
		name = fmt.Sprintf("%s-%d", name, n)
	}
	return name + ext
}

// freeOrSame reports whether nothing is at path, or a file that holds exactly data.
func freeOrSame(path string, data []byte) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return false, err
	}
	now, err := readRegular(path)
	return err == nil && bytes.Equal(now, data), err
}

// keptBoth reports a change that was made in full, while another program's save of the same file,
// or Rolecall's own, was kept beside it. What is left of the change goes on, and then ends with err.
func keptBoth(err error) bool {
	left, ok := errors.AsType[*UnfinishedError](err)
	return ok && Made(err) && (left.Other != "" || left.Ours != "") && left.Cause == ErrReplacedChanged
}

// withOther adds what a keptBoth error says to left, a later failure of the same change.
func withOther(left *UnfinishedError, both error) *UnfinishedError {
	if keptBoth(both) {
		if was, ok := errors.AsType[*UnfinishedError](both); ok {
			left.Other, left.Ours = cmp.Or(was.Other, left.Other), cmp.Or(was.Ours, left.Ours)
		}
	}
	return left
}

// unfinished reports a change that was made while a step after it failed.
func unfinished(err error) bool {
	_, ok := errors.AsType[*UnfinishedError](err)
	return ok
}
