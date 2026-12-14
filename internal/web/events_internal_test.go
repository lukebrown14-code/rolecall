package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestApplicationIDs(t *testing.T) {
	jobs := filepath.Join("ws", "jobs")
	for _, tc := range []struct {
		name   string
		folder string
		want   []string
		full   bool
	}{
		{"an Application", filepath.Join(jobs, "SWE", "fern"), []string{filepath.Join("SWE", "fern")}, false},
		{"below an Application", filepath.Join(jobs, "SWE", "fern", "out"), []string{filepath.Join("SWE", "fern")}, false},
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
	h := newHub(nil, "")
	defer h.stop()
	slow, unsubSlow := h.subscribe()
	defer unsubSlow()
	fast, unsubFast := h.subscribe()
	defer unsubFast()
	<-slow // the connect refresh
	<-fast

	for i := 0; i < clientBuffer*2; i++ {
		h.broadcast(changed([]string{"SWE/fern"}))
		<-fast // the fast page keeps up
	}

	if got := <-slow; got != fullRefresh {
		t.Fatalf("the slow page's backlog began with %+v, want a full refresh", got)
	}
	if len(slow) > clientBuffer {
		t.Fatalf("the slow page's backlog grew to %d, want at most %d", len(slow), clientBuffer)
	}
}

// A hub with no watcher (the watcher could not start) still serves reconnects and Rescan.
func TestRescanRefreshesWithoutAWatcher(t *testing.T) {
	a := &app{hub: newHub(nil, "")}
	page, unsubscribe := a.hub.subscribe()
	defer unsubscribe()
	<-page // the connect refresh

	rec := httptest.NewRecorder()
	a.rescan(rec, httptest.NewRequest(http.MethodPost, "/rescan", nil))
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("rescan = %d, HX-Refresh %q; want 204 and a full reload", rec.Code, rec.Header().Get("HX-Refresh"))
	}
	select {
	case got := <-page:
		if got != fullRefresh {
			t.Fatalf("rescan broadcast %+v, want a full refresh", got)
		}
	case <-time.After(time.Second):
		t.Fatal("rescan broadcast nothing")
	}
}
