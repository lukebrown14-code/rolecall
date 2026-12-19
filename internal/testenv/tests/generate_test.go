package testenv_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The benchmarks' generated Workspace imports, and holds the Status mix it says it does.
func TestGenerateWorkspaceImports(t *testing.T) {
	root := testenv.GenerateWorkspace(t, "../../../examples/workspace", 40)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, a := range apps {
		if a.Malformed != nil {
			t.Fatalf("%s: %v", a.Folder, a.Malformed)
		}
		counts[a.Status]++
	}
	want := map[string]int{"Lead": 20, "Draft": 6, "Applied": 8, "Rejected": 4, "Dismissed": 2}
	for status, n := range want {
		if counts[status] != n {
			t.Errorf("%d %s, want %d (all: %v)", counts[status], status, n, counts)
		}
	}
}
