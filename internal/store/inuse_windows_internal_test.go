//go:build windows

package store

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// attachBench is a Workspace whose Resume Slot holds Old.pdf.
func attachBench(t *testing.T) (s *Store, slot Slot, dir string) {
	t.Helper()
	s, folder := lockBench(t)
	slot = resumeSlot(folder)
	if err := attachNamed(t, s, slot, "Old.pdf", "old"); err != nil {
		t.Fatal(err)
	}
	return s, slot, filepath.Join(folder, attachedDir, AttachedResume)
}

func attachNamed(t *testing.T, s *Store, slot Slot, name, text string) error {
	t.Helper()
	u, err := ReadUpload(name, strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.Attached(slot)
	if err != nil {
		return err
	}
	_, _, err = s.Attach(slot, u, held.Version())
	return err
}

// opened holds path open as a program does that lets others read it but not remove or
// replace it.
func opened(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		found[e.Name()] = string(b)
	}
	return found
}

// A file another program does not let go fails the attach with the system's error, and the
// Slot keeps its old file: never neither.
func TestAnAttachRefusedByAnOpenFileKeepsTheOldFile(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Old.pdf", "New.pdf"} {
		t.Run(name, func(t *testing.T) {
			s, slot, dir := attachBench(t)
			opened(t, filepath.Join(dir, "Old.pdf"))
			err := attachNamed(t, s, slot, name, "new")
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				t.Errorf("Attach = %v, want the system's refusal", err)
			}
			if got := contents(t, dir); !maps.Equal(got, map[string]string{"Old.pdf": "old"}) {
				t.Errorf("the Slot holds %v", got)
			}
		})
	}
}

// A file held for a moment, as by a scan or antivirus, only delays the attach.
func TestAnAttachWaitsForAFileOpenForAMoment(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Old.pdf", "New.pdf"} {
		t.Run(name, func(t *testing.T) {
			s, slot, dir := attachBench(t)
			f := opened(t, filepath.Join(dir, "Old.pdf"))
			time.AfterFunc(200*time.Millisecond, func() { _ = f.Close() })
			if err := attachNamed(t, s, slot, name, "new"); err != nil {
				t.Fatal(err)
			}
			if got := contents(t, dir); !maps.Equal(got, map[string]string{name: "new"}) {
				t.Errorf("the Slot holds %v", got)
			}
		})
	}
}

// A file removed while something that shares it for removal still has it open keeps its
// name, refusing every look at it, until that closes.
func TestAReadWaitsForARemovedFileToGo(t *testing.T) {
	t.Parallel()
	s, slot, dir := attachBench(t)
	path := filepath.Join(dir, "Old.pdf")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { _ = windows.CloseHandle(h) })
	if held, err := s.Attached(slot); err != nil || held != nil {
		t.Errorf("Attached = %v, %v; want an empty Slot", held, err)
	}
	if f, _, err := s.OpenAttached(slot); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			b, _ := io.ReadAll(f)
			_ = f.Close()
			t.Errorf("opened a removed file holding %q", b)
		} else {
			t.Errorf("OpenAttached = %v, want none", err)
		}
	}
	if got := slices.Collect(maps.Keys(contents(t, dir))); len(got) != 0 {
		t.Errorf("left %v", got)
	}
}
