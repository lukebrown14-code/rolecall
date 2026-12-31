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

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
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
	// commits is what the write under way has committed (database_commit.go).
	mu      sync.Mutex
	commits writeSoFar
	// unflushed is why the disk did not confirm the last commit, or nil. A later commit flushes the
	// same journal.
	unflushed error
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

// growing are the tables whose rows are never changed or removed, each with all that a row holds.
// This is read at each save, so a large deleted file is known by its size and not by what is stored
// after it.
// The settings history is one JSON array that only grows, and can be long. So it is not parsed:
// any later one begins with it, but for its last bracket.
var growing = [...]string{
	"(SELECT rowid AS id, concat_ws(' ',application_id,seq,status,at) AS text FROM status_history)",
	"(SELECT id, concat_ws(' ',record,actor,application,reason,source,created,content) AS text FROM profile_versions)",
	"(SELECT id, concat_ws(' ',application_id,name,actor,reason,recorded,hex(digest)) AS text FROM document_versions WHERE pending=0)",
	"(SELECT rowid AS id, concat_ws(' ',event_id,revision,kind,title,at,place,contacts,notes,deadline,outcome,next_step) AS text FROM application_event_revisions)",
	"(SELECT id, concat_ws(' ',event_id,event_revision,saved_at,practice,employer_questions) AS text FROM interview_preparation)",
	"(SELECT id, concat_ws(' ',kind,name,length(snapshot),iif(length(snapshot)<65536,concat_ws(' ',snapshot,actor,deleted_at),'')) AS text FROM deleted_items)",
	"(SELECT 1 AS id, value AS text FROM preferences WHERE name='" + settingsHistoryKey + "')",
}

const settingsRow = len(growing) - 1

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
	for i, rows := range growing {
		for _, column := range []string{"id", "text"} {
			marks += fmt.Sprintf(",coalesce((SELECT CAST(%s AS TEXT) FROM %s ORDER BY id DESC LIMIT 1),'')", column, rows)
		}
		if i == settingsRow {
			continue // canFollow compares it all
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
	if !now.canFollow(was.databaseMarks) {
		return now, false, nil
	}
	if now.newest == was.newest {
		return now, true, nil
	}
	var args []any
	for _, row := range was.newest[:settingsRow] {
		args = append(args, row.id, row.id, row.text)
	}
	err = db.QueryRow(holdsQuery, args...).Scan(&follows)
	return now, follows, err
}

// canFollow is false when was cannot have become now, by what the two hold: the count went back, or
// stood still while something changed, or the newest rows are older ones.
func (now databaseMarks) canFollow(was databaseMarks) bool {
	if now.counter == was.counter && !now.log && !was.log {
		return now == was
	}
	if now.counter < was.counter || !revisedFrom(was.applications, now.applications) {
		return false
	}
	for i, had := range was.newest {
		has := now.newest[i]
		if i == settingsRow {
			if !strings.HasPrefix(has.text, strings.TrimSuffix(had.text, "]")) {
				return false
			}
		} else if has != had && number(has.id) <= number(had.id) {
			return false
		}
	}
	return true
}

// number is a whole number that SQLite wrote, or 0 for none.
func number(text string) int {
	n, _ := strconv.Atoi(text)
	return n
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
		first, _, _ := strings.Cut(rest, " ")
		return number(first)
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
// caller has the Workspace lock. What it saw is what the write's commits are compared with: another
// Rolecall may have saved since this one last looked.
func (s *Store) refuseIfReplaced() error {
	o := s.opened
	if o == nil || s.db == nil {
		return nil
	}
	if err := s.look(o); err != nil {
		return err
	}
	if o.seen.known() {
		o.compareWith(o.seen)
	}
	return nil
}

// look is refuseIfReplaced's look at o, and takes what it sees as seen.
func (s *Store) look(o *openedDatabase) error {
	info, moved, err := lookAt(o.path, o.file)
	switch {
	case err != nil:
		return err
	case moved:
		return ErrDatabaseReplaced
	case !o.seen.known():
		return nil
	}
	if still, err := s.still(info, o.seen); err != nil {
		return o.unread(err)
	} else if still {
		o.overwritten.Store(false) // the right one can be put back
		return nil
	}
	now, follows, err := stateOf(s.db, info, o.seen)
	if err != nil {
		return o.unread(err)
	}
	if follows && now.counter == o.seen.counter && !now.log {
		// Its time changed and its count did not, so a connection goes on using the pages it has. A
		// new one reads the file.
		if now, follows, err = s.readAfresh(info, o.seen); err != nil {
			return o.unread(err)
		}
	}
	o.overwritten.Store(!follows)
	if !follows {
		return ErrDatabaseReplaced
	}
	o.seen = now
	return nil
}

// unread is ErrDatabaseReplaced when err, from reading the database, is what one that this Rolecall
// never opened would give, and else err: opening read all that a look reads.
func (o *openedDatabase) unread(err error) error {
	if !o.overwritten.Load() && !notOurs(err) {
		return err
	}
	o.overwritten.Store(true)
	return ErrDatabaseReplaced
}

// notOurs reports an error of a file that is no Workspace of this version: a table or column is
// missing, or it is cut short or no database at all. A disk that fails or a lock is not one.
func notOurs(err error) bool {
	code, kind := sqliteCode(err)
	return kind == sqlite3.SQLITE_ERROR || kind == sqlite3.SQLITE_CORRUPT || kind == sqlite3.SQLITE_NOTADB ||
		code == sqlite3.SQLITE_IOERR_SHORT_READ || errors.Is(err, sql.ErrNoRows) // an empty file has no first page
}

// sqliteCode is SQLite's code for err and the kind that it is of, or 0: https://www.sqlite.org/rescode.html.
func sqliteCode(err error) (code, kind int) {
	var refused *sqlite.Error
	if errors.As(err, &refused) {
		code = refused.Code()
	}
	const primary = 0xff
	return code, code & primary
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
	now, follows, err = readAfresh(s.opened.path, info, was, "")
	const defaultIdle = 2 // database/sql's own
	s.db.SetMaxIdleConns(0)
	s.db.SetMaxIdleConns(defaultIdle)
	return now, follows, err
}

// readAfresh is stateOf the database at path from a new connection with options.
func readAfresh(path string, info os.FileInfo, was databaseState, options string) (now databaseState, follows bool, err error) {
	db, err := openWorkspaceDB(filepath.Dir(path), "&_pragma=query_only(1)"+options)
	if err != nil {
		return now, false, err
	}
	now, follows, err = stateOf(db, info, was)
	if now.counter == was.counter {
		follows = follows && now.size == was.size
	}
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
	made := o.made()
	if err == nil && made.any && made.comparing { // an open does not fail for it
		err = o.notFlushed()
	}
	was := made.left
	if !was.known() {
		was = o.seen
	}
	replaced := func() error {
		o.overwritten.Store(true)
		o.seen = was // and not what was there before this write, which the copy may have
		return ErrReplacedMeanwhile
	}
	if made.lost {
		return replaced()
	}
	// The change was saved, so what cannot be read as a Workspace now is not where it was saved. After
	// a lock, a full disk or one that fails to read, the next write looks.
	unread := func(stateErr error) error {
		if made.comparing && made.any && notOurs(stateErr) {
			return replaced()
		}
		o.seen = was
		return err
	}
	if still, stateErr := s.still(info, was); stateErr != nil {
		return unread(stateErr)
	} else if still {
		o.seen = was
		return err
	}
	now, follows, stateErr := stateOf(s.db, info, was)
	if stateErr == nil && follows && now.counter == was.counter && !now.log && was.known() && !was.stats(info) {
		now, follows, stateErr = s.readAfresh(info, was)
	}
	if stateErr != nil {
		return unread(stateErr)
	}
	if !follows {
		return replaced()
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
