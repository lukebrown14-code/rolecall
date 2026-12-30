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
			path, seen := s.FirstOpenBackup()
			if len(backups) != 1 || filepath.Base(path) != filepath.Base(backups[0]) || seen {
				t.Fatalf("FirstOpenBackup = %q, %v; backups = %v", path, seen, backups)
			}
			values, _, err := s.SettingValues()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := values["first_open"]; ok {
				t.Error("the record of the first open is read as a setting")
			}
			if err := s.DismissFirstOpenBackup(); err != nil {
				t.Fatal(err)
			}
			if again, seen := openAndClose(t, root).FirstOpenBackup(); again != path || !seen {
				t.Errorf("after dismissing = %q, %v", again, seen)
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

func TestALinkAmongTheWorkspacePartsStopsAnImport(t *testing.T) {
	root := testenv.BeforeDatabaseWorkspace(t, firstOpenFixtures)
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "cv", "linked")); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	before := testenv.WorkspaceState(t, filepath.Join(root, "jobs"))
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("opened without a backup")
	} else if !strings.Contains(err.Error(), "back up") {
		t.Error(err)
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
	if path, _ := openAndClose(t, root).FirstOpenBackup(); path != "" {
		t.Errorf("backup = %q", path)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}
