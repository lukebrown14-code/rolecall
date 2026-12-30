package store

import (
	"errors"
	"os"
	"testing"
)

// A file system that cannot flush a folder says so; that must not pass for a failing disk.
func TestCannotFlushIsNotAFailedFlush(t *testing.T) {
	if !cannotFlush(&os.PathError{Op: "sync", Path: "x", Err: errors.ErrUnsupported}) {
		t.Error("an unsupported flush counts as a failure")
	}
	if cannotFlush(&os.PathError{Op: "sync", Path: "x", Err: errors.New("input/output error")}) {
		t.Error("a real failure counts as unsupported")
	}
}
