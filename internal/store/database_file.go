package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
)

// A sync program, or an Owner who puts an old copy back, can replace rolecall.sqlite while
// Rolecall has it open. An open file outlives its name, so Rolecall would go on reading, saving to
// and backing up a file that nothing opens again. Every write and backup therefore looks first
// at whether the database is still the one that was opened (refuseIfReplaced), and looks again
// when it is done (settleDatabase).

const reopen = "Open the Workspace again: quit and reopen Rolecall, or reconnect it in your AI client"

// ErrDatabaseReplaced refuses a write or a backup once another file, or an older copy, is in the
// place of the database that was opened.
var ErrDatabaseReplaced = errors.New("another program replaced or removed rolecall.sqlite, the Workspace's database, while Rolecall had it open, so nothing was saved. " + reopen)

// ErrReplacedMeanwhile is ErrDatabaseReplaced found once the change was made.
var ErrReplacedMeanwhile error = replacedMeanwhile{}

type replacedMeanwhile struct{}

func (replacedMeanwhile) Error() string {
	return "another program replaced or removed rolecall.sqlite, the Workspace's database, while Rolecall was saving, so the last change may be missing. " + reopen + ", then check that change"
}

func (replacedMeanwhile) Is(target error) bool { return target == ErrDatabaseReplaced }

// openedDatabase is the database file that a Store opened. Every Store handed out shares it.
type openedDatabase struct {
	path string
	// file has the identity that the file had just before SQLite opened it.
	file os.FileInfo
	// seen is the database when a write or a look last ended. Only a holder of the Workspace lock
	// reads or sets it.
	seen databaseState
	// overwritten is set while an older copy is written over the database, which file cannot show.
	overwritten atomic.Bool
}

// databaseState tells a database that others have only added to from another copy of it.
type databaseState struct {
	size, modified int64
	// counter is SQLite's count of the changes to the file, which each one moves on.
	counter int64
	// newest are the last rows of the tables that only ever grow.
	newest [3]newestRow
}

type newestRow struct {
	id   int64
	text string
}

func (d databaseState) known() bool { return d.size > 0 }

func (d databaseState) stats(info os.FileInfo) bool {
	return d.size == info.Size() && d.modified == info.ModTime().UnixNano()
}

// The rows of the tables that only ever grow, each with what sets it apart.
const (
	statusRows   = "(SELECT rowid AS id, application_id||' '||seq||' '||status||' '||at AS text FROM status_history)"
	profileRows  = "(SELECT id, record||' '||actor||' '||created||' '||coalesce(length(content),-1) AS text FROM profile_versions)"
	documentRows = "(SELECT id, application_id||' '||name||' '||recorded||' '||hex(digest) AS text FROM document_versions WHERE pending=0)"

	newestOf = "coalesce((SELECT %[1]s FROM %[2]s ORDER BY id DESC LIMIT 1),%[3]s)"
	stillHas = "EXISTS(SELECT 1 FROM %s WHERE id=? AND text=?)"
)

// The change counter is the four bytes at offset 24 of the file:
// https://www.sqlite.org/fileformat.html#file_change_counter. It is read through SQLite, as closing
// any other handle on the file would drop the locks of this program's own connections.
var stateQuery, holdsQuery = func() (state, holds string) {
	state = "SELECT (SELECT hex(substr(data,25,4)) FROM sqlite_dbpage WHERE pgno=1)"
	holds = "SELECT "
	for i, rows := range []string{statusRows, profileRows, documentRows} {
		state += "," + fmt.Sprintf(newestOf, "id", rows, "0") + "," + fmt.Sprintf(newestOf, "text", rows, "''")
		if i > 0 {
			holds += " AND "
		}
		holds += "(?=0 OR " + fmt.Sprintf(stillHas, rows) + ")"
	}
	return state, holds
}()

// stateOf is the database as db reads it, with info for its size and time. follows is false when
// was cannot have become it: its count went back, or a row that it had is gone.
func stateOf(db *sql.DB, info os.FileInfo, was databaseState) (now databaseState, follows bool, err error) {
	now.size, now.modified = info.Size(), info.ModTime().UnixNano()
	var counter string
	n := &now.newest
	if err := db.QueryRow(stateQuery).Scan(&counter, &n[0].id, &n[0].text, &n[1].id, &n[1].text, &n[2].id, &n[2].text); err != nil {
		return now, false, err
	}
	if _, err := fmt.Sscanf(counter, "%x", &now.counter); err != nil {
		return now, false, err
	}
	if !was.known() {
		return now, true, nil
	}
	if now.counter < was.counter {
		return now, false, nil
	}
	if now.newest == was.newest {
		return now, true, nil
	}
	var args []any
	for _, row := range was.newest {
		args = append(args, row.id, row.id, row.text)
	}
	err = db.QueryRow(holdsQuery, args...).Scan(&follows)
	return now, follows, err
}

// lookAt is what is at path now, and whether that is another file than was, or none.
func lookAt(path string, was os.FileInfo) (now os.FileInfo, moved bool, err error) {
	now, err = identify(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil || os.SameFile(now, was) {
		return now, false, err
	}
	// Some network and removable disks give one file a new number at each look, which then says
	// nothing about the file.
	again, err := identify(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true, nil
	}
	return now, err == nil && os.SameFile(now, again), err
}

// DatabaseReplaced reports that the database is not the one that was opened, so that writes and
// backups are refused until the Workspace is opened again.
func (s *Store) DatabaseReplaced() bool {
	if s.opened == nil {
		return false
	}
	_, moved, err := lookAt(s.opened.path, s.opened.file)
	return err == nil && moved || s.opened.overwritten.Load()
}

// refuseIfReplaced is ErrDatabaseReplaced when the database is not the one that was opened. The
// caller has the Workspace lock.
func (s *Store) refuseIfReplaced() error {
	o := s.opened
	if o == nil || s.db == nil {
		return nil
	}
	info, moved, err := lookAt(o.path, o.file)
	switch {
	case err != nil:
		return err
	case moved:
		return ErrDatabaseReplaced
	case !o.seen.known() || o.seen.stats(info):
		return nil
	}
	now, follows, err := stateOf(s.db, info, o.seen)
	if err != nil {
		return err
	}
	if follows && now.counter == o.seen.counter {
		// Its time changed and its count did not, so a connection goes on using the pages it has. A
		// new one reads the file.
		if now, follows, err = s.readAfresh(info); err != nil {
			return err
		}
	}
	o.overwritten.Store(!follows)
	if !follows {
		return ErrDatabaseReplaced
	}
	o.seen = now
	return nil
}

// readAfresh is stateOf from a new connection. No other connection keeps what it had read.
func (s *Store) readAfresh(info os.FileInfo) (now databaseState, follows bool, err error) {
	db, err := openWorkspaceDB(s.root, "&_pragma=query_only(1)")
	if err != nil {
		return now, false, err
	}
	now, follows, err = stateOf(db, info, s.opened.seen)
	if now.counter == s.opened.seen.counter {
		follows = follows && now.size == s.opened.seen.size && now.newest == s.opened.seen.newest
	}
	const defaultIdle = 2 // database/sql's own
	s.db.SetMaxIdleConns(0)
	s.db.SetMaxIdleConns(defaultIdle)
	return now, follows, errors.Join(err, db.Close())
}

// settleDatabase ends a write that gave err: it takes the database as it now is as the one to
// compare with, unless another came in its place meanwhile.
func (s *Store) settleDatabase(err error) error {
	o := s.opened
	if o == nil || s.db == nil || errors.Is(err, ErrDatabaseReplaced) {
		return err
	}
	info, moved, lookErr := lookAt(o.path, o.file)
	if moved {
		return ErrReplacedMeanwhile
	}
	if lookErr != nil {
		return err // the next write says what is wrong
	}
	// Read each time: two changes can be so close that the file has the same time after both.
	now, follows, stateErr := stateOf(s.db, info, o.seen)
	if stateErr != nil {
		return err
	}
	if !follows {
		o.overwritten.Store(true)
		return ErrReplacedMeanwhile
	}
	o.seen = now
	return err
}

// confirmDatabase is refuseIfReplaced for a caller that may not have the Workspace lock.
func (s *Store) confirmDatabase() error {
	if s.locked {
		return s.refuseIfReplaced()
	}
	return s.Exclusively(context.Background(), func(*Store) error { return nil })
}

// rememberDatabase notes which file is about to be opened as the database.
func (s *Store) rememberDatabase() (*openedDatabase, error) {
	path := filepath.Join(s.root, databaseName)
	file, err := identify(path)
	if err != nil {
		return nil, err
	}
	return &openedDatabase{path: path, file: file}, nil
}
