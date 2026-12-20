package tests

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	// The check below runs the go command, which the test cache does not see into. These
	// imports make the cached result stale when any of the checked packages changes.
	_ "github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	_ "github.com/lukebrown14-code/rolecall/internal/doctor"
	_ "github.com/lukebrown14-code/rolecall/internal/documents"
	_ "github.com/lukebrown14-code/rolecall/internal/mcp"
	_ "github.com/lukebrown14-code/rolecall/internal/store"
	_ "github.com/lukebrown14-code/rolecall/internal/sweep"
	_ "github.com/lukebrown14-code/rolecall/internal/tracker"
	_ "github.com/lukebrown14-code/rolecall/internal/watch"
)

var sharedPackages = []string{"process", "tracker", "documents", "doctor", "store", "sweep", "mcp", "desktop/screens", "watch"}

// Shared packages must not pull a terminal UI library into the Desktop app or the MCP server.
func TestSharedPackagesDoNotImportBubbleTea(t *testing.T) {
	const internal = "github.com/lukebrown14-code/rolecall/internal/"
	for _, pkg := range sharedPackages {
		t.Run(pkg, func(t *testing.T) {
			out, err := exec.Command("go", "list", "-deps", internal+pkg).CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, out)
			}
			for _, dep := range strings.Fields(string(out)) {
				if strings.HasPrefix(dep, "charm.land/bubbletea") || strings.HasPrefix(dep, "github.com/charmbracelet/bubbletea") {
					t.Errorf("internal/%s depends on %s; shared packages must not import Bubble Tea", pkg, dep)
				}
			}
		})
	}
}

// Shared packages are release code: a test seam is a dependency passed in, never a hook
// in the package that only a test binary may switch, so none of them links "testing".
func TestSharedPackagesDoNotImportTesting(t *testing.T) {
	const internal = "github.com/lukebrown14-code/rolecall/internal/"
	for _, pkg := range sharedPackages {
		t.Run(pkg, func(t *testing.T) {
			out, err := exec.Command("go", "list", "-deps", internal+pkg).CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, out)
			}
			if slices.Contains(strings.Fields(string(out)), "testing") {
				t.Errorf("internal/%s depends on testing", pkg)
			}
		})
	}
}
