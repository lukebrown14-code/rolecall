//go:build linux || darwin

package screens_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Another writer chooses a preferred place after the request has read the settings and
// before it can write: Undo must leave their choice.
func TestUndoSearchAreaTakesTheOldValueUnderTheLock(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.SetSearchArea([]string{"Sydney", "Perth"}, store.RemoteNo))
	req := s.request("/settings/preference", url.Values{"key": {"places"}, "add": {"Hobart"}, "row": {"places"}})
	answer := make(chan string, 1)
	must(t, other.Exclusively(context.Background(), func(held *store.Store) error {
		go func() { answer <- s.do(req) }()
		awaitLockWaiters(t, s.root, 2)
		return held.SetPreferredPlace("Perth")
	}))
	says(t, s.undo(<-answer), "Undone ·")
	if ws := settingsOf(t, other); ws.PreferredPlace != "Perth" || len(ws.Places) != 2 {
		t.Errorf("preferred %q, places %q", ws.PreferredPlace, ws.Places)
	}
}
