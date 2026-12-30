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

// dependencies are everything each shared package links, by package, from one go list.
func dependencies(t *testing.T) map[string][]string {
	t.Helper()
	const internal = "github.com/lukebrown14-code/rolecall/internal/"
	args := []string{"list", "-f", "{{.ImportPath}} {{join .Deps \" \"}}"}
	for _, pkg := range sharedPackages {
		args = append(args, internal+pkg)
	}
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	deps := map[string][]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		deps[strings.TrimPrefix(fields[0], internal)] = fields[1:]
	}
	return deps
}

// Shared packages must not pull a terminal UI library into the Desktop app or the MCP server.
func TestSharedPackagesDoNotImportBubbleTea(t *testing.T) {
	deps := dependencies(t)
	for _, pkg := range sharedPackages {
		t.Run(pkg, func(t *testing.T) {
			for _, dep := range deps[pkg] {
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
	deps := dependencies(t)
	for _, pkg := range sharedPackages {
		t.Run(pkg, func(t *testing.T) {
			if slices.Contains(deps[pkg], "testing") {
				t.Errorf("internal/%s depends on testing", pkg)
			}
		})
	}
}
