package screens

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// The run ends only once a Workspace that was switched away from has closed, and that is only
// once its saves have ended. In the bubble, Wait returns when Close can go no further. The
// folders are not imported, so nothing watches them.
func TestCloseWaitsForAWorkspaceSwitchedAwayFrom(t *testing.T) {
	folders := [2]string{t.TempDir(), t.TempDir()}
	synctest.Test(t, func(t *testing.T) {
		s := &Server{gate: &gate{}, cfg: config{startWatch: func(string, time.Duration) (*watch.Watcher, error) {
			return nil, errors.New("not in this test")
		}}}
		open := func(folder string) {
			ws, err := store.Open(folder)
			if err == nil {
				err = s.SwitchWorkspace(ws)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		open(folders[0])
		old := s.app
		old.saves.Add(1)
		open(folders[1])
		closed := make(chan struct{})
		go func() {
			s.Close()
			close(closed)
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close returned with a save to the previous Workspace in progress")
		default:
		}
		old.saves.Done()
		<-closed
	})
}

// Only a POST counts as a save, and not the one that switches.
func TestSaveInProgress(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/settings/track/add", true},
		{http.MethodPost, settingsWorkspaceSwitchPath, false},
		{http.MethodGet, "/leads", false},
	} {
		s := &Server{app: &app{base: "/RANDOM"}}
		var during bool
		s.active = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { during = s.saveInProgress() })
		s.serveActive(httptest.NewRecorder(), httptest.NewRequest(c.method, "/RANDOM"+c.path, nil))
		if during != c.want || s.saveInProgress() {
			t.Errorf("%s %s: in progress = %v, and after it %v; want %v, then false", c.method, c.path, during, s.saveInProgress(), c.want)
		}
	}
}
