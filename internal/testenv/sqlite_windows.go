package testenv

import (
	"context"
	"database/sql/driver"
	"strings"

	"modernc.org/sqlite"
)

// Rolecall keeps an open Workspace's journal and empties it. Windows does not let another
// connection delete that file, as SQLite does by default, so a test's own connection to the
// same database must empty it too.
func init() {
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
		if strings.Contains(dsn, "immutable=1") {
			return nil
		}
		// An error is one of a damaged or locked database, which is for the test to see.
		rows, err := conn.QueryContext(context.Background(), "PRAGMA journal_mode", nil)
		if err != nil {
			return nil
		}
		mode := make([]driver.Value, 1)
		err = rows.Next(mode)
		_ = rows.Close()
		if err == nil && mode[0] == "delete" {
			_, _ = conn.ExecContext(context.Background(), "PRAGMA journal_mode=TRUNCATE", nil)
		}
		return nil
	})
}
