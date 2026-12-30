package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The database is opened by a URL, where these characters would otherwise end the path or
// start an escape. Windows allows no "?" in a name, so the URL's own test covers it.
func TestAWorkspaceOpensFromAFolderWithURLCharactersInItsName(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "a #1 100% été")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testenv.PrepareSQLiteFixture(root, filepath.Join("..", "..", "..", "fixtures", "workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "rolecall.sqlite")); err != nil {
		t.Fatal(err)
	}
}
