package store

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// An Editor or a sync program takes no lock, so it can save a file between Rolecall's last look at
// it and the moment Rolecall replaces or deletes it. So neither is done blind. What had the name is
// kept, whatever it is, and only then compared with what Rolecall expected:
//
//	replace:  swap the new file with the one there, in one operation
//	          compare the one that came out: delete it, or keep it in .previous/kept/ and say so
//	delete:   rename the file into the hold, compare it, and delete it or put it back
//
// Where the disk or system cannot swap, which is all of Windows, a replacement is two renames: the
// old file into the hold, then the new one to its name. In between, the name has no file.
//
// All of it goes through a hold: a folder beside the file, in which each file keeps its own name. A
// stop at any step leaves every version under its name or in the hold, and settleHolds clears that up, at
// the next change in that folder or when the Workspace is opened. It deletes no whole file.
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
		back := h.putBack()
		if back == nil {
			if there, _ := lexists(h.at); there {
				h.at = next // what came out is a copy too many, or the only sure one, and stays in the hold
				return err
			}
			return errors.Join(err, files.Rename(next, h.at))
		}
		if !errors.Is(back, fs.ErrExist) {
			return h.stuckInHold(errors.Join(err, back), "puts it back")
		}
	}
	h.spare = next
	return errNameTaken
}

// putBack gives the file at h.at, which was moved there, its name again. When the disk refuses to rename
// it, a copy gets the name. It is fs.ErrExist when another program has made a file there.
func (h *handover) putBack() error {
	err := h.s.fs().RenameNew(h.at, h.path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if copyErr := copyNew(h.at, h.path); copyErr != nil {
		if errors.Is(copyErr, fs.ErrExist) {
			return copyErr
		}
		return errors.Join(err, copyErr)
	}
	if h.s.confirm(h.path) == nil {
		h.dropOut()
	}
	return nil
}

// copyNew writes the file at from to to, where there must be none, with its mode and time. A copy that
// is not whole is taken away.
func copyNew(from, to string) error {
	info, err := identify(from)
	if err != nil {
		return err
	}
	data, err := readRegular(from)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Chmod(info.Mode().Perm()), flushFile(f), f.Close())
	if err != nil {
		return errors.Join(err, os.Remove(to))
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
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

// stuckInHold reports a file that could be neither replaced or deleted nor put back. then is what
// settleHold does with it.
func (h *handover) stuckInHold(cause error, then string) error {
	name := filepath.Base(h.path)
	return &UnfinishedError{
		Deleted: name, Cause: cause,
		Detail: fmt.Sprintf("the disk failed while %s was moved, so it is now in %s", name, h.s.shownPath(h.dir)),
		Next:   "Check the disk, then open the Workspace again, which " + then,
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

// keepStranger moves the file at h.at, which another program saved, to .previous/kept/, and returns
// where it is, as the Owner is told it. One that cannot be moved, or is a link, stays in the hold.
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

// refuseEntry is for what came out of a trade and is no file, such as a link that another program put
// there. It has no contents to keep, so it goes back to where it was, and data out again. refused is
// false when that failed.
func (h *handover) refuseEntry(data []byte) (refused bool, err error) {
	info, err := os.Lstat(h.at)
	if err != nil || info.Mode().IsRegular() {
		return false, nil
	}
	kind := "a folder or another special entry"
	if info.Mode()&os.ModeSymlink != 0 {
		kind = "a link"
	}
	undone, err := h.tradeBack(data, nil)
	if !undone {
		return false, nil
	}
	_ = h.s.confirm(h.path, h.dir)
	return true, cmp.Or(err, error(&os.PathError{Op: opWrite, Path: h.path, Err: fmt.Errorf("is now %s, and %w", kind, ErrReplacedChanged)}))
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
	var back error
	if expected {
		back = s.fs().RenameNew(h.at, path) // no copy of a file that is to go
	} else {
		back = h.putBack()
	}
	switch {
	case back == nil && expected:
		return notDeleted(path, failed)
	case back == nil:
		return changedSince(path, check)
	case !errors.Is(back, fs.ErrExist):
		err := h.stuckInHold(errors.Join(failed, back), "moves it to .previous/"+keptDir+" beside where it was")
		if left, ok := errors.AsType[*UnfinishedError](err); ok && expected {
			left.Kept = kept
		}
		return err
	case expected:
		return changedSince(path, check) // the file in the hold has a copy, and settleHolds keeps it too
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

// keptDir is in .previous/, for a file that was in conflict with another. No CV, Document or other
// copy of Rolecall's gets a name there, so none takes the place of such a file.
const keptDir = "kept"

// keepOther moves the file at from, which had the name path, to .previous/kept/ beside path. It never
// replaces a file there. A link stays where it is, as one that says where to go from its own folder
// would lead elsewhere.
func (s *Store) keepOther(from, path string) (string, error) {
	data, err := readRegular(from)
	if err != nil {
		return "", err
	}
	dir, err := realDir(filepath.Dir(path), s.fs(), previousDir, keptDir)
	if err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		to := filepath.Join(dir, besideName(path, data, n))
		err := s.fs().RenameNew(from, to)
		switch {
		case err == nil:
			return to, nil
		case !errors.Is(err, fs.ErrExist):
			return "", err
		case oneFile(from, to): // moved before, but for the name it had
			return to, s.fs().Remove(from)
		}
	}
}

// oneFile reports whether a and b are two names of one file.
func oneFile(a, b string) bool {
	one, err := identify(a)
	if err != nil {
		return false
	}
	other, err := identify(b)
	return err == nil && os.SameFile(one, other)
}

// stillOurs is err, the outcome of a save of data at path, unless the file there holds something else by
// now. Then what Rolecall saved is kept in .previous/kept/, and the error says so. This sees what was
// saved until it looks, and no save after that.
func (s *Store) stillOurs(path string, data []byte, err error) error {
	if len(data) == 0 {
		return err // nothing of it can be lost
	}
	now, readErr := readRegular(path)
	if info, lookErr := os.Lstat(path); readErr == nil && bytes.Equal(now, data) ||
		readErr != nil && !errors.Is(lookErr, fs.ErrNotExist) && (lookErr != nil || info.Mode().IsRegular()) {
		return err // or it cannot be read, which says nothing
	}
	name := filepath.Base(path)
	left := &UnfinishedError{InUse: name, Cause: ErrReplacedChanged}
	if was, ok := errors.AsType[*UnfinishedError](err); ok {
		left = was
	}
	dir, err := realDir(filepath.Dir(path), s.fs(), previousDir, keptDir)
	if err == nil {
		var at string
		at, err = s.keepCopy(dir, &earlierFile{path: path, data: data, at: time.Now()})
		if errors.Is(err, ErrNotDurable) {
			err = nil // it is there, as sure as that disk makes it
		}
		left.Ours = s.shownPath(at)
	}
	if err != nil {
		left.Detail = left.what() + ". Another program changed " + name + " just after that, and what Rolecall saved could not be kept"
		left.Ours, left.Next = "", "Read "+name+" again, then make the change again if it is still wanted"
	}
	return left
}

// shownPath is path as the Owner is told it: from the Workspace, with slashes.
func (s *Store) shownPath(path string) string { return filepath.ToSlash(s.relativePath(path)) }

// strangersHold is how old a hold is before it is taken for a stopped program's, on a disk without
// locks, where another program may be at work in it.
const strangersHold = time.Hour

// settleHolds ends each change that was stopped part way in folder. What cannot be moved stays where it
// is. The Workspace lock is held.
func (s *Store) settleHolds(folder string) {
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		if entry.IsDir() && isHold(entry.Name()) {
			s.settleHold(filepath.Join(folder, entry.Name()))
		}
	}
}

// isHold reports a name that newHandover gives. Any other is the Owner's.
func isHold(name string) bool {
	digits, ok := strings.CutPrefix(name, holdPrefix)
	n, err := strconv.ParseUint(digits, 10, 32)
	return ok && err == nil && strconv.FormatUint(n, 10) == digits
}

// halfWritten is the name of a file that stageFile has not finished.
var halfWritten = regexp.MustCompile(`^\.meta-[0-9]+$`)

// holdFiles are the names of the files in a hold: the one at its top, and the one in incoming/. Each is
// "" for none. ok is false for a folder that holds anything a handover does not leave there.
func holdFiles(dir string) (top, incoming string, ok bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", false
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() == incomingDir {
			within, err := os.ReadDir(filepath.Join(dir, incomingDir))
			if err != nil || len(within) > 1 {
				return "", "", false
			}
			if len(within) == 1 {
				incoming = within[0].Name()
			}
		} else if top != "" {
			return "", "", false
		} else {
			top = entry.Name()
		}
	}
	if halfWritten.MatchString(top) || halfWritten.MatchString(incoming) {
		return top, incoming, len(entries) == 1 && incoming == ""
	}
	return top, incoming, top == "" || incoming == "" || top == incoming
}

// settleHold ends the change that left the hold dir. With a file at the top and one still in incoming/,
// the first had the name and the second was about to get it, so a name that is free is the first's
// again. Nothing else says which file is which: a deleted file, one that was replaced and one not yet
// in use look the same. So every other goes to .previous/kept/, and the Owner is told.
func (s *Store) settleHold(dir string) {
	if s.lock != nil && s.lock.noLocks {
		if info, err := os.Lstat(dir); err != nil || time.Since(info.ModTime()) < strangersHold {
			return
		}
	}
	top, next, ok := holdFiles(dir)
	if !ok {
		s.noteHold(dir, "")
		return
	}
	folder, incoming := filepath.Dir(dir), filepath.Join(dir, incomingDir)
	if halfWritten.MatchString(top) {
		_ = s.fs().Remove(filepath.Join(dir, top)) // never whole, and never in use
		top = ""
	}
	if top != "" && next != "" {
		if path := filepath.Join(folder, top); s.fs().RenameNew(filepath.Join(dir, top), path) == nil {
			_ = s.confirm(path, dir)
			top = ""
		}
	}
	kept := ""
	for _, left := range []struct{ at, name string }{{dir, top}, {incoming, next}} {
		if left.name == "" {
			continue
		}
		file, path := filepath.Join(left.at, left.name), filepath.Join(folder, left.name)
		if oneFile(file, path) {
			_ = s.fs().Remove(file) // a second name of the file in use
		} else if to, err := s.keepOther(file, path); err == nil {
			_ = s.confirm(to, left.at)
			kept = filepath.Dir(to)
		}
	}
	_ = s.fs().Remove(incoming)
	_ = s.fs().Remove(dir)
	if kept != "" {
		s.noteHold("", kept)
	}
	if there, _ := lexists(dir); there {
		s.noteHold(dir, "")
	}
}

// noteHold tells the Owner of a hold that stays, or of the folder that files of one went to. Like the
// other notes it names no file.
func (s *Store) noteHold(hold, kept string) {
	if s.privacy == nil {
		return // a Store that opened no folder
	}
	const stopped = "Rolecall stopped, or the disk failed, while it saved or deleted a file. "
	at, text := kept, stopped+"What it could not put back is now in `%s/`. That can be an earlier version, one by another program, or one that Rolecall had not finished saving. Compare it with the file in use, and copy over what you need."
	if hold != "" {
		at, text = hold, stopped+"It left the folder `%s/` as it is, because it cannot tell what is in it or cannot move it. Move what you need out of that folder, then delete it."
	}
	s.note(privacyNote{text: fmt.Sprintf(text, DisplayText(s.shownPath(at))), still: func() bool {
		there, err := lexists(at)
		return there || err != nil
	}})
}

// settleAllHolds is settleHolds for every folder with files of the Owner's. A sent copy is never
// changed, so none is in one.
func (s *Store) settleAllHolds() {
	for _, name := range []string{jobsSegment, cvDir} {
		_ = filepath.WalkDir(filepath.Join(s.root, name), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return nil // what cannot be read has nothing that can be moved
			}
			switch {
			case isHold(entry.Name()):
				s.settleHold(path)
				return filepath.SkipDir
			case entry.Name() == previousDir, name == jobsSegment && isSentFolder(entry.Name()) &&
				strings.Count(s.shownPath(path), "/") == applicationDepth:
				return filepath.SkipDir
			}
			return nil
		})
	}
	s.settleHolds(s.root)
}
