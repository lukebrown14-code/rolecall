package store

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An Editor or a sync program takes no lock, so it can save a file between Rolecall's last look at
// it and the moment Rolecall replaces or deletes it. So neither is done blind. What had the name is
// kept, whatever it is, and only then compared with what Rolecall expected:
//
//	replace:  swap the new file with the one there, in one operation
//	          compare the one that came out: delete it, or keep it in .previous/ and say so
//	delete:   rename the file into the hold, compare it, and delete it or put it back
//
// Where the disk or system cannot swap, which is all of Windows, a replacement is two renames: the
// old file into the hold, then the new one to its name. In between, the name has no file.
//
// All of it goes through a hold: a folder beside the file, in which each file keeps its own name. A
// stop at any step leaves every version under its name or in the hold, and settleHolds ends what was
// begun, at the next change in that folder or when the Workspace is opened.
//
// A program that has the file open and writes to it after it was compared is beyond this: what it
// writes goes with the file. The comparison comes last, after the disk has confirmed the new file,
// to leave as little time for that as can be.

const (
	holdPrefix = ".rolecall-saving-"
	// incomingDir is in a hold, for the new file while the old one is moved in.
	incomingDir = "incoming"
)

// handover replaces or deletes one file through a hold, the folder dir. at is where the file that is
// to have the name is, and after the change the one that had it.
type handover struct {
	s             *Store
	dir, at, path string
	// spare is where the file that did not get the name is after errNameTaken.
	spare string
}

func (s *Store) newHandover(path string) (*handover, error) {
	folder := filepath.Dir(path)
	s.settleHolds(folder)
	for {
		dir := filepath.Join(folder, fmt.Sprintf("%s%d", holdPrefix, rand.Uint32()))
		err := s.fs().Mkdir(dir, privateDirMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &handover{s: s, dir: dir, at: filepath.Join(dir, filepath.Base(path)), path: path}, nil
	}
}

// closeHold takes the hold away when it is empty. One that is not is left for settleHolds.
func (h *handover) closeHold() {
	if h.spare != "" {
		_ = h.s.fs().Remove(filepath.Dir(h.spare))
	}
	_ = h.s.fs().Remove(h.dir)
}

// dropOut deletes the file at h.at, which is not needed.
func (h *handover) dropOut() { _ = h.s.fs().Remove(h.at) }

// trade gives the file at h.at the name h.path, and moves what had that name to h.at. After an error
// both are where they were, unless it is an UnfinishedError.
func (h *handover) trade() error {
	files := h.s.fs()
	err := files.Swap(h.at, h.path)
	if !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	incoming := filepath.Join(h.dir, incomingDir)
	if err := files.Mkdir(incoming, privateDirMode); err != nil {
		return err
	}
	defer func() {
		if h.spare == "" {
			_ = files.Remove(incoming)
		}
	}()
	next := filepath.Join(incoming, filepath.Base(h.at))
	if err := files.Rename(h.at, next); err != nil {
		return err
	}
	if err := files.Rename(h.path, h.at); err != nil {
		return errors.Join(err, files.Rename(next, h.at))
	}
	err = files.RenameNew(next, h.path)
	if err == nil {
		return nil
	}
	taken := errors.Is(err, fs.ErrExist) // by a file that another program has just made
	if !taken {
		back := files.RenameNew(h.at, h.path)
		if back == nil {
			return errors.Join(err, files.Rename(next, h.at))
		}
		if !errors.Is(back, fs.ErrExist) {
			return h.stuckInHold(errors.Join(err, back))
		}
	}
	h.spare = next
	return errNameTaken
}

// errNameTaken is a trade that found the name taken again after it had moved the file there away. That
// file is at h.at, and the one that was to have the name is at h.spare.
var errNameTaken = errors.New("another program made a file of that name")

// tradeBack undoes a trade that put data at h.path, so that the file at h.at has its name again. undone
// is false when data is still in use, and then h.at is as it was. Another program's file that turns
// up on the way is kept, and err says where.
func (h *handover) tradeBack(data, old []byte) (undone bool, err error) {
	now, err := readIfPresent(h.path)
	if err == nil && !bytes.Equal(now, data) {
		err = &os.PathError{Op: opWrite, Path: h.path, Err: ErrReplacedChanged}
	}
	if err != nil {
		return false, err
	}
	err = h.trade()
	switch {
	case errors.Is(err, errNameTaken):
		// Another program's file has the name. What came out is most likely data; what was to go
		// back is at h.spare.
		if !h.isOne(data) {
			h.keepStranger()
		} else {
			h.dropOut()
		}
		h.at = h.spare
		if h.isOne(old) {
			h.dropOut()
			return true, changedSince(h.path, nil)
		}
		return true, h.savedTwice()
	case unfinished(err):
		return true, err
	case err != nil:
		return false, err
	case h.isOne(data):
		h.dropOut()
		return true, nil
	}
	return true, h.savedTwice()
}

// stuckInHold reports a file that could be neither replaced or deleted nor put back.
func (h *handover) stuckInHold(cause error) error {
	name := filepath.Base(h.path)
	return &UnfinishedError{
		Deleted: name, Cause: cause,
		Detail: fmt.Sprintf("the disk failed while %s was moved, so it is now in %s", name, h.s.shownPath(h.dir)),
		Next:   "Check the disk, then open the Workspace again, which puts it back",
	}
}

// isOne reports whether the file at h.at holds one of texts. One that cannot be read, or is no file,
// does not.
func (h *handover) isOne(texts ...[]byte) bool {
	now, err := readRegular(h.at)
	if err != nil {
		return false
	}
	for _, text := range texts {
		if bytes.Equal(now, text) {
			return true
		}
	}
	return false
}

// keepStranger moves the file at h.at, which another program saved, to .previous/, and returns where
// it is, as the Owner is told it. One that cannot be moved stays in the hold.
func (h *handover) keepStranger() string {
	at, err := h.s.keepOther(h.at, h.path)
	if err != nil {
		at = h.at
	}
	_ = h.s.confirm(at) // as sure as it can be made; the file is there
	return h.s.shownPath(at)
}

// compareOut deals with what came out of a trade: it goes when it is one of expected, which the Owner
// loses nothing with. Anything else is another program's and is kept, and the error says where.
func (h *handover) compareOut(kept string, expected ...[]byte) error {
	if h.isOne(expected...) {
		h.dropOut()
		return nil
	}
	return &UnfinishedError{InUse: filepath.Base(h.path), Kept: kept, Other: h.keepStranger(), Cause: ErrReplacedChanged}
}

// changedSince is the answer when another program's file has the name, so that nothing was changed. check
// may have a better error for it.
func changedSince(path string, check func() error) error {
	if check != nil {
		if err := check(); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
}

// takeAway deletes the file at path if it still holds what same knows. The caller has a confirmed copy
// of that, and kept says where. A file that holds anything else is put back as it is, and the error is
// check's, or ErrReplacedChanged. A missing file is fs.ErrNotExist. The deletion is not confirmed yet.
func (s *Store) takeAway(path, kept string, same func([]byte) bool, check func() error) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	h, err := s.newHandover(path)
	if err != nil {
		return err
	}
	defer h.closeHold()
	if err := s.fs().Rename(path, h.at); err != nil {
		return notDeleted(path, err)
	}
	data, err := readRegular(h.at)
	expected := err == nil && same(data)
	var failed error
	if expected {
		if failed = s.fs().Remove(h.at); failed == nil {
			return nil
		}
	}
	back := s.fs().RenameNew(h.at, path)
	switch {
	case back == nil && expected:
		return notDeleted(path, failed)
	case back == nil:
		return changedSince(path, check)
	case !errors.Is(back, fs.ErrExist):
		err := h.stuckInHold(errors.Join(failed, back))
		if left, ok := errors.AsType[*UnfinishedError](err); ok && expected {
			left.Kept = kept
		}
		return err
	case expected:
		return changedSince(path, check) // the file in the hold has a copy, and settleHolds clears it
	}
	return h.savedTwice()
}

// notDeleted names the file that the Owner knows in the failure of a step of its deletion, which is
// a rename or is about the hold. The file is still at path.
func notDeleted(path string, err error) error {
	if link, ok := errors.AsType[*os.LinkError](err); ok {
		err = link.Err
	} else if at, ok := errors.AsType[*os.PathError](err); ok {
		err = at.Err
	}
	return &os.PathError{Op: "remove", Path: path, Err: err}
}

// savedTwice reports two saves by another program within one change of Rolecall's, which was not made.
func (h *handover) savedTwice() error {
	name := filepath.Base(h.path)
	return &UnfinishedError{
		InUse: name, Other: h.keepStranger(), Cause: ErrReplacedChanged,
		Next: "Read " + name + " again, then make the change again if it is still wanted",
	}
}

func holding(want []byte) func([]byte) bool {
	return func(data []byte) bool { return bytes.Equal(data, want) }
}

// keepOther moves the file at from, which had the name path, to .previous/ beside path. It never
// replaces a file there.
func (s *Store) keepOther(from, path string) (string, error) {
	dir, err := realDir(filepath.Dir(path), s.fs(), previousDir)
	if err != nil {
		return "", err
	}
	data, _ := readRegular(from) // what is no file gets a name all the same
	for n := 1; ; n++ {
		to := filepath.Join(dir, besideName(path, data, n))
		if err := s.fs().RenameNew(from, to); err == nil {
			return to, nil
		} else if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
}

// shownPath is path as the Owner is told it: from the Workspace, with slashes.
func (s *Store) shownPath(path string) string { return filepath.ToSlash(s.relativePath(path)) }

// strangersHold is how old a hold is before it is taken for a stopped program's, on a disk without
// locks, where another program may be at work in it.
const strangersHold = time.Hour

// settleHolds ends each change that was stopped part way in folder. A file whose name is free gets it
// back. One whose name has another file goes to .previous/, or away when that file is the same. What
// cannot be moved stays where it is. The Workspace lock is held.
func (s *Store) settleHolds(folder string) {
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), holdPrefix) {
			s.settleHold(filepath.Join(folder, entry.Name()))
		}
	}
}

func (s *Store) settleHold(dir string) {
	if s.lock != nil && s.lock.noLocks {
		if info, err := os.Lstat(dir); err != nil || time.Since(info.ModTime()) < strangersHold {
			return
		}
	}
	incoming := filepath.Join(dir, incomingDir)
	// The file that had the name comes before the one that was to get it.
	for _, from := range []string{dir, incoming} {
		entries, _ := os.ReadDir(from)
		for _, entry := range entries {
			at := filepath.Join(from, entry.Name())
			if at == incoming && entry.IsDir() {
				continue
			}
			path := filepath.Join(filepath.Dir(dir), entry.Name())
			if strings.HasPrefix(entry.Name(), ".meta-") {
				_ = s.fs().Remove(at) // half written, and never in use
			} else if s.fs().RenameNew(at, path) == nil {
				_ = s.confirm(path)
			} else if s.sameFile(at, path) {
				_ = s.fs().Remove(at)
			} else if kept, err := s.keepOther(at, path); err == nil {
				_ = s.confirm(kept)
			}
		}
	}
	_ = s.fs().Remove(incoming)
	_ = s.fs().Remove(dir)
}

func (s *Store) sameFile(a, b string) bool {
	one, err := readRegular(a)
	if err != nil {
		return false
	}
	other, err := readRegular(b)
	return err == nil && bytes.Equal(one, other)
}

// settleAllHolds is settleHolds for every folder with files of the Owner's.
func (s *Store) settleAllHolds() {
	for _, name := range []string{jobsSegment, cvDir} {
		_ = filepath.WalkDir(filepath.Join(s.root, name), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return nil // what cannot be read has nothing that can be moved
			}
			switch {
			case strings.HasPrefix(entry.Name(), holdPrefix):
				s.settleHold(path)
				return filepath.SkipDir
			case strings.HasPrefix(entry.Name(), "."), entry.Name() == ArchiveDir, entry.Name() == sentDir:
				return filepath.SkipDir
			}
			return nil
		})
	}
	s.settleHolds(s.root)
}
