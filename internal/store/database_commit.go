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
	if err != nil {
		return // the look that ends the write says so
	}
	left := databaseState{size: info.Size(), modified: info.ModTime().UnixNano()}
	if left.databaseMarks, err = c.marks(); err != nil {
		left = databaseState{} // of an older version, which is upgraded next
	}
	c.o.committed(left)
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

// committed sets what the last commit left, and returns what the one before it did.
func (o *openedDatabase) committed(left databaseState) (was databaseState) {
	o.mu.Lock()
	defer o.mu.Unlock()
	was, o.wrote = o.wrote, left
	return was
}
