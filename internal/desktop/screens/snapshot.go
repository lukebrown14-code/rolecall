package screens

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// maxIncrementalFolders is the largest dirty-folder batch patched in place before
// falling back to a single full Scan.
const maxIncrementalFolders = 32

// snapshot holds the last Scan, so the fragments of one change do not each read the
// Workspace again. The watcher drops it (or marks individual folders dirty) before it
// tells any page of a change, and a page load reads afresh, so a change the watcher
// missed is one reload away.
type snapshot struct {
	stale atomic.Uint64 // counts the drops
	reads atomic.Uint64 // counts the Scans, for tests

	mu       sync.Mutex // held while reading, so requests that arrive together read once
	apps     []store.Application
	readAt   uint64 // stale as it was when apps was read
	held     bool
	fullDrop bool
	dirty    map[string]struct{}

	settings     store.WorkspaceSettings
	settingsAt   uint64
	settingsHeld bool

	dueCount    int
	dueDay      string
	dueFollowUp int
	dueAt       uint64
	dueHeld     bool
}

// drop makes the next read Scan again.
func (s *snapshot) drop() {
	s.mu.Lock()
	s.fullDrop = true
	s.dirty = nil
	s.mu.Unlock()
	s.stale.Add(1)
}

// dropFolders marks specific Application folders as dirty so the next cached read can
// rescan only those folders instead of the entire Workspace.
func (s *snapshot) dropFolders(folders []string) {
	if len(folders) == 0 {
		return
	}
	s.mu.Lock()
	if !s.held || s.fullDrop || len(s.dirty)+len(folders) > maxIncrementalFolders {
		s.fullDrop = true
		s.dirty = nil
	} else {
		if s.dirty == nil {
			s.dirty = make(map[string]struct{}, len(folders))
		}
		for _, f := range folders {
			s.dirty[f] = struct{}{}
		}
	}
	s.mu.Unlock()
	s.stale.Add(1)
}

// dropSnapshot marks the Application id changed, or everything when id names none.
func (a *app) dropSnapshot(id string) {
	if folder := a.folderOf(id); folder != "" {
		a.snapshot.dropFolders([]string{folder})
		return
	}
	a.snapshot.drop()
}

func validateMetaInJobs(root string, app store.Application) store.Application {
	if !store.MetaInJobs(root, app.Folder) {
		// A meta.yml linked from elsewhere is not shown: the row says only where it is.
		return store.Application{Folder: app.Folder, Schema: 1, Status: store.StatusLead, Malformed: &store.ParseError{
			Path: filepath.Join(app.Folder, "meta.yml"), Reason: errors.New("a link that leads outside jobs/"),
		}}
	}
	return app
}

// applications is every Application, from the last Scan when nothing has changed since and
// fresh is false. The slice is shared: a caller must not change it. Nothing is kept while
// there is no watcher to say when it went stale.
func (a *app) applications(fresh bool) ([]store.Application, error) {
	s := &a.snapshot
	s.mu.Lock()
	defer s.mu.Unlock()
	drops := s.stale.Load()
	watching := a.hub != nil && a.hub.watching
	if !fresh && s.held && watching {
		if s.readAt == drops && !s.fullDrop && len(s.dirty) == 0 {
			return s.apps, nil
		}
		if !s.fullDrop && len(s.dirty) > 0 {
			if patched, ok, err := a.patchSnapshot(s.apps, s.dirty); err != nil {
				return nil, err
			} else if ok {
				s.apps, s.readAt, s.dirty = patched, drops, nil
				s.dueHeld = false
				return patched, nil
			}
		}
	}
	s.reads.Add(1)
	apps, err := a.workspace.Scan()
	if err != nil {
		return nil, err
	}
	root := a.workspace.Root()
	for i := range apps {
		apps[i] = validateMetaInJobs(root, apps[i])
	}
	s.apps, s.readAt, s.held, s.fullDrop, s.dirty = apps, drops, true, false, nil
	s.dueHeld = false
	return apps, nil
}

// patchSnapshot rescans only dirty Application folders and returns a new slice with those
// entries updated, inserted, or removed. ok is false if any dirty path is not a direct
// Application folder (requiring a full Scan).
func (a *app) patchSnapshot(prev []store.Application, dirty map[string]struct{}) ([]store.Application, bool, error) {
	root := a.workspace.Root()
	next := slices.Clone(prev)
	index := make(map[string]int, len(next))
	for i := range next {
		index[next[i].Folder] = i
	}
	inserted := false
	for folder := range dirty {
		if !a.isApplicationFolder(folder) {
			return nil, false, nil
		}
		scanned, err := a.workspace.ScanFolder(folder)
		if err != nil {
			return nil, false, err
		}
		if scanned == nil {
			if i, ok := index[folder]; ok {
				next[i].Folder = "" // mark removed
				delete(index, folder)
			}
			continue
		}
		updated := validateMetaInJobs(root, *scanned)
		if i, ok := index[folder]; ok {
			next[i] = updated
		} else {
			index[folder] = len(next)
			next = append(next, updated)
			inserted = true
		}
	}
	next = slices.DeleteFunc(next, func(app store.Application) bool { return app.Folder == "" })
	if inserted {
		slices.SortFunc(next, func(x, y store.Application) int { return strings.Compare(x.Folder, y.Folder) })
	}
	return next, true, nil
}

func (a *app) isApplicationFolder(folder string) bool {
	if a.jobsPrefix == "" {
		return false
	}
	rel, ok := strings.CutPrefix(folder, a.jobsPrefix)
	if !ok || rel == "" {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	return len(parts) == applicationDepth && parts[0] != store.ArchiveDir && parts[0] != "" && parts[1] != ""
}

// workspaceFacts is what the screens read from workspace.json besides the Search rules.
type workspaceFacts struct {
	tracks []string
	payFX  map[string]float64
}

func (a *app) cachedSettings() store.WorkspaceSettings {
	s := &a.snapshot
	watching := a.hub != nil && a.hub.watching
	drops := s.stale.Load() // before reading, so a change made meanwhile is not taken as read
	if watching {
		s.mu.Lock()
		if s.settingsHeld && s.settingsAt == drops {
			ws := s.settings
			s.mu.Unlock()
			return ws
		}
		s.mu.Unlock()
	}
	settings, err := a.workspace.Settings()
	if err != nil {
		settings = store.WorkspaceSettings{}
	}
	if watching {
		s.mu.Lock()
		s.settings = settings
		s.settingsAt = drops
		s.settingsHeld = true
		s.mu.Unlock()
	}
	return settings
}

// env is what internal/tracker's list rules read besides the Applications, and what else
// workspace.json says. One that cannot be read gives no rules and no Tracks.
func (a *app) env() (tracker.Env, workspaceFacts) {
	settings := a.cachedSettings()
	env := tracker.Env{Rules: settings.Rules, Now: a.clock(), FollowUpDays: a.followUpPeriod(), PreferredPlace: settings.PreferredPlace}
	return env, workspaceFacts{tracks: settings.Tracks, payFX: settings.PayFX}
}

// cachedDueToday computes the spine's due count, reusing the cached count when
// the snapshot, local calendar day, and follow-up period have not changed.
func (a *app) cachedDueToday() int {
	s := &a.snapshot
	drops := s.stale.Load() // before reading, as in cachedSettings
	apps, err := a.applications(false)
	if err != nil {
		return 0
	}
	now := a.clock()
	dayKey := now.Format(time.DateOnly)
	followUp := a.followUpPeriod()
	watching := a.hub != nil && a.hub.watching
	if watching {
		s.mu.Lock()
		if s.dueHeld && s.dueAt == drops && s.dueDay == dayKey && s.dueFollowUp == followUp {
			n := s.dueCount
			s.mu.Unlock()
			return n
		}
		s.mu.Unlock()
	}
	settings := a.cachedSettings()
	env := tracker.Env{Rules: settings.Rules, Now: now, FollowUpDays: followUp}
	n := a.today(apps, env).Due(now)
	if watching {
		s.mu.Lock()
		s.dueCount = n
		s.dueDay = dayKey
		s.dueFollowUp = followUp
		s.dueAt = drops
		s.dueHeld = true
		s.mu.Unlock()
	}
	return n
}

// leadCount is how many Leads are to be decided.
func (a *app) leadCount() int {
	apps, err := a.applications(false)
	if err != nil {
		return 0
	}
	n := 0
	for _, x := range apps {
		if x.Malformed == nil && x.Status == store.StatusLead {
			n++
		}
	}
	return n
}
