package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// sentUndonePrefix starts the name of a sent/ whose move was undone.
	sentUndonePrefix = "sent.undone-"
	// sentUnfinishedPrefix starts the name of one made by a move that did not finish.
	sentUnfinishedPrefix = "sent.unfinished-"
)

// frozenFile is one file of a sent copy.
type frozenFile struct {
	size int
	sum  [sha256.Size]byte
}

// readSent reads each file of the sent copy in dir, by its slash path there. One that cannot be read
// is there without its bytes, and is an error.
func readSent(dir string) (map[string]frozenFile, error) {
	files := map[string]frozenFile{}
	var failed error
	err := filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			failed = errors.Join(failed, err)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, at)
		if err != nil {
			return err
		}
		data, err := readRegular(at)
		if err != nil {
			failed = errors.Join(failed, err)
			files[filepath.ToSlash(rel)] = frozenFile{}
			return nil
		}
		files[filepath.ToSlash(rel)] = frozenFile{len(data), sha256.Sum256(data)}
		return nil
	})
	return files, errors.Join(err, failed)
}

// setAsideSent renames sent/ to prefix with the day (and -2, -3… when that is taken), in the
// folder and in the database, and returns the name. The caller has the Workspace lock.
func (s *Store) setAsideSent(folder, prefix string, at time.Time) (string, error) {
	base := prefix + at.Format(time.DateOnly)
	name := base
	for n := 2; ; n++ {
		there, err := lexists(filepath.Join(folder, name))
		if err != nil {
			return "", err
		}
		if !there {
			break
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
	if err := s.fs().Rename(filepath.Join(folder, sentDir), filepath.Join(folder, name)); err != nil {
		return "", err
	}
	old := s.relativePath(filepath.Join(folder, sentDir)) + "/"
	next := s.relativePath(filepath.Join(folder, name)) + "/"
	if _, err := s.db.Exec("UPDATE application_sent_files SET path=?||substr(path,length(?)+1) WHERE instr(path,?)=1", next, old, old); err != nil {
		return "", errors.Join(err, s.fs().Rename(filepath.Join(folder, name), filepath.Join(folder, sentDir)))
	}
	return name, nil
}

// unfinishedSent names the changed copies kept in an Application's folder, whose entries these
// are, or is "". The Owner is told of them by name, so no stop between keeping one and
// answering the client hides it.
func unfinishedSent(entries []os.DirEntry) string {
	var names []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), sentUnfinishedPrefix) {
			names = append(names, e.Name())
		}
	}
	return strings.Join(names, ", ")
}
