package screens

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// restartWorkspace is a writable SQLite copy of the restart fixture.
func restartWorkspace(t *testing.T) (*store.Store, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws, root
}

// activityOf is the records in root's activity log.
func activityOf(t *testing.T, root string) []store.Activity {
	t.Helper()
	file, err := os.Open(filepath.Join(root, store.ActivityFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	var records []store.Activity
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var a store.Activity
		if err := json.Unmarshal(lines.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
		records = append(records, a)
	}
	return records
}

// A watcher that cannot start leaves pages without live refresh. That is recorded, so the
// Owner has something to attach to a report, and live refresh shows as off.
func TestAWatcherThatCannotStartIsRecorded(t *testing.T) {
	ws, root := restartWorkspace(t)
	failing := func(c *config) {
		c.startWatch = func(string, time.Duration) (*watch.Watcher, error) { return nil, errors.New("too many open files") }
	}
	srv, err := Listen(ws, failing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	if srv.app.hub.watching {
		t.Error("live refresh shows as on without a watcher")
	}
	records := activityOf(t, root)
	if len(records) != 1 || records[0].Event != "background" || records[0].Source != "live_refresh" ||
		records[0].Outcome != "failed" || records[0].Error != "too many open files" {
		t.Fatalf("activity = %+v, want one live_refresh failure", records)
	}
}

// A Document capture that fails after an outside edit is recorded with its Application. A
// folder that is gone is not a failure: the watcher reports deletions too.
func TestAFailedDocumentCaptureIsRecorded(t *testing.T) {
	ws, root := restartWorkspace(t)
	t.Cleanup(func() { _ = ws.Close() })
	fern := filepath.Join(root, "jobs", "SWE", "fern")
	unreadable := filepath.Join(fern, "resume.md")
	if err := os.WriteFile(unreadable, []byte("# Resume\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
	if _, err := os.ReadFile(unreadable); err == nil {
		t.Skip("this user can read a file with no permissions")
	}
	h := newHub(nil, ws)
	batches := make(chan watch.Changed, 1)
	batches <- watch.Changed{Folders: []string{fern, filepath.Join(root, "jobs", "SWE", "gone")}}
	close(batches)
	h.fanOut(batches, ws)

	records := activityOf(t, root)
	if len(records) != 1 || records[0].Source != "document_capture" || records[0].Application != "SWE/fern" || records[0].Error == "" {
		t.Fatalf("activity = %+v, want one document_capture failure for SWE/fern", records)
	}
	if strings.Contains(records[0].Error, "# Resume") {
		t.Errorf("the record holds the file: %q", records[0].Error)
	}
}

// A screen that fails with a server error is recorded by its route, never its address,
// which can name an Application, its random base or its body.
func TestServerErrorsAreRecordedByRoute(t *testing.T) {
	ws, root := restartWorkspace(t)
	t.Cleanup(func() { _ = ws.Close() })
	mux := http.NewServeMux()
	mux.HandleFunc("GET /RANDOM/applications/{id...}", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "cannot draw this secret page", http.StatusInternalServerError)
	})
	mux.HandleFunc("GET /RANDOM/fine", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	handler := recordFailures(mux, ws, "/RANDOM")
	for _, path := range []string{"/RANDOM/applications/SWE/fern?q=private", "/RANDOM/fine"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	records := activityOf(t, root)
	if len(records) != 1 {
		t.Fatalf("activity = %+v, want only the failed request", records)
	}
	if r := records[0]; r.Event != "http_error" || r.Source != "GET /applications/{id...}" || r.Outcome != "500" {
		t.Errorf("record = %+v, want http_error for the route with status 500", r)
	}
	text, err := os.ReadFile(filepath.Join(root, store.ActivityFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "fern") || strings.Contains(string(text), "RANDOM") || strings.Contains(string(text), "private") || strings.Contains(string(text), "secret") {
		t.Errorf("the log holds the address or the body: %s", text)
	}
}

// The recording wrapper still lets the live-refresh stream flush.
func TestRecordFailuresKeepsStreaming(t *testing.T) {
	var flushes bool
	handler := recordFailures(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, flushes = w.(http.Flusher)
	}), nil, "")
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/events", nil))
	if !flushes {
		t.Error("the wrapped writer cannot flush")
	}
}
