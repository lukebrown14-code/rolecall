package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"os"

	"modernc.org/sqlite"
)

// A database can be overwritten after a save was committed and before the look that ends the
// write. So each connection of an open Workspace notes, as soon as it has committed, what it left.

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
	c.done(err)
	return result, err
}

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

func (t noticedTx) Commit() error {
	t.c.wrote = false
	err := t.Tx.Commit()
	t.c.done(err)
	return err
}

// done notes the database once a statement or transaction that gave err has written to it.
func (c *noticedConn) done(err error) {
	if err != nil || !c.wrote {
		return
	}
	c.wrote = false
	// First, so that a copy that comes before the marks are read has another time.
	info, err := os.Lstat(c.o.path)
	var left databaseState
	if err == nil {
		left.size, left.modified = info.Size(), info.ModTime().UnixNano()
		left.databaseMarks, err = c.marks()
	}
	c.o.committed(left, err == nil)
}

func (c *noticedConn) marks() (m databaseMarks, err error) {
	rows, err := c.QueryContext(context.Background(), marksQuery, nil)
	if err != nil {
		return m, err
	}
	defer func() { _ = rows.Close() }()
	values := make([]driver.Value, marksColumns)
	if err := rows.Next(values); err != nil {
		return m, err
	}
	var columns [marksColumns]string
	for i, value := range values {
		columns[i], _ = value.(string)
	}
	return readMarks(columns)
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

// compareWith begins a write to the database that is as seen.
func (o *openedDatabase) compareWith(seen databaseState) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.commits = writeSoFar{comparing: true, left: seen}
}

// committed notes what a commit left, if that could be read.
func (o *openedDatabase) committed(left databaseState, read bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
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

func (o *openedDatabase) made() writeSoFar {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.commits
}
