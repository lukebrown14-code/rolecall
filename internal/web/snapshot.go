package web

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// defaultFollowUpDays applies when the server is given none, as in the TUI.
const defaultFollowUpDays = 14

// snapshot holds the last Scan, so the fragments of one change do not each read the
// Workspace again. The watcher drops it before it tells any page of a change, and a page
// load reads afresh, so a change the watcher missed is one reload away.
type snapshot struct {
	stale atomic.Uint64 // counts the drops

	mu     sync.Mutex // held while reading, so requests that arrive together read once
	apps   []store.Application
	readAt uint64 // stale as it was when apps was read
	held   bool
}

// drop makes the next read Scan again.
func (s *snapshot) drop() { s.stale.Add(1) }

// applications is every Application, from the last Scan when nothing has changed since and
// fresh is false. The slice is shared: a caller must not change it. Nothing is kept while
// there is no watcher to say when it went stale.
func (a *app) applications(fresh bool) ([]store.Application, error) {
	s := &a.snapshot
	s.mu.Lock()
	defer s.mu.Unlock()
	drops := s.stale.Load()
	if !fresh && s.held && s.readAt == drops && a.hub != nil && a.hub.watching {
		return s.apps, nil
	}
	apps, err := a.workspace.Scan()
	if err != nil {
		return nil, err
	}
	for i := range apps {
		if !store.MetaInJobs(a.workspace.Root(), apps[i].Folder) {
			// A meta.yml linked from elsewhere is not shown: the row says only where it is.
			apps[i] = store.Application{Folder: apps[i].Folder, Schema: 1, Status: store.StatusLead, Malformed: &store.ParseError{
				Path: filepath.Join(apps[i].Folder, "meta.yml"), Reason: errors.New("a link that leads outside jobs/"),
			}}
		}
	}
	s.apps, s.readAt, s.held = apps, drops, true
	return apps, nil
}

// workspaceFacts is what the screens read from workspace.json besides the Search rules.
type workspaceFacts struct {
	tracks []string
	payFX  map[string]float64
}

// env is what internal/app's list rules read besides the Applications, and what else
// workspace.json says. One that cannot be read gives no rules and no Tracks, as in the
// TUI.
func (a *app) env() (core.Env, workspaceFacts) {
	settings, err := a.workspace.Settings()
	if err != nil {
		settings = store.WorkspaceSettings{}
	}
	env := core.Env{Root: a.workspace.Root(), Rules: settings.Rules, Now: a.now(), FollowUpDays: defaultFollowUpDays}
	if a.followUpDays != nil {
		env.FollowUpDays = a.followUpDays()
	}
	return env, workspaceFacts{tracks: settings.Tracks, payFX: settings.PayFX}
}

func (a *app) now() time.Time {
	if a.clock != nil {
		return a.clock()
	}
	return time.Now()
}
