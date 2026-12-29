package screens

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// Live refresh (ADR-0012): one Watcher per server, fanned out over Server-Sent Events to
// every open page. The Desktop app holds no state of its own, so a page keeps up by
// re-fetching what it shows; this file tells it when.
//
// The wire protocol is two named events, both carrying Application ids only (paths
// relative to jobs/, never file contents):
//
//	event: changed          data: {"applications":["SWE/fern","SWE/orbit"]}
//	event: refresh          data: {}
//
// A screen opts an element in by adding one attribute and one trigger, and live-refresh.js
// (static/live-refresh.js) turns the two events into htmx.trigger calls:
//
//	hx-trigger="rolecall:refresh" data-rolecall-app="SWE/fern"   this Application
//	hx-trigger="rolecall:refresh" data-rolecall-apps             any Application
//
// A `refresh` reaches every opted-in element; a `changed` reaches the elements whose
// Application is named and the `data-rolecall-apps` ones. The server sends `refresh` to a
// page that fell behind, so it never silently misses a change.
//
// Every page carries the hub's version from before it was read (versionHeader), and every
// event carries the version it brings a page to. A page connects with the last one it has.
// If nothing has changed since, it is not told to fetch again what it already shows.
// Otherwise, or when it names no version, the server sends `refresh`.

// The events the stream names, and the empty payload a full refresh carries.
const (
	changedEvent = "changed"
	refreshEvent = "refresh"
	// remindersEvent re-fetches the masthead's reminders alone.
	remindersEvent = "reminders"
	// sinceParam is the version a page connects with.
	sinceParam  = "since"
	refreshData = "{}"

	// archiveDir is the track folder the Watcher never reports; a change there is no
	// Application's.
	archiveDir = "_archive"
	// applicationDepth is the number of path segments below jobs/ that name an
	// Application: jobs/<track>/<application>.
	applicationDepth = 2
)

// Timings of live refresh. keepAliveInterval is shorter than streamWriteTimeout, so an
// idle stream's keep-alive write always lands inside the deadline it set for itself.
const (
	watchWindow        = 200 * time.Millisecond
	keepAliveInterval  = 15 * time.Second
	streamWriteTimeout = 30 * time.Second
	// clientBuffer is how many events a page may fall behind by before the hub collapses
	// its backlog into one refresh, so a slow or dead page never blocks the watcher, the
	// hub or the other pages.
	clientBuffer = 16
)

// event is one Server-Sent Event: its name and its one-line JSON data.
type event struct {
	name string
	data string
	// version is the hub's version once a page has this event; the hub sets it.
	version string
}

// fullRefresh tells every page to re-fetch everything.
var fullRefresh = event{name: refreshEvent, data: refreshData}

// changed tells a page which Applications a watcher batch touched.
func changed(ids []string) event {
	payload, err := json.Marshal(struct {
		Applications []string `json:"applications"`
	}{ids})
	if err != nil {
		// Marshalling a slice of strings cannot fail; refresh rather than guess.
		return fullRefresh
	}
	return event{name: changedEvent, data: string(payload)}
}

// applicationIDs turns the folders a watcher batch reports into Application ids, paths
// relative to jobs/. A path at or below an Application names it directly (a document
// write already arrives as its Application's folder); a path above one names no single
// Application, so the caller refreshes everything instead. A path outside jobs/ is
// dropped, and full reports that a full refresh is needed.
func applicationIDs(jobs string, folders []string) (ids []string, full bool) {
	seen := map[string]bool{}
	for _, folder := range folders {
		rel, err := filepath.Rel(jobs, folder)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if parts[0] == archiveDir {
			continue
		}
		if len(parts) < applicationDepth {
			// A Track folder, or a loose file in jobs/: no page can tell which rows it
			// holds, so refresh everything.
			return nil, true
		}
		id := filepath.Join(parts[0], parts[1])
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, false
}

// hub is the one reader of the Watcher's batches, fanning them out to every open /events
// stream. Each page has a buffered channel; when it is full the hub collapses that page's
// backlog into a single refresh, so a slow or dead page never blocks the watcher, the hub
// or the other pages.
type hub struct {
	// watching is whether a Watcher reports changes, so what was read stays good until
	// it says otherwise.
	watching bool

	mu        sync.Mutex
	before    func()         // runs before pages are told of a full refresh (onChange)
	onFolders func([]string) // runs before pages are told of specific changed folders
	pages     map[chan event]struct{}
	done      chan struct{}
	stopped   bool
	fanning   sync.WaitGroup // the fanOut goroutine, which writes to the Workspace
	// run tells this hub's versions from another's: the page of a Workspace that was
	// switched away from is behind, whatever its count.
	run     string
	changes uint64 // counts what may have changed what a page shows
}

// versionHeader is how render learns the version a page was read at. The router sets it
// before the handler reads anything, so a change during the read leaves the page behind.
const versionHeader = "Rolecall-Version"

// version names what a page read from now on shows.
func (h *hub) version() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.versionLocked()
}

func (h *hub) versionLocked() string { return h.run + "-" + strconv.FormatUint(h.changes, 10) }

// touch notes a change that no event tells pages of, so one that reconnects refreshes.
func (h *hub) touch() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changes++
}

// newHub starts the fan-out over w, which may be nil when the Watcher could not start: a
// hub with no watcher still serves reconnects and Rescan.
func newHub(w *watch.Watcher, workspace *store.Store) *hub {
	h := &hub{pages: map[chan event]struct{}{}, done: make(chan struct{}), watching: w != nil, run: rand.Text()}
	if w != nil {
		h.follow(w.Batches(), workspace)
	}
	return h
}

// follow runs fanOut until stop, which waits for it.
func (h *hub) follow(batches <-chan watch.Changed, workspace *store.Store) {
	h.fanning.Go(func() { h.fanOut(batches, workspace) })
}

// fanOut is the Watcher channel's single reader for the whole server: no page reads the
// watcher itself, so no page can steal another's batch.
func (h *hub) fanOut(batches <-chan watch.Changed, workspace *store.Store) {
	jobs := filepath.Join(workspace.Root(), "jobs")
	for {
		select {
		case <-h.done:
			return
		case batch, ok := <-batches:
			if !ok {
				return // the Watcher stopped; reconnects and Rescan still refresh pages
			}
			if workspace.HasDocumentHistory() {
				for _, folder := range batch.Folders {
					// Best effort. A later history request or write also captures external
					// edits. A folder that is gone was deleted, which is no failure.
					if err := workspace.CaptureDocuments(folder); err != nil && !errors.Is(err, os.ErrNotExist) {
						id, _ := filepath.Rel(jobs, folder)
						workspace.RecordActivity(store.Activity{Event: "background", Source: "document_capture",
							Application: filepath.ToSlash(id), Outcome: "failed", Error: err.Error()})
					}
				}
			}
			if ids, full := applicationIDs(jobs, batch.Folders); full {
				h.broadcast(fullRefresh)
			} else if len(ids) > 0 {
				folders := make([]string, len(ids))
				for i, id := range ids {
					folders[i] = filepath.Join(jobs, id)
				}
				h.broadcastFolders(changed(ids), folders)
			}
		}
	}
}

// subscribe opens the stream of a page that has the version since. It queues a refresh
// unless the page is known to be current; with no watcher that cannot be known. A current
// page still asks for its reminders, which no page is drawn with. The returned func closes
// the stream.
func (h *hub) subscribe(since string) (chan event, func()) {
	c := make(chan event, clientBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return c, func() {}
	}
	h.pages[c] = struct{}{}
	first := fullRefresh
	if h.watching && since == h.versionLocked() {
		first = event{name: remindersEvent, data: refreshData}
	}
	first.version = h.versionLocked()
	c <- first
	return c, func() { h.unsubscribe(c) }
}

func (h *hub) unsubscribe(c chan event) {
	h.mu.Lock()
	delete(h.pages, c)
	h.mu.Unlock()
}

// onChange sets what runs before any page is told that the Workspace changed, so what a
// page then asks for is read afresh.
func (h *hub) onChange(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before = f
}

// onFoldersChange sets what runs before any page is told that specific Application folders
// changed, so the snapshot can patch only those folders.
func (h *hub) onFoldersChange(f func([]string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onFolders = f
}

// broadcast hands one event to every page, collapsing any page that has fallen behind.
func (h *hub) broadcast(e event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.before != nil {
		h.before()
	}
	h.deliverLocked(e)
}

func (h *hub) broadcastFolders(e event, folders []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.onFolders != nil:
		h.onFolders(folders)
	case h.before != nil:
		h.before()
	}
	h.deliverLocked(e)
}

func (h *hub) deliverLocked(e event) {
	h.changes++
	e.version = h.versionLocked()
	for c := range h.pages {
		select {
		case c <- e:
		default:
			collapse(c, e.version)
		}
	}
}

// collapse replaces a page's whole backlog with one refresh: the page re-fetches
// everything rather than silently missing the changes it fell behind on.
func collapse(c chan event, version string) {
	refresh := fullRefresh
	refresh.version = version
	for {
		select {
		case <-c:
		default:
			select {
			case c <- refresh:
			default:
			}
			return
		}
	}
}

// stop ends live refresh: every stream's handler sees done and returns, so the server can
// shut down without waiting on them. It returns once no batch is still being recorded, so
// the caller can close the Workspace.
func (h *hub) stop() {
	h.mu.Lock()
	if !h.stopped {
		h.stopped = true
		close(h.done)
	}
	h.mu.Unlock() // a batch being recorded takes the lock to tell the pages
	h.fanning.Wait()
}

// events streams Workspace changes to one page (GET /events). Every write gets its own
// deadline, because the stream outlives the server's WriteTimeout; a keep-alive comment
// holds an idle stream open, and the stream ends when its page disconnects or the server
// stops.
func (a *app) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "rolecall cannot stream to this browser.", http.StatusInternalServerError)
		return
	}
	rc := http.NewResponseController(w)
	write := func(s string) error {
		// The server's WriteTimeout would cut a stream off after a minute; this deadline
		// is refreshed by every write, and dropped when the page goes.
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if _, err := io.WriteString(w, s); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := write(": connected\n\n"); err != nil {
		return
	}

	// A browser that reconnects by itself names the last event it had.
	since := r.Header.Get("Last-Event-ID")
	if since == "" {
		since = r.URL.Query().Get(sinceParam)
	}
	events, unsubscribe := a.hub.subscribe(since)
	defer unsubscribe()
	keepAlive := time.NewTicker(a.keepAlive)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.hub.done:
			return
		case e := <-events:
			if err := write("id: " + e.version + "\nevent: " + e.name + "\ndata: " + e.data + "\n\n"); err != nil {
				return
			}
		case <-keepAlive.C:
			if err := write(": keep-alive\n\n"); err != nil {
				return
			}
		}
	}
}

// rescan is the Refresh control on Profile and Reload files in Settings (POST /rescan). It tells every open
// page to refresh everything, and reloads the page that pressed it outright, so it works
// even when live refresh could not start.
func (a *app) rescan(w http.ResponseWriter, _ *http.Request) {
	a.hub.broadcast(fullRefresh)
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
}
