package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	// wrote is the database as the last commit since seen left it, or not known (database_commit.go).
	mu    sync.Mutex
	wrote databaseState
}

// databaseState tells a database that others have only added to from another copy of it.
type databaseState struct {
	size, modified int64
	databaseMarks
}

// databaseMarks are what is read from the database itself. An older copy, or one that another
// computer changed, differs in them, but for what docs/reference/SCHEMA.md lists.
type databaseMarks struct {
	// counter is SQLite's count of the changes to the file, which each one moves on. log is true
	// for a database that another program left with a write-ahead log, where it can stand still.
	counter int64
	log     bool
	// newest are the last rows of the tables that only ever grow.
	newest [len(growing)]newestRow
	// applications has a line for each Application: its id, its revision and its next step.
	applications string
}

type newestRow struct{ id, text string }

func (d databaseState) known() bool { return d.size > 0 }

func (d databaseState) stats(info os.FileInfo) bool {
	return d.size == info.Size() && d.modified == info.ModTime().UnixNano()
}

// growing are the tables whose rows are never changed or removed, each with what sets a row apart.
// The settings history is one JSON array that only grows, and can be long. So it is not parsed:
// its text ends with when the last version was made, which any later one holds too.
var growing = [...]string{
	"(SELECT rowid AS id, application_id||' '||seq||' '||status||' '||at AS text FROM status_history)",
	"(SELECT id, record||' '||actor||' '||created||' '||coalesce(length(content),-1) AS text FROM profile_versions)",
	"(SELECT id, application_id||' '||name||' '||recorded||' '||hex(digest) AS text FROM document_versions WHERE pending=0)",
	"(SELECT rowid AS id, event_id||' '||revision||' '||at||' '||outcome||' '||next_step AS text FROM application_event_revisions)",
	"(SELECT id, event_id||' '||saved_at AS text FROM interview_preparation)",
	"(SELECT id, kind||' '||name||' '||deleted_at AS text FROM deleted_items)",
	settingsHistoryRow,
}

const (
	settingsHistoryRow  = "(SELECT 1 AS id, rtrim(substr(value,-29),']') AS text FROM preferences WHERE name='" + settingsHistoryKey + "')"
	settingsHistoryHeld = "(?='' OR EXISTS(SELECT 1 FROM preferences WHERE name='" + settingsHistoryKey + "' AND CAST(? AS INTEGER)=1 AND instr(value,?)>0))"
)

// The change counter is the four bytes at offset 24 of the file, and the byte at 18 says whether it
// has a write-ahead log: https://www.sqlite.org/fileformat.html. Both are read through SQLite, as
// closing any other handle on the file would drop the locks of this program's own connections. A
// connection compares its copy of them with the file each time it begins to read.
const countQuery = "SELECT hex(substr(data,19,10)) FROM sqlite_dbpage WHERE pgno=1"

const logged = 2 // the byte at 18 with a write-ahead log

// marksQuery gives the text columns that readMarks takes, and holdsQuery whether the rows it is
// given are all there.
var marksQuery, holdsQuery = func() (marks, holds string) {
	marks = "SELECT (" + countQuery + "),(SELECT coalesce(group_concat(id||' '||revision||' '||json_array(next_at,next_what),char(10)),'') FROM applications)"
	var each []string
	for _, rows := range growing {
		for _, column := range []string{"id", "text"} {
			marks += fmt.Sprintf(",coalesce((SELECT CAST(%s AS TEXT) FROM %s ORDER BY id DESC LIMIT 1),'')", column, rows)
		}
		if rows == settingsHistoryRow {
			each = append(each, settingsHistoryHeld)
			continue
		}
		each = append(each, fmt.Sprintf("(?='' OR EXISTS(SELECT 1 FROM %s WHERE id=CAST(? AS INTEGER) AND text=?))", rows))
	}
	return marks, "SELECT " + strings.Join(each, " AND ")
}()

const marksColumns = 2 + 2*len(growing)

func readMarks(columns [marksColumns]string) (m databaseMarks, err error) {
	m.counter, m.log, err = readCount(columns[0])
	m.applications = columns[1]
	for i := range m.newest {
		m.newest[i] = newestRow{columns[2+2*i], columns[3+2*i]}
	}
	return m, err
}

func readCount(header string) (counter int64, log bool, err error) {
	var version, rest int64
	_, err = fmt.Sscanf(header, "%2x%10x%8x", &version, &rest, &counter)
	return counter, version == logged, err
}

// stateOf is the database as db reads it, with info for its size and time. follows is false when
// was cannot have become it: its count went back, or something that it had is gone.
func stateOf(db *sql.DB, info os.FileInfo, was databaseState) (now databaseState, follows bool, err error) {
	now.size, now.modified = info.Size(), info.ModTime().UnixNano()
	var columns [marksColumns]string
	to := make([]any, len(columns))
	for i := range columns {
		to[i] = &columns[i]
	}
	if err = db.QueryRow(marksQuery).Scan(to...); err != nil {
		return now, false, err
	}
	if now.databaseMarks, err = readMarks(columns); err != nil {
		return now, false, err
	}
	if !was.known() {
		return now, true, nil
	}
	if now.counter < was.counter || !revisedFrom(was.applications, now.applications) {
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

// revisedFrom reports that each Application that was and now both have is as it was or has a later
// revision. One that is gone says nothing: an older copy without it lacks its Status entries too.
func revisedFrom(was, now string) bool {
	if was == now || was == "" {
		return true
	}
	lines := map[string]string{}
	for line := range strings.SplitSeq(now, "\n") {
		id, rest, _ := strings.Cut(line, " ")
		lines[id] = rest
	}
	revision := func(rest string) int {
		number, _, _ := strings.Cut(rest, " ")
		n, _ := strconv.Atoi(number) // SQLite wrote it
		return n
	}
	for line := range strings.SplitSeq(was, "\n") {
		id, rest, _ := strings.Cut(line, " ")
		if is, ok := lines[id]; ok && is != rest && revision(is) <= revision(rest) {
			return false
		}
	}
	return true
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
	case !o.seen.known():
		return nil
	}
	o.committed(databaseState{})
	if still, err := s.still(info, o.seen); err != nil || still {
		if still {
			o.overwritten.Store(false) // the right one can be put back
		}
		return err
	}
	now, follows, err := stateOf(s.db, info, o.seen)
	if err != nil {
		return err
	}
	if follows && now.counter == o.seen.counter && !now.log {
		// Its time changed and its count did not, so a connection goes on using the pages it has. A
		// new one reads the file.
		if now, follows, err = s.readAfresh(info, o.seen); err != nil {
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

// still reports that the database is as it was, by its size, its time and its change counter. A copy
// can bring its size and time with it, but an older one not its count.
func (s *Store) still(info os.FileInfo, was databaseState) (bool, error) {
	if !was.stats(info) {
		return false, nil
	}
	var header string
	if err := s.db.QueryRow(countQuery).Scan(&header); err != nil {
		return false, err
	}
	counter, _, err := readCount(header)
	return counter == was.counter, err
}

// readAfresh is stateOf from a new connection. No other connection keeps what it had read.
func (s *Store) readAfresh(info os.FileInfo, was databaseState) (now databaseState, follows bool, err error) {
	db, err := openWorkspaceDB(s.root, "&_pragma=query_only(1)")
	if err != nil {
		return now, false, err
	}
	now, follows, err = stateOf(db, info, was)
	if now.counter == was.counter {
		follows = follows && now.size == was.size && now.newest == was.newest && now.applications == was.applications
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
	// What the last commit left is what must be there still.
	was := o.committed(databaseState{})
	if !was.known() {
		was = o.seen
	}
	if still, stateErr := s.still(info, was); stateErr != nil {
		return err
	} else if still {
		o.seen = was
		return err
	}
	now, follows, stateErr := stateOf(s.db, info, was)
	if stateErr == nil && follows && now.counter == was.counter && !now.log && was.known() && !was.stats(info) {
		now, follows, stateErr = s.readAfresh(info, was)
	}
	if stateErr != nil {
		return err
	}
	if !follows {
		o.overwritten.Store(true)
		o.seen = was // and not what was there before this write, which the copy may have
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
