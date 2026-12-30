package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Workspace may sit deeper than the 260 characters Windows once allowed.
func TestSyncDirFlushesAFolderWithALongPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 120), strings.Repeat("b", 120), strings.Repeat("c", 120))
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		t.Fatal(err)
	}
	// syncDir itself, so that no error it returns, "unsupported" included, is passed over.
	if err := syncDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := identify(dir); err != nil {
		t.Fatal(err)
	}
}
