//go:build !linux && !darwin

package screens_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func awaitWriter(t *testing.T, s *store.Store) {
	t.Helper()
	awaitLockWaiters(t, s.Root(), 2)
}

// awaitLockWaiters cannot see open files here, so a test that needs it is skipped.
func awaitLockWaiters(t *testing.T, _ string, _ int) {
	t.Helper()
	t.Skip("cannot see which files are open on this system")
}
