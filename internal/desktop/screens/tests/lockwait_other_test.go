//go:build !linux && !darwin

package screens_test

import (
	"testing"
	"time"
)

// awaitLockWaiters cannot see open files here, so it gives the writers time to queue.
func awaitLockWaiters(t *testing.T, _ string, _ int) {
	t.Helper()
	time.Sleep(2 * time.Second)
}
