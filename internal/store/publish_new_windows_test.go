package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An antivirus program opens what was just written, and Windows then refuses to move its folder. That
// must not stop the first open's backup, which is published this way.
func TestWindowsPublishesAFolderOnceItsFileIsClosed(t *testing.T) {
	t.Parallel()
	from, to := filepath.Join(t.TempDir(), "stage"), filepath.Join(t.TempDir(), "backup")
	if err := os.Mkdir(from, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(from, "held.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err == nil {
		t.Fatal("Windows moved a folder with an open file, so this test shows nothing")
	}
	closed := make(chan error, 1)
	time.AfterFunc(200*time.Millisecond, func() { closed <- f.Close() })
	if err := publishNew(from, to); err != nil {
		t.Errorf("publishNew = %v", err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(to, "held.txt")); err != nil {
		t.Error(err)
	}
}

// Trying again must not put anything over what is there.
func TestWindowsPublishReplacesNothing(t *testing.T) {
	t.Parallel()
	from, to := t.TempDir(), t.TempDir()
	if err := publishNew(from, to); !errors.Is(err, fs.ErrExist) {
		t.Errorf("publishNew onto a folder = %v, want fs.ErrExist", err)
	}
}
