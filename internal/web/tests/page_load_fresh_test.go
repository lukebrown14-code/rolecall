package web_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

// AUD-011: a full page load reads the Workspace again, so a change no watcher has
// reported yet (another writer's commit, an edited file) shows on the next load.
func TestPageLoadShowsChangesTheWatchersHaveNotReported(t *testing.T) {
	root := restartWorkspace(t)
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	ws := migratedStore(t, root)
	// A window this long means neither watcher reports anything during the test.
	r := startWithStore(t, ws, web.WithWatchWindow(time.Hour))
	page := signedInMover(t, r, root)
	says(t, page.get("/leads"), "Fern Systems")

	other := migratedStore(t, root)
	if err := other.Patch(filepath.Join(root, "jobs", "SWE", "fern"), map[string]string{"company": "Juniper Labs"}); err != nil {
		t.Fatal(err)
	}
	says(t, page.get("/leads"), "Juniper Labs")

	if before := page.get("/leads?app=SWE%2Ffern"); strings.Contains(before, "Called the recruiter") {
		t.Fatal("the note shows before it is written")
	}
	if err := os.WriteFile(filepath.Join(root, "jobs", "SWE", "fern", "notes.md"), []byte("Called the recruiter.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	says(t, page.get("/leads?app=SWE%2Ffern&tab=notes"), "Called the recruiter")
}
