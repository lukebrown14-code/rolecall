package screens_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// Another writer's change lands after the request has read the settings and while it waits
// to write: Undo must bring back what was there, theirs included.
func TestUndoKeepsAChangeMadeWhileTheRequestWaited(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
	for name, c := range map[string]struct {
		first, theirs func(*store.Store) error
		path          string
		form          url.Values
	}{
		"place added": {area(store.RemoteNo, "Sydney", "Perth"), func(s *store.Store) error { return s.SetPreferredPlace("Perth") },
			"/settings/preference", url.Values{"key": {"places"}, "add": {"Hobart"}}},
		"Track removed": {tracks("SWE", "Platform", "Data"), pause("Data", true),
			"/settings/track/remove", url.Values{"name": {"Data"}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := startMachineSettings(t)
			other := another(t, s.root)
			must(t, c.first(other))
			req := s.request(c.path, c.form)
			answer := make(chan string, 1)
			must(t, other.Exclusively(context.Background(), func(held *store.Store) error {
				go func() { answer <- s.do(req) }()
				awaitWriter(t, s.store)
				return c.theirs(held)
			}))
			out := <-answer
			says(t, s.undo(out), "Undone ·")
			wantSettings(t, allSettings(t, other), alone(t, c.first, c.theirs))
		})
	}
}
