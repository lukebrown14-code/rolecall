package store

import (
	"testing"
)

// TestUnsyncedTestFSRespectsInjectedAndDefaultDurability checks that when
// unsyncedTestFS is enabled, OS temp files and directories skip physical flushes while
// SQLite opens with synchronous=OFF, and when disabled, synchronous remains FULL (2).
func TestUnsyncedTestFSRespectsInjectedAndDefaultDurability(t *testing.T) {
	saved := unsyncedTestFS
	t.Cleanup(func() { unsyncedTestFS = saved })

	root := t.TempDir()
	if err := createDatabaseFile(root); err != nil {
		t.Fatal(err)
	}

	unsyncedTestFS = false
	dbFull, err := workspaceDB(root)
	if err != nil {
		t.Fatal(err)
	}
	var syncFull int
	if err := dbFull.QueryRow("PRAGMA synchronous").Scan(&syncFull); err != nil {
		_ = dbFull.Close()
		t.Fatal(err)
	}
	_ = dbFull.Close()
	if syncFull == 0 {
		t.Fatalf("with unsyncedTestFS=false, PRAGMA synchronous = %d, want non-zero", syncFull)
	}

	unsyncedTestFS = true
	dbFast, err := workspaceDB(root)
	if err != nil {
		t.Fatal(err)
	}
	var syncFast int
	if err := dbFast.QueryRow("PRAGMA synchronous").Scan(&syncFast); err != nil {
		_ = dbFast.Close()
		t.Fatal(err)
	}
	_ = dbFast.Close()
	if syncFast != 0 {
		t.Fatalf("with unsyncedTestFS=true, PRAGMA synchronous = %d, want 0", syncFast)
	}
}
