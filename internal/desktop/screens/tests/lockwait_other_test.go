//go:build !linux && !darwin

package screens_test

import "testing"

// awaitLockWaiters cannot see open files here, so a test that needs it is skipped.
func awaitLockWaiters(t *testing.T, _ string, _ int) {
	t.Helper()
	t.Skip("cannot see which files are open on this system")
}
