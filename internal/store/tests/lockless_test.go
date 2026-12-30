package store_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// What the Owner is told to do about a disk that cannot lock: copy the whole folder to
// another and open the copy. It opens and holds everything, from every kind of Workspace.
func TestACopyFromADiskThatCannotLockOpensAndHoldsEverything(t *testing.T) {
	workspaces := testenv.ExistingWorkspaces("../../../fixtures")
	for _, name := range slices.Sorted(maps.Keys(workspaces)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := workspaces[name](t)
			before := testenv.RecordBefore(t, root)
			t.Cleanup(store.SimulateDiskWithoutLocks(root))

			if s, err := store.OpenWorkspace(root); !errors.Is(err, store.ErrCannotLock) {
				_ = s.Close()
				t.Fatalf("OpenWorkspace = %v, want ErrCannotLock", err)
			}
			testenv.RequireUnchanged(t, root, before.State)
			if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
				t.Errorf("a refused open saved %v", backups)
			}

			copied := filepath.Join(t.TempDir(), "copy")
			if err := os.CopyFS(copied, os.DirFS(root)); err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(copied)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(); err != nil {
				t.Error(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			// The first open of the copy backs it up before changing anything, and that backup
			// restores to every record and file the Workspace had.
			testenv.RequireOneFullBackup(t, copied, before)
		})
	}
}
