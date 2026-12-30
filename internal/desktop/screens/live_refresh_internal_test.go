package screens

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

func TestApplicationIDs(t *testing.T) {
	jobs := filepath.Join("ws", "jobs")
	for _, tc := range []struct {
		name   string
		folder string
		want   []string
		full   bool
	}{
		{"an Application", filepath.Join(jobs, "SWE", "fern"), []string{"SWE/fern"}, false},
		{"below an Application", filepath.Join(jobs, "SWE", "fern", "out"), []string{"SWE/fern"}, false},
		{"a Track folder", filepath.Join(jobs, "SWE"), nil, true},
		{"a loose file in jobs", filepath.Join(jobs, "TRACKER.md"), nil, true},
		{"the archive", filepath.Join(jobs, "_archive", "old"), nil, false},
		{"outside jobs", filepath.Join("ws", "profile"), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, full := applicationIDs(jobs, []string{tc.folder})
			if full != tc.full || !reflect.DeepEqual(ids, tc.want) {
				t.Errorf("applicationIDs(%q) = %v, %v; want %v, %v", tc.folder, ids, full, tc.want, tc.full)
			}
		})
	}
}

func TestChangedEventCarriesApplicationIDs(t *testing.T) {
	if got := changed([]string{"SWE/fern"}); got.name != changedEvent || got.data != `{"applications":["SWE/fern"]}` {
		t.Fatalf("changed = %+v", got)
	}
}

// A page that never reads must not block the others, and must be told to refresh
// everything rather than silently missing the changes it fell behind on.
func TestBroadcastCollapsesASlowPage(t *testing.T) {
	h := newHub(nil, nil)
	defer h.stop()
	slow, unsubSlow := h.subscribe("")
	defer unsubSlow()
	fast, unsubFast := h.subscribe("")
	defer unsubFast()
	<-slow // the connect refresh
	<-fast

	for i := 0; i < clientBuffer*2; i++ {
		h.broadcast(changed([]string{"SWE/fern"}))
		<-fast // the fast page keeps up
	}

	if got := <-slow; got.name != refreshEvent {
		t.Fatalf("the slow page's backlog began with %+v, want a full refresh", got)
	}
	if len(slow) > clientBuffer {
		t.Fatalf("the slow page's backlog grew to %d, want at most %d", len(slow), clientBuffer)
	}
}

// A hub with no watcher (the watcher could not start) still serves reconnects and Rescan.
func TestRescanRefreshesWithoutAWatcher(t *testing.T) {
	a := &app{hub: newHub(nil, nil)}
	page, unsubscribe := a.hub.subscribe("")
	defer unsubscribe()
	<-page // the connect refresh

	rec := httptest.NewRecorder()
	a.rescan(rec, httptest.NewRequest(http.MethodPost, "/rescan", nil))
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("rescan = %d, HX-Refresh %q; want 204 and a full reload", rec.Code, rec.Header().Get("HX-Refresh"))
	}
	select {
	case got := <-page:
		if got.name != refreshEvent {
			t.Fatalf("rescan broadcast %+v, want a full refresh", got)
		}
	case <-time.After(time.Second):
		t.Fatal("rescan broadcast nothing")
	}
}

// A folder's name can hold a quote or a line break, which must not end the data line and
// start an event of its own.
func TestChangedEventEncodesIDs(t *testing.T) {
	id := "SWE/a\"b\n\nevent: refresh\ndata: {}"
	data := changed([]string{id}).data
	if strings.ContainsAny(data, "\r\n") {
		t.Fatalf("the data %q is more than one line", data)
	}
	var got struct {
		Applications []string `json:"applications"`
	}
	if err := json.Unmarshal([]byte(data), &got); err != nil || !reflect.DeepEqual(got.Applications, []string{id}) {
		t.Fatalf("the data %q carries %q (%v), want %q", data, got.Applications, err, id)
	}
}

// streamWriter is a page's connection: it records the deadline each write was given.
type streamWriter struct {
	header    http.Header
	deadline  time.Time
	deadlines []time.Duration // left at each write
	wrote     chan string
}

func (w *streamWriter) Header() http.Header { return w.header }
func (w *streamWriter) WriteHeader(int)     {}
func (w *streamWriter) Flush()              {}
func (w *streamWriter) SetWriteDeadline(t time.Time) error {
	w.deadline = t
	return nil
}
func (w *streamWriter) Write(b []byte) (int, error) {
	w.deadlines = append(w.deadlines, time.Until(w.deadline))
	w.deadline = time.Time{} // a later write must set its own
	w.wrote <- string(b)
	return len(b), nil
}

// openStream runs the /events handler over a connection the test holds.
func openStream(t *testing.T, a *app) (w *streamWriter, disconnect func(), ended chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w = &streamWriter{header: http.Header{}, wrote: make(chan string, 64)}
	ended = make(chan struct{})
	go func() {
		defer close(ended)
		a.events(w, httptest.NewRequest(http.MethodGet, "/events", nil).WithContext(ctx))
	}()
	return w, cancel, ended
}

func waitEnded(t *testing.T, ended chan struct{}, why string) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatalf("the stream is still open 10 seconds after %s", why)
	}
}

// Each write has its own deadline: without one the server's WriteTimeout would cut every
// stream off, and a page that stopped reading would hold its connection for good.
func TestStreamWritesEachHaveADeadline(t *testing.T) {
	a := &app{hub: newHub(nil, nil), keepAlive: time.Millisecond}
	w, disconnect, ended := openStream(t, a)
	const writes = 4 // connected, the first refresh, then keep-alives
	for range writes {
		<-w.wrote
	}
	disconnect()
	waitEnded(t, ended, "the page went")
	for i, left := range w.deadlines {
		if left <= streamWriteTimeout/2 || left > streamWriteTimeout {
			t.Errorf("write %d had %v left, want about %v", i+1, left, streamWriteTimeout)
		}
	}
	if streamWriteTimeout != 30*time.Second || keepAliveInterval >= streamWriteTimeout {
		t.Errorf("a write has %v and a keep-alive comes every %v; want 30s and less than that", streamWriteTimeout, keepAliveInterval)
	}
}

// A page that goes must leave nothing behind, or each reload would cost a goroutine and a
// backlog until the run ends.
func TestStreamEndsWhenItsPageGoes(t *testing.T) {
	a := &app{hub: newHub(nil, nil), keepAlive: time.Hour}
	w, disconnect, ended := openStream(t, a)
	<-w.wrote // connected
	<-w.wrote // the first refresh, so the page is subscribed
	if n := pageCount(a.hub); n != 1 {
		t.Fatalf("the hub has %d pages, want 1", n)
	}
	disconnect()
	waitEnded(t, ended, "the page went")
	if n := pageCount(a.hub); n != 0 {
		t.Errorf("the hub still has %d pages", n)
	}
}

func TestStreamEndsWhenTheHubStops(t *testing.T) {
	a := &app{hub: newHub(nil, nil), keepAlive: time.Hour}
	w, _, ended := openStream(t, a)
	<-w.wrote
	a.hub.stop()
	waitEnded(t, ended, "the hub stopped")
}

func pageCount(h *hub) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pages)
}

// Closing the Workspace waits for a change that is still being recorded, so nothing writes
// to the folder afterwards.
func TestStopWaitsForAChangeBeingRecorded(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	open := func() *store.Store {
		s, err := store.OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	workspace, other := open(), open()
	folder := filepath.Join(root, "jobs", "SWE", "orbit")
	const name = "gaps.md"
	if err := os.WriteFile(filepath.Join(folder, name), []byte("A new gap.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Another program holds the Workspace lock, so recording the change has to wait.
	held, release, freed := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		freed <- other.Exclusively(t.Context(), func(*store.Store) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	h := newHub(nil, nil)
	batches := make(chan watch.Changed)
	h.follow(batches, workspace)
	batches <- watch.Changed{Folders: []string{folder}} // taken, so it is being recorded

	stopped := make(chan struct{})
	go func() { h.stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Error("stop returned while a change was still being recorded")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-freed; err != nil {
		t.Fatal(err)
	}
	<-stopped
	if files, err := workspace.VersionedFiles(folder); err != nil || !slices.Contains(files, name) {
		t.Errorf("recorded files = %v, %v; want %s", files, err, name)
	}
}
