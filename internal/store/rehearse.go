package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

// errRehearsal refuses a write to the disk, or another program, while a change is rehearsed.
var errRehearsal = errors.New("a rehearsed change writes nothing and starts no program")

// Rehearse runs change up to its first write or program, which is refused, so that what change checks
// before it is known without changing the Workspace. change is given a Store whose database
// connection takes no write, whose FileSystem makes none and whose runProgram starts none.
// wrote reports that change tried to write a file or start a program; WouldWrite tells the same of an error a database write gave it.
// The error is change's own. The caller has the Workspace lock.
//
// It is safe because every write of the Store goes through one of the first two, and every
// program through the last (TestOnlyRunProgramStartsAProgram). Only the
// functions TestOnlyTheseWriteAroundTheFileSystem names reach the disk another way, and
// none is a client's change.
func (s *Store) Rehearse(ctx context.Context, change func(*Store) error) (wrote bool, err error) {
	if !s.locked {
		return false, errors.New("a rehearsal needs the Workspace lock")
	}
	db, err := openWorkspaceDB(s.root, "&_pragma=query_only(1)")
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	if err := db.PingContext(ctx); err != nil {
		return false, err
	}
	files := &refusingFiles{}
	rehearsed := *s
	rehearsed.files, rehearsed.db = files, db
	err = change(&rehearsed)
	return files.tried, err
}

// runProgram runs job, streaming what it prints to stdout. It is the one way a Store starts
// another program, so that a rehearsal starts none: the Owner has not been asked yet.
func (s *Store) runProgram(ctx context.Context, job process.Job, stdout io.Writer) error {
	if f, rehearsing := s.files.(*refusingFiles); rehearsing {
		return f.refuse()
	}
	return process.RunStreaming(ctx, job, stdout)
}

// WouldWrite reports that err is a write or a program Rehearse refused.
func WouldWrite(err error) bool {
	const primaryCode = 0xff
	var refused *sqlite.Error
	return errors.Is(err, errRehearsal) ||
		errors.As(err, &refused) && refused.Code()&primaryCode == sqlite3.SQLITE_READONLY
}

// refusingFiles is the FileSystem of a rehearsal. What would change nothing succeeds, as a
// folder made where there is one.
type refusingFiles struct{ tried bool }

func (f *refusingFiles) refuse() error {
	f.tried = true
	return errRehearsal
}

func (f *refusingFiles) CreateTemp(string, string) (AtomicFile, error) { return nil, f.refuse() }
func (f *refusingFiles) Rename(string, string) error                   { return f.refuse() }
func (f *refusingFiles) RenameNew(string, string) error                { return f.refuse() }
func (f *refusingFiles) Swap(string, string) error                     { return f.refuse() }
func (f *refusingFiles) Remove(string) error                           { return f.refuse() }
func (f *refusingFiles) RemoveAll(string) error                        { return f.refuse() }
func (f *refusingFiles) SyncDir(string) error                          { return nil }

func (f *refusingFiles) MkdirAll(path string, _ os.FileMode) error {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return nil
	}
	return f.refuse()
}

func (f *refusingFiles) Mkdir(path string, _ os.FileMode) error {
	if _, err := os.Lstat(path); err == nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: os.ErrExist}
	}
	return f.refuse()
}

// ApplicationState names one Application as it is now: its record, assessment, Interest,
// events and the files in its folder. It changes when any of them does, and not when
// another Application, a Track or a setting does.
func (s *Store) ApplicationState(folder string) (Revision, error) {
	row, err := s.applicationRow(folder)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	a := row.app
	// The revision counts each write of the record, but not of what is kept beside it.
	_, _ = fmt.Fprintf(sum, "%d.%d %q %q %q\n", row.id, row.revision, a.SubmissionState, a.OwnerInterest, fmt.Sprintf("%+v", a.Assessment))
	if err := s.applicationEventState(sum, row.id); err != nil {
		return "", err
	}
	err = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if errors.Is(err, os.ErrNotExist) && path == folder {
				return nil // a record without a folder
			}
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(sum, "%q %d %d\n", path, info.Size(), info.ModTime().UnixNano())
		return err
	})
	if err != nil {
		return "", err
	}
	return Revision(fmt.Sprintf("%x", sum.Sum(nil))), nil
}

func (s *Store) applicationEventState(to io.Writer, id int64) error {
	if !s.Imported() {
		return nil
	}
	var events, revisions sql.NullInt64
	err := s.db.QueryRow(`SELECT max(e.id), count(*) FROM application_events e
 JOIN application_event_revisions r ON r.event_id=e.id WHERE e.application_id=?`, id).Scan(&events, &revisions)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(to, "%d %d\n", events.Int64, revisions.Int64)
	return err
}
