package screens_test

import (
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// awaitWriter returns once a write through s has begun, which a caller uses while another
// Store has the Workspace lock.
//
// It proves that the write is on its way to the lock and has not been made: it counts from
// just before the write asks for its turn until it ends, and it cannot end while the lock is
// held. It does not prove that the write has asked for the lock yet, which only the store's own
// tests can see. So a caller may rely on the write coming after the holder's, and not on how
// long it has waited.
func awaitWriter(t *testing.T, s *store.Store) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !s.Writing(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the write never asked for the Workspace lock")
		}
	}
}
