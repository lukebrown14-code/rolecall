package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// A live refresh under an open Move pop-up keeps it on the rows it was opened for.

// refreshWorkspace is a Workspace of one Application per name at its Status, and the model
// on the given screen.
func refreshWorkspace(t *testing.T, screen string, statuses map[string]string) (tea.Model, *store.Store, map[string]string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // macOS: the temporary folder is a link
	if err != nil {
		t.Fatal(err)
	}
	folders := map[string]string{}
	for name, status := range statuses {
		folders[name] = filepath.Join(root, "jobs", "SWE", name)
		meta := "schema: 1\ntitle: " + name + " role\ncompany: " + name + " Co\ntrack: SWE\n" +
			"status_log:\n  - {status: " + status + ", at: 2026-01-02T00:00:00Z}\n"
		if err := os.MkdirAll(folders[name], 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folders[name], "meta.yml"), []byte(meta), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	m := driveStart(t, root, fixtureClock, 120, 40)
	return driveModel(t, m, screen), s, folders
}

// moveElsewhere changes an Application's Status behind the model's back and tells it, as
// the watcher does.
func moveElsewhere(t *testing.T, m tea.Model, s *store.Store, folder, status string) tea.Model {
	t.Helper()
	if _, err := s.AppendStatus(folder, status, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return runMsg(t, m, watch.Changed{Folders: []string{folder}})
}

func deleteElsewhere(t *testing.T, m tea.Model, folders ...string) tea.Model {
	t.Helper()
	for _, folder := range folders {
		if err := os.RemoveAll(folder); err != nil {
			t.Fatal(err)
		}
	}
	return runMsg(t, m, watch.Changed{Folders: folders})
}

func statusOnDisk(t *testing.T, s *store.Store, folder string) string {
	t.Helper()
	a, err := s.Rescan(folder)
	if err != nil || a == nil {
		t.Fatalf("reading %s: %v", folder, err)
	}
	return a.Status
}

func wantView(t *testing.T, m tea.Model, want ...string) string {
	t.Helper()
	view := chipped(m.View().Content)
	for _, w := range want {
		if !strings.Contains(view, w) {
			t.Fatalf("screen lacks %q:\n%s", w, view)
		}
	}
	return view
}

// The marked rows are at two Statuses, so every Status is on offer, the first row's own too.
func TestRefreshKeepsTheStatusesForAllMarkedRows(t *testing.T) {
	m, _, folders := refreshWorkspace(t, "3", map[string]string{"alder": "Applied", "birch": "Interviewing"})
	m = driveModel(t, m, "V", "m")
	before := wantView(t, m, "2 Applications marked")
	m = runMsg(t, m, watch.Changed{Folders: []string{folders["birch"]}})
	if after := chipped(m.View().Content); after != before {
		t.Fatalf("a refresh that changed nothing changed the pop-up:\n%s\nwas:\n%s", after, before)
	}
}

// The cursor follows its Status when the list around it changes, and the pick moves every
// marked row, one that changed Status and left the view included.
func TestRefreshKeepsTheCursorStatusAndTheMarkedRows(t *testing.T) {
	m, s, folders := refreshWorkspace(t, "1", map[string]string{"alder": "Lead", "birch": "Lead"})
	m = driveModel(t, m, "V", "m", "down", "down") // Draft, Applied, then Dismissed
	m = moveElsewhere(t, m, s, folders["birch"], store.StatusDraft)
	wantView(t, m, "2 Applications marked", "now Lead 1 · Draft 1")
	m = driveModel(t, m, "enter")
	for name, folder := range folders {
		if got := statusOnDisk(t, s, folder); got != store.StatusDismissed {
			t.Errorf("%s is %s, want Dismissed", name, got)
		}
	}
	wantView(t, m, "Dismissed · 2 Applications")
}

// A marked row that is gone is left out; the pop-up stays for the others, even when the one
// gone is the first.
func TestRefreshDropsAMarkedRowThatIsGone(t *testing.T) {
	m, s, folders := refreshWorkspace(t, "1", map[string]string{"alder": "Lead", "birch": "Lead", "cedar": "Lead"})
	m = driveModel(t, m, "V", "m")
	m = deleteElsewhere(t, m, folders["alder"])
	wantView(t, m, "2 Applications marked", "now Lead 2")
	m = driveModel(t, m, "d")
	for _, name := range []string{"birch", "cedar"} {
		if got := statusOnDisk(t, s, folders[name]); got != store.StatusDraft {
			t.Errorf("%s is %s, want Draft", name, got)
		}
	}
	wantView(t, m, "Moved to Draft · 2 Applications")
}

// With one marked row left the pop-up is that row's, as m on a single mark is.
func TestRefreshLeavingOneMarkedRowMovesItAlone(t *testing.T) {
	m, s, folders := refreshWorkspace(t, "1", map[string]string{"alder": "Lead", "birch": "Lead"})
	m = driveModel(t, m, "V", "m")
	m = deleteElsewhere(t, m, folders["alder"])
	view := wantView(t, m, "birch role", "birch Co · now")
	if strings.Contains(view, "Applications marked") {
		t.Fatalf("still the bulk pop-up:\n%s", view)
	}
	m = driveModel(t, m, "d")
	if got := statusOnDisk(t, s, folders["birch"]); got != store.StatusDraft {
		t.Fatalf("birch is %s, want Draft", got)
	}
	if view := wantView(t, m, "Moved to Draft · birch role"); strings.Contains(view, "marked") {
		t.Fatalf("the mark was not spent:\n%s", view)
	}
}

func TestRefreshClosesThePopUpWhenEveryMarkedRowIsGone(t *testing.T) {
	m, _, folders := refreshWorkspace(t, "1", map[string]string{"alder": "Lead", "birch": "Lead"})
	m = driveModel(t, m, "V", "m")
	m = deleteElsewhere(t, m, folders["alder"], folders["birch"])
	if view := chipped(m.View().Content); strings.Contains(view, "Applications marked") || strings.Contains(view, "esc cancel") {
		t.Fatalf("the pop-up is still open:\n%s", view)
	}
}

// The single pop-up keeps its cursor on the same Status too.
func TestRefreshKeepsTheSinglePopUpCursorStatus(t *testing.T) {
	m, s, folders := refreshWorkspace(t, "1", map[string]string{"alder": "Lead"})
	m = driveModel(t, m, "m") // on Draft, the first; from Applied it is nearly last
	m = moveElsewhere(t, m, s, folders["alder"], store.StatusApplied)
	driveModel(t, m, "enter")
	if got := statusOnDisk(t, s, folders["alder"]); got != store.StatusDraft {
		t.Fatalf("alder is %s, want Draft", got)
	}
}
