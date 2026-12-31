package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"

	"modernc.org/sqlite"
)

// A database can be overwritten after a save was committed and before the look that ends the
// write. So each connection of an open Workspace notes, as soon as it has committed, what it left.

// It also looks just before a transaction is committed: SQLite would write the pages it changed into
// a copy that came meanwhile, and files are renamed while some transactions are open.

// Of what database/sql can do, only Exec and a transaction's Commit are noted. A write by a prepared
// statement's Exec, or by a query with RETURNING, outside a transaction would not be: nothing in
// Rolecall makes one.

// openNoticed opens the database at address with connections that tell o of each commit.
func openNoticed(address string, o *openedDatabase) (*sql.DB, error) {
	connector, err := sqlite.NewConnector(address)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(noticedConnector{connector, o}), nil
}

type noticedConnector struct {
	driver.Connector
	o *openedDatabase
}

func (n noticedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	opened, err := n.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	conn := &noticedConn{sqliteConn: opened.(sqliteConn), o: n.o}
	conn.RegisterCommitHook(func() int32 {
		conn.wrote = true
		return 0
	})
	return conn, nil
}

// sqliteConn is all that database/sql and this package use of a connection of the driver.
type sqliteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
	sqlite.HookRegisterer
	NewBackup(address string) (*sqlite.Backup, error)
}

type noticedConn struct {
	sqliteConn
	o *openedDatabase
	// wrote is set by SQLite as it commits a write.
	wrote bool
}

func (c *noticedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.wrote = false
	result, err := c.sqliteConn.ExecContext(ctx, query, args)
	if done := c.done(err); err == nil || done != nil {
		return result, done
	}
	return c.lastResult()
}

// lastResult is the result of a statement that gave an error and none, though its change was made.
func (c *noticedConn) lastResult() (driver.Result, error) {
	row, err := c.row("SELECT last_insert_rowid(),changes()")
	if err != nil {
		return nil, err
	}
	var r madeResult
	r.id, _ = row[0].(int64)
	r.rows, _ = row[1].(int64)
	return r, nil
}

type madeResult struct{ id, rows int64 }

func (r madeResult) LastInsertId() (int64, error) { return r.id, nil }
func (r madeResult) RowsAffected() (int64, error) { return r.rows, nil }

func (c *noticedConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.sqliteConn.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return noticedTx{tx, c}, nil
}

type noticedTx struct {
	driver.Tx
	c *noticedConn
}

// commitTx commits tx. wrote tells whether it had anything to write.
var commitTx = func(tx driver.Tx, wrote func() bool) error { return tx.Commit() }

// SetCommitForTest stands in for a disk that fails as a transaction is committed, and returns what
// ends that. Production binaries never call it, and only a sequential test may.
func SetCommitForTest(commit func(tx driver.Tx, wrote func() bool) error) (restore func()) {
	was := commitTx
	commitTx = commit
	return func() { commitTx = was }
}

func (t noticedTx) Commit() error {
	if err := t.c.o.replacedInTransaction(); err != nil {
		return errors.Join(err, t.Rollback())
	}
	t.c.wrote = false
	return t.c.done(commitTx(t.Tx, func() bool { return t.c.wrote }))
}

// done notes the database once a statement or transaction that gave err has written to it. It
// returns err, or nil for one that SQLite reports after the change was made.
func (c *noticedConn) done(err error) error {
	if !c.wrote {
		return err
	}
	c.wrote = false
	// First, so that a copy that comes before the marks are read has another time.
	info, readErr := os.Lstat(c.o.path)
	var left databaseState
	if readErr == nil {
		left.size, left.modified = info.Size(), info.ModTime().UnixNano()
		left.databaseMarks, readErr = c.marks()
	}
	if err != nil && (readErr != nil || !c.o.made().madeBy(left)) {
		return err
	}
	c.o.committed(left, readErr == nil, err)
	return nil
}

func (c *noticedConn) marks() (m databaseMarks, err error) {
	values, err := c.row(marksQuery)
	if err != nil {
		return m, err
	}
	var columns [marksColumns]string
	for i, value := range values {
		columns[i], _ = value.(string)
	}
	return readMarks(columns)
}

// row is the first row of query.
func (c *noticedConn) row(query string) ([]driver.Value, error) {
	rows, err := c.QueryContext(context.Background(), query, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	values := make([]driver.Value, len(rows.Columns()))
	return values, rows.Next(values)
}

// writeSoFar is what a write has committed so far.
type writeSoFar struct {
	// comparing is false while the Workspace is opened: an upgrade can change anything, and a
	// database of an older version cannot be read yet.
	comparing bool
	// left is the database as the last commit that could be read left it. Before any, it is as the
	// write began.
	left databaseState
	any  bool
	// lost is set once a commit did not follow from left: another copy came before it.
	lost bool
}

// madeBy reports that the database, now as left, has a change since the last commit noted. SQLite
// ends a commit by emptying its journal and flushing that. When the flush fails it reports an error, but
// the change is there, and stays unless a power cut brings the journal back. After any other error it
// has undone the change, and the count with it.
func (w writeSoFar) madeBy(left databaseState) bool {
	return w.comparing && w.left.known() && !left.log && left.counter > w.left.counter && left.canFollow(w.left.databaseMarks)
}

// compareWith begins a write to the database that is as seen.
func (o *openedDatabase) compareWith(seen databaseState) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.commits = writeSoFar{comparing: true, left: seen}
}

// replacedInTransaction is ErrReplacedMeanwhile when another copy was written over the database since
// the last commit, or since the write began. Nothing of the open transaction is in the file yet.
func (o *openedDatabase) replacedInTransaction() error {
	was := o.made()
	if !was.comparing || !was.left.known() {
		return nil
	}
	info, err := os.Lstat(o.path)
	if err != nil || was.left.stats(info) {
		return nil // the look that ends the write says what is wrong
	}
	// Not waited for: a transaction too large for SQLite's memory locks the file to write to it.
	now, follows, err := readAfresh(o.path, info, was.left, "&_pragma=busy_timeout(0)")
	if err != nil && !notOurs(err) {
		return nil
	}
	if err != nil || !follows {
		o.overwritten.Store(true)
		return ErrReplacedMeanwhile
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.commits.left = now
	return nil
}

// committed notes what a commit left, if that could be read, and the error of its last flush.
func (o *openedDatabase) committed(left databaseState, read bool, unflushed error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.unflushed = unflushed
	c := &o.commits
	c.any = true
	switch {
	case !c.comparing:
		c.left = left
		if !read {
			c.left = databaseState{}
		}
	case !read || c.lost: // the look that ends the write says more
	case left.canFollow(c.left.databaseMarks):
		c.left = left
	default:
		c.lost = true
	}
}

// keptAnyway notes a commit that gave err and is found to have been made.
func (o *openedDatabase) keptAnyway(err error) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.unflushed, o.commits.any = err, true
}

// notFlushed says that the last commit was made and not confirmed, or is nil.
func (o *openedDatabase) notFlushed() error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.unflushed == nil {
		return nil
	}
	return &UnfinishedError{Detail: "the change was saved, but the disk did not confirm it, so a power cut may undo it", Cause: o.unflushed}
}

func (o *openedDatabase) made() writeSoFar {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.commits
}
