package screens_test

import (
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// awaitWriter returns once a write through s has begun. While another Store has the Workspace
// lock, that write is waiting for it.
func awaitWriter(t *testing.T, s *store.Store) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !s.Writing(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the write never asked for the Workspace lock")
		}
	}
}
