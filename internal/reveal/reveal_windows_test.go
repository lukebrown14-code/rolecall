//go:build windows

package reveal

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestExplorerSelectionHandlesSpacesAndUnicode(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Saved PDFs å")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(folder, "Resume, 李.pdf"), filepath.Join(folder, "Cover & letter.pdf")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("fictional"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	called := false
	err := withExplorerApartment(func() error {
		// COM initialization can return S_FALSE when already initialized on this thread.
		return withExplorerApartment(func() error {
			return selectGroup(folder, paths, func(folderID unsafe.Pointer, children []uintptr) error {
				called = true
				if folderID == nil || len(children) != 2 || children[0] == 0 || children[1] == 0 || children[0] == children[1] {
					t.Error("Explorer did not receive the folder and two relative file IDs")
				}
				return nil
			})
		})
	})
	if err != nil || !called {
		t.Fatalf("prepare Explorer selection: dispatched=%t, err=%v", called, err)
	}
}
