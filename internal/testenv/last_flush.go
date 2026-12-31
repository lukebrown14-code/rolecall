package testenv

import (
	"database/sql/driver"
	"syscall"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// LastFlushFails is a disk on which the last flush of every commit fails, until mend: SQLite then
// gives an error for a change that is in the database. t must not be a parallel test.
func LastFlushFails(t *testing.T) (mend func()) {
	t.Helper()
	mend = store.SetCommitForTest(func(tx driver.Tx, wrote func() bool) error {
		if err := tx.Commit(); err != nil || !wrote() {
			return err
		}
		return syscall.EIO
	})
	t.Cleanup(mend)
	return mend
}
