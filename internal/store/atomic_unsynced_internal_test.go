package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetUnsyncedForTestTogglesFlushHooks(t *testing.T) {
	prevFolder, prevFile, prevProbe := flushFolder, flushFile, probeDirectorySync
	t.Cleanup(func() { flushFolder, flushFile, probeDirectorySync = prevFolder, prevFile, prevProbe })

	missing := filepath.Join(t.TempDir(), "missing")
	SetUnsyncedForTest(true)
	if err := flushFolder(missing); !os.IsNotExist(err) {
		t.Fatalf("flushFolder(missing) with unsynced=true = %v, want not-exist", err)
	}
	f, err := os.CreateTemp(t.TempDir(), "unsynced-*")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	// Sync on a closed *os.File returns ErrClosed when calling (*os.File).Sync directly,
	// whereas SetUnsyncedForTest(true) turns flushFile into a no-op.
	if err := flushFile(f); err != nil {
		t.Fatalf("flushFile(closed) with unsynced=true = %v, want nil", err)
	}

	SetUnsyncedForTest(false)
	if err := flushFile(f); err == nil {
		t.Fatal("flushFile(closed) with unsynced=false = nil, want error")
	}
}
