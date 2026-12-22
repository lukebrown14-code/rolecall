package screens

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AUD-020: the reminder poll and Stats's htmx requests read the snapshot, so with nothing
// changed they do not scan the Workspace again. A page load of Stats still reads afresh.
func TestRemindersAndStatsReuseTheSnapshot(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	// A window this long keeps the watchers from dropping the snapshot during the test.
	srv, err := Listen(ws, WithWatchWindow(time.Hour), WithMachine(Machine{
		Path: filepath.Join(t.TempDir(), "config.toml"),
		Read: func() (configfile.Config, error) {
			return configfile.Config{InterviewAlert: "15", DeadlineAlert: "15"}, nil
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	a := srv.app
	if !a.hub.watching {
		t.Fatal("the test needs a running watcher")
	}
	reads := func() uint64 { return a.snapshot.reads.Load() }
	notify := func(string) error { return nil }
	srv.CheckReminders(notify)
	srv.CheckReminders(notify)
	if n := reads(); n != 1 {
		t.Fatalf("two polls with nothing changed scanned %d times, want 1", n)
	}
	for range 2 {
		if v := a.statsView(url.Values{}, false); v.Problem != "" {
			t.Fatal(v.Problem)
		}
	}
	if n := reads(); n != 1 {
		t.Fatalf("Stats's htmx requests scanned again: %d scans, want 1", n)
	}
	a.statsView(url.Values{}, true)
	if n := reads(); n != 2 {
		t.Fatalf("a Stats page load scanned %d times in all, want 2", n)
	}
	a.snapshot.drop()
	srv.CheckReminders(notify)
	if n := reads(); n != 3 {
		t.Fatalf("a poll after a change scanned %d times in all, want 3", n)
	}
}

func TestSnapshotDropFoldersPatchesIncrementally(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := Listen(ws, WithWatchWindow(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	a := srv.app
	if !a.hub.watching {
		t.Fatal("the test needs a running watcher")
	}
	apps, err := a.applications(false)
	if err != nil || len(apps) == 0 {
		t.Fatalf("initial applications = %d, %v", len(apps), err)
	}
	if n := a.snapshot.reads.Load(); n != 1 {
		t.Fatalf("initial full scans = %d, want 1", n)
	}
	target := apps[0].Folder
	if err := ws.Patch(target, map[string]string{"title": "Updated Incremental Title"}); err != nil {
		t.Fatal(err)
	}
	a.snapshot.dropFolders([]string{target})
	updated, err := a.applications(false)
	if err != nil {
		t.Fatal(err)
	}
	if n := a.snapshot.reads.Load(); n != 1 {
		t.Fatalf("incremental folder patch triggered full scan: reads=%d, want 1", n)
	}
	found := false
	for _, app := range updated {
		if app.Folder == target && app.Title == "Updated Incremental Title" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("updated title not found in patched snapshot for %s", target)
	}
}
