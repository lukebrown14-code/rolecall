package testenv_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The first-open tests are only as good as BackupProblem, so these give it a good backup of
// each kind of Workspace, then damage it in ways that would lose the Owner's data.
func TestBackupProblemAcceptsAFullBackupAndRejectsADamagedOne(t *testing.T) {
	const fixtures = "../../../fixtures"
	cv := filepath.Join("cv", "general.md")
	link := func(t *testing.T, make func(string, string) error, root, backup string) {
		t.Helper()
		if err := os.Remove(filepath.Join(backup, cv)); err != nil {
			t.Fatal(err)
		}
		if err := make(filepath.Join(root, cv), filepath.Join(backup, cv)); err != nil {
			t.Fatal(err)
		}
	}
	damages := map[string]struct {
		do   func(t *testing.T, root, backup string)
		want string
	}{
		"none": {func(*testing.T, string, string) {}, ""},
		"missing CV": {func(t *testing.T, _, backup string) {
			if err := os.Remove(filepath.Join(backup, cv)); err != nil {
				t.Fatal(err)
			}
		}, cv + " is missing"},
		"CV hard-linked to the live one": {func(t *testing.T, root, backup string) {
			link(t, os.Link, root, backup)
		}, "after the live Workspace was edited: backup: " + cv + " is different"},
	}
	kinds := map[string]struct {
		workspace func(testing.TB, string) string
		backUp    func(t *testing.T, root, backup string)
	}{
		// Opened once first: #521 may record the first open in the database, and that is not damage.
		"last release before V1": {func(t testing.TB, fixtures string) string {
			root := testenv.BeforeV1Workspace(t, fixtures)
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			return root
		}, func(t *testing.T, root, backup string) {
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if err := s.Backup(backup); err != nil {
				t.Fatal(err)
			}
		}},
		"before the database": {testenv.BeforeDatabaseWorkspace, func(t *testing.T, root, backup string) {
			if err := os.CopyFS(backup, os.DirFS(root)); err != nil {
				t.Fatal(err)
			}
		}},
	}
	check := func(t *testing.T, kind string, do func(t *testing.T, root, backup string), want string) {
		t.Helper()
		root := kinds[kind].workspace(t, fixtures)
		before := testenv.RecordBefore(t, root)
		backup := filepath.Join(t.TempDir(), "saved")
		kinds[kind].backUp(t, root, backup)
		do(t, root, backup)
		live := testenv.WorkspaceState(t, root)
		err := testenv.BackupProblem(t, root, backup, before)
		if want == "" && err != nil {
			t.Errorf("rejected a full backup: %v", err)
		} else if want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("problem = %v, want %q", err, want)
		}
		testenv.RequireUnchanged(t, root, live)
	}
	for kind := range kinds {
		for name, damage := range damages {
			t.Run(kind+"/"+name, func(t *testing.T) { check(t, kind, damage.do, damage.want) })
		}
	}
	// Holds every file, but Rolecall takes the empty folder for a finished import and refuses it.
	t.Run("before the database/empty recovery folder", func(t *testing.T) {
		check(t, "before the database", func(t *testing.T, _, backup string) {
			if err := os.Mkdir(filepath.Join(backup, ".rolecall-original"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "open the restored Workspace")
	})
}

func TestDataProblemFindsAChangedRecordAndAChangedFile(t *testing.T) {
	root := testenv.BeforeV1Workspace(t, "../../../fixtures")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	before := testenv.RecordBefore(t, root)
	if err := testenv.DataProblem(t, root, before); err != nil {
		t.Fatalf("an unchanged Workspace: %v", err)
	}
	if err := s.SetSearchRule(store.RuleMaxPostingAge, "41"); err != nil {
		t.Fatal(err)
	}
	if err := testenv.DataProblem(t, root, before); err == nil || !strings.Contains(err.Error(), "records changed") {
		t.Errorf("after a changed record: %v", err)
	}
	before = testenv.RecordBefore(t, root)
	if err := os.WriteFile(filepath.Join(root, "cv", "general.md"), []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := testenv.DataProblem(t, root, before); err == nil || !strings.Contains(err.Error(), "general.md is different") {
		t.Errorf("after a changed file: %v", err)
	}
}

// Any wording that mentions the backup will do, but not the path of the test's own folder.
func TestSaysBackupFailed(t *testing.T) {
	root := filepath.FromSlash("/tmp/TestTheBackup/workspace")
	for told, want := range map[string]bool{
		"could not back up the Workspace":         true,
		"Backup failed: no space left":            true,
		"cannot open " + root + ": not permitted": false,
	} {
		if got := testenv.SaysBackupFailed(told, root); got != want {
			t.Errorf("SaysBackupFailed(%q) = %v, want %v", told, got, want)
		}
	}
}
