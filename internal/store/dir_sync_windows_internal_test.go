package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Workspace may sit deeper than the 260 characters Windows once allowed.
func longFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 120), strings.Repeat("b", 120), strings.Repeat("c", 120))
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFlushDirFlushesAFolderWithALongPath(t *testing.T) {
	t.Parallel()
	// flushDir itself, so that no error an atomicWrite passes over is missed here.
	if err := flushDir(longFolder(t)); err != nil {
		t.Fatal(err)
	}
}

func TestIdentifyReadsAFolderWithALongPath(t *testing.T) {
	if _, err := identify(longFolder(t)); err != nil {
		t.Fatal(err)
	}
}
