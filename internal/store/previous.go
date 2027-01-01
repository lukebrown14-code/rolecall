package store

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// previousDir is the folder beside a file where KeepingPrevious keeps the version it
// replaced, under the same name. It holds one version of each file, and no reader opens it.
const previousDir = ".previous"

// ErrReplacedChanged reports a file that changed between its copy being made and its
// replacement, by a program that does not take the Workspace lock, such as an Editor. The
// file was left as it is.
var ErrReplacedChanged = errors.New("changed while it was being replaced, so it was left as it is; read it again")

// ownWrites remembers the text this process last wrote to each file through
// KeepingPrevious, as a sum by path. A path is compared ignoring case, as some disks do, so
// that another spelling of it does not pass for the Owner's own text.
type ownWrites struct {
	mu   sync.Mutex
	sums map[string][sha256.Size]byte
}

func (o *ownWrites) record(path string, data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sums[strings.ToLower(path)] = sha256.Sum256(data)
}

func (o *ownWrites) holds(path string, data []byte) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	sum, ok := o.sums[strings.ToLower(path)]
	return ok && sum == sha256.Sum256(data)
}

// KeepingPrevious returns a Store whose WriteDocument, ReplaceJD, ReplaceFit and WriteCV
// first copy what they replace to .previous/<name> beside it. kept, which may be nil, is
// told the path of the copy once the file is replaced. A copy that cannot be made refuses the
// write. Everything else is shared with s.
//
// There is one copy of each file, so it has to be the one worth having. A client writes a
// file several times in a row, and its own drafts must not push out the Owner's version: when
// what is replaced is exactly what this process itself last wrote there, the copy already
// kept stays. A file that is blank, or already holds the new text, is not copied.
func (s *Store) KeepingPrevious(kept func(copy string)) *Store {
	c := *s
	c.keepsPrevious, c.kept = true, kept
	return &c
}

// replace writes data to path in place of what is there, by exchange, if check allows it, asked
// first and again just before; a nil check allows it. The caller has made a confirmed copy of what
// is there, and kept says where. KeepingPrevious's own copy is made here: it is ready and
// confirmed before the file is replaced, and takes the place of the older copy only after, so a
// save that fails leaves both as they were.
func (s *Store) replace(path string, data []byte, mode os.FileMode, kept string, check func() error) error {
	if check == nil {
		check = func() error { return nil }
	}
	if err := check(); err != nil {
		return err
	}
	before, err := readEarlier(path)
	if err != nil {
		return err
	}
	if s.keepsPrevious && before != nil && bytes.Equal(before.data, data) {
		return s.alreadySaved(path, kept) // nothing to change, and whoever wrote it, it is still theirs
	}
	var staged *stagedFile
	previous := ""
	if s.keepsPrevious && before != nil {
		if staged, previous, err = s.stagePrevious(path, before.data); err != nil {
			return err
		}
		defer staged.drop()
	}
	err = s.exchange(path, data, mode, before, kept, func(string) error {
		if err := check(); err != nil {
			return err
		}
		now, err := readIfPresent(path)
		if err == nil && ((now == nil) != (before == nil) || before != nil && !bytes.Equal(now, before.data)) {
			err = &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
		}
		return err
	})
	if err != nil && !keptBoth(err) {
		return err
	}
	both := err
	if staged != nil {
		err := staged.place()
		if err == nil {
			err = s.confirm(staged.path)
		}
		if err != nil {
			return withOther(&UnfinishedError{InUse: filepath.Base(path), Kept: kept, step: "The copy in " + previousDir + " was not replaced", Cause: err}, both)
		}
	}
	if s.keepsPrevious {
		s.own.record(path, data)
	}
	if previous != "" && s.kept != nil {
		s.kept(previous)
	}
	return both
}

// alreadySaved answers a write of what path holds already. An earlier try may have left it there
// unconfirmed, with its copy in .previous/, so both are confirmed now.
func (s *Store) alreadySaved(path, kept string) error {
	last := path
	if older := filepath.Join(filepath.Dir(path), previousDir, filepath.Base(path)); s.unlinked(older) == nil {
		if there, _ := lexists(older); there {
			last = older // on the way to the Workspace folder are those that path needs
		}
	}
	if err := s.confirm(last); err != nil {
		return &UnfinishedError{InUse: filepath.Base(path), Kept: kept, Cause: err}
	}
	return nil
}

// stagePrevious makes a confirmed copy of before, what path holds now, in its .previous/, and
// returns it with the path it is to have. With the path of the copy already there it returns no
// file when before is this process's own text, and with neither there is nothing to keep.
func (s *Store) stagePrevious(path string, before []byte) (*stagedFile, string, error) {
	if len(bytes.TrimSpace(before)) == 0 {
		return nil, "", nil
	}
	folder, name := filepath.Split(path)
	kept := filepath.Join(folder, previousDir, name)
	// Nothing of the Owner's is written through a link, or over something that is no file.
	if err := s.unlinked(kept); err != nil {
		return nil, "", err
	}
	if _, err := realDir(filepath.Clean(folder), s.fs(), previousDir); err != nil {
		return nil, "", err
	}
	info, err := os.Lstat(kept)
	switch {
	case err == nil && !info.Mode().IsRegular():
		return nil, "", &os.PathError{Op: opWrite, Path: kept, Err: errors.New("is not a regular file")}
	case err == nil && s.own.holds(path, before):
		return nil, kept, nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return nil, "", err
	}
	staged, err := stageFile(s.files, kept, before, privateFileMode)
	if err != nil {
		return nil, "", err
	}
	if err := s.confirm(kept); err != nil {
		staged.drop()
		return nil, "", err
	}
	return staged, kept, nil
}

// readIfPresent is readRegular where a missing file is nil, and an empty one is not.
func readIfPresent(path string) ([]byte, error) {
	b, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}
