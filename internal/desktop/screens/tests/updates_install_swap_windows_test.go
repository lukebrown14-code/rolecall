package screens_test

import (
	"path/filepath"
	"syscall"
	"testing"
)

// An update may keep every other program from reading its file. That protects it, and is no
// fault in the harness.
func TestAFileTheUpdateHoldsAloneIsLocked(t *testing.T) {
	u := newUpdating(t)
	path := filepath.Join(u.home, "staged", updateFile)
	put(t, path, string(u.genuine.files[updateFile]))
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.CloseHandle(held) }()
	if found, _, err := u.staged(); err != nil || len(found) != 1 || !found[0].locked {
		t.Errorf("found %d files, %v; want the one that is locked", len(found), err)
	}
	for _, inPlace := range []bool{true, false} {
		if got := u.swap(forged, inPlace); got.swapped != 0 || got.locked != 1 || got.failed != nil {
			t.Errorf("in place %v: %+v, want it kept out by the lock", inPlace, got)
		}
	}
}
