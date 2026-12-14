// The Watcher serves any UI, the terminal one today and a web one later, so it must stay
// independent of both the terminal UI and its toolkit. Imports are read from the source
// files, so this holds for the package and its tests without starting a process.
package watch_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// forbidden prefixes are the imports internal/watch must never make: the terminal UI,
// itself and its subpackages, and Bubble Tea.
var forbidden = []string{
	"github.com/lukebrown14-code/rolecall/internal/ui",
	"charm.land/bubbletea",
	"github.com/charmbracelet/bubbletea",
}

func TestWatcherImportsNeitherTheUINorBubbleTea(t *testing.T) {
	files, err := sourceFiles("..")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("found no source files under internal/watch")
	}
	fset := token.NewFileSet()
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range file.Imports {
			imported := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if imported == bad || strings.HasPrefix(imported, bad+"/") {
					t.Errorf("%s imports %s: internal/watch must stay free of the UI and Bubble Tea", path, imported)
				}
			}
		}
	}
}

// sourceFiles lists the Go files under dir, tests included.
func sourceFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}
