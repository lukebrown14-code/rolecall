package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const firstOpenFixtures = "../../../fixtures"

func openAndClose(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// Each program opens its own Store, as here, and the Workspace lock makes them take turns.
func TestProgramsStartingTogetherSaveOneFirstOpenBackup(t *testing.T) {
	// Without it each saves a backup of its own, or stops. Nothing is lost or replaced.
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
	for name, workspace := range testenv.ExistingWorkspaces(firstOpenFixtures) {
		t.Run(name, func(t *testing.T) {
			root := workspace(t)
			before := testenv.RecordBefore(t, root)
			var wg sync.WaitGroup
			for range 3 {
				wg.Go(func() {
					s, err := store.OpenWorkspace(root)
					if err != nil {
						t.Error(err)
						return
					}
					_ = s.Close()
				})
			}
			wg.Wait()
			testenv.RequireOneFullBackup(t, root, before)
		})
	}
}

func TestTheFirstOpenRecordsWhereTheBackupIsUntilDismissed(t *testing.T) {
	for name, workspace := range testenv.ExistingWorkspaces(firstOpenFixtures) {
		t.Run(name, func(t *testing.T) {
			root := workspace(t)
			s := openAndClose(t, root)
			backups := testenv.BackupsBeside(t, root)
			first := s.FirstOpenBackup()
			if len(backups) != 1 || filepath.Base(first.Backup) != filepath.Base(backups[0]) || first.Seen {
				t.Fatalf("FirstOpenBackup = %+v; backups = %v", first, backups)
			}
			if err := s.DismissFirstOpenBackup(); err != nil {
				t.Fatal(err)
			}
			if again := openAndClose(t, root).FirstOpenBackup(); again.Backup != first.Backup || !again.Seen {
				t.Errorf("after dismissing = %+v", again)
			}
		})
	}
}

// A copy from before the database holds the Owner's own files too, and a link outside the
// Workspace's parts stays a link.
func TestTheCopyBeforeAnImportKeepsEverythingInTheFolder(t *testing.T) {
	root := testenv.BeforeDatabaseWorkspace(t, firstOpenFixtures)
	if err := os.MkdirAll(filepath.Join(root, "mine", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mine", "note.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("note.txt", filepath.Join(root, "mine", "link")); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	openAndClose(t, root)
	backups := testenv.BackupsBeside(t, root)
	if len(backups) != 1 || !strings.Contains(backups[0], "-backup-v0-") {
		t.Fatalf("backups = %v", backups)
	}
	if got, err := os.ReadFile(filepath.Join(backups[0], "mine", "note.txt")); err != nil || string(got) != "kept" {
		t.Errorf("note = %q, %v", got, err)
	}
	if to, err := os.Readlink(filepath.Join(backups[0], "mine", "link")); err != nil || to != "note.txt" {
		t.Errorf("link = %q, %v", to, err)
	}
	if info, err := os.Stat(filepath.Join(backups[0], "mine", "empty")); err != nil || !info.IsDir() {
		t.Errorf("empty folder: %v", err)
	}
}

// A link among the parts to somewhere else stops the first open before anything is saved or
// changed: the backup would not hold what it leads to.
func TestALinkAmongTheWorkspacePartsStopsAnImport(t *testing.T) {
	root := testenv.BeforeDatabaseWorkspace(t, firstOpenFixtures)
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "cv", "linked")); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	before := testenv.WorkspaceState(t, filepath.Join(root, "jobs"))
	for range 2 {
		if s, err := store.OpenWorkspace(root); err == nil {
			_ = s.Close()
			t.Fatal("imported a link")
		} else if !strings.Contains(err.Error(), "cv/linked") {
			t.Error(err)
		}
	}
	testenv.RequireUnchanged(t, filepath.Join(root, "jobs"), before)
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

// Nothing but a Workspace is ever copied.
func TestAFolderThatIsNoWorkspaceIsNotCopied(t *testing.T) {
	root := filepath.Join(t.TempDir(), "folder")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("opened an empty folder")
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

// A Workspace Rolecall made has nothing from before it to keep.
func TestANewWorkspaceRecordsThatItNeedsNoBackup(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workspace")
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	if path := openAndClose(t, root).FirstOpenBackup().Backup; path != "" {
		t.Errorf("backup = %q", path)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}
