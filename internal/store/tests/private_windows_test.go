package store_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A second Windows account can read nothing of a new, upgraded or restored Workspace, its backups
// or the settings, even in a folder that everyone can read.
func TestWindowsAnotherAccountCanReadNothing(t *testing.T) {
	asOther := testenv.AnotherAccount(t)
	base := t.TempDir()
	testenv.SetAccess(t, base, "D:P(A;OICI;FA;;;"+testenv.Me(t)+")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FR;;;WD)")

	upgraded := filepath.Join(base, "upgraded")
	if err := os.CopyFS(upgraded, os.DirFS(testenv.BeforeV1Workspace(t, "../../../fixtures"))); err != nil {
		t.Fatal(err)
	}
	// Moved in, so it keeps the list it had.
	moved := filepath.Join(upgraded, "jobs", "moved.pdf")
	outside := filepath.Join(base, "moved.pdf")
	control := filepath.Join(base, "control.txt")
	// An earlier release's import that a crash stopped.
	left := filepath.Join(upgraded, ".rolecall-import-123456", "rolecall.sqlite")
	if err := os.Mkdir(filepath.Dir(left), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, control, left} {
		if err := os.WriteFile(path, []byte("fictional"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(outside, moved); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{control, moved, left, filepath.Join(upgraded, "rolecall.sqlite")} {
		if err := asOther(path); err != nil {
			t.Fatalf("the test proves nothing: the second account cannot read %s to begin with: %v", path, err)
		}
	}

	s := openNoted(t, upgraded)
	notes := s.NewPrivacyNotes()
	oneNote(t, notes, "no longer can") // the folder let everyone in
	if strings.Contains(strings.Join(notes, ""), "Administrators") {
		t.Errorf("notes = %q", notes)
	}
	backup, restored, fresh := filepath.Join(base, "backup"), filepath.Join(base, "restored"), filepath.Join(base, "fresh")
	if note, err := s.BackupReport(backup); err != nil || note.String() != "" {
		t.Fatalf("backup: %q, %v", note, err)
	}
	if report, err := store.RestoreBackupReport(backup, restored); err != nil || report.Exposed != "" {
		t.Fatalf("restore: %q, %v", report.Exposed, err)
	}
	if err := store.InitializeStarterWorkspace(fresh); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(base, "home", ".config", "rolecall", "config.toml")
	if _, err := config.Patch(settings, "workspace", upgraded); err != nil {
		t.Fatal(err)
	}

	beside := testenv.BackupsBeside(t, upgraded)
	if len(beside) != 1 {
		t.Fatalf("backups beside the Workspace = %q", beside)
	}
	for _, root := range []string{upgraded, beside[0], backup, restored, fresh, filepath.Dir(settings)} {
		read := 0
		err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err // the Owner must be able to read all of it
			}
			read++
			if err := asOther(path); !os.IsPermission(err) {
				t.Errorf("the second account opens %s: %v", strings.TrimPrefix(path, base), err)
			}
			return nil
		})
		if err != nil || read < 2 {
			t.Errorf("%s: %d files and folders, %v", root, read, err)
		}
	}
	if err := asOther(control); err != nil {
		t.Errorf("the second account can no longer read the control file: %v", err)
	}
}

// Windows gives a user's own folders to the user, the system and the administrators.
func TestWindowsAnOrdinaryFolderOpensWithoutANotice(t *testing.T) {
	base := t.TempDir()
	testenv.SetAccess(t, base, "D:P(A;OICI;FA;;;"+testenv.Me(t)+")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	root := filepath.Join(base, "workspace")
	if err := os.CopyFS(root, os.DirFS(testenv.BeforeV1Workspace(t, "../../../fixtures"))); err != nil {
		t.Fatal(err)
	}
	before := testenv.Access(t, root)
	if notes := openNoted(t, root).PrivacyNotes(); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	if after := testenv.Access(t, root); after != before {
		t.Errorf("list = %s, want %s", after, before)
	}
}

// A junction needs no permission to make, and leads to a folder that is not Rolecall's.
func TestWindowsAJunctionAmongWhatWasLeftIsNotFollowed(t *testing.T) {
	base := t.TempDir()
	mine := "D:P(A;OICI;FA;;;" + testenv.Me(t) + ")(A;OICI;FA;;;SY)"
	testenv.SetAccess(t, base, mine)
	root, outside := filepath.Join(base, "workspace"), filepath.Join(base, "outside")
	if err := os.CopyFS(root, os.DirFS(restartDatabase(t))); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, ".rolecall-import-8")
	for _, dir := range []string{outside, stage} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(outside, "rolecall.sqlite")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The folder is private, so that a look through the junction would find nothing to say.
	testenv.SetAccess(t, file, "D:P(A;;FA;;;"+testenv.Me(t)+")(A;;FR;;;WD)")
	testenv.SetAccess(t, stage, mine+"(A;OICI;FR;;;WD)")
	for _, path := range []string{filepath.Join(root, ".rolecall-import-7"), filepath.Join(stage, "jobs")} {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, outside).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
	}
	paths := []string{outside, file, stage}
	var before []string
	for _, path := range paths {
		before = append(before, testenv.Access(t, path))
	}
	oneNote(t, openNoted(t, root).PrivacyNotes(), ": .rolecall-import-7, .rolecall-import-8.")
	for i, path := range paths {
		if after := testenv.Access(t, path); after != before[i] {
			t.Errorf("%s: list = %s, want %s", filepath.Base(path), after, before[i])
		}
	}
}

// A file's mode does not show who else was let in, so the access list is looked at too.
func TestWindowsADismissedLeftoverWhoseAccessChangesIsSaidAgain(t *testing.T) {
	mine := "(A;OICI;FA;;;" + testenv.Me(t) + ")(A;OICI;FA;;;SY)"
	for name, part := range map[string]string{"the folder": "", "a file in it": "rolecall.sqlite", "a folder in it": "profile"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			testenv.SetAccess(t, base, "D:P"+mine)
			root := filepath.Join(base, "workspace")
			if err := os.CopyFS(root, os.DirFS(restartDatabase(t))); err != nil {
				t.Fatal(err)
			}
			left := filepath.Join(base, ".rolecall-retiring-6") // named even when private
			writeLeftover(t, filepath.Join(left, "rolecall.sqlite"))
			writeLeftover(t, filepath.Join(left, "profile", "resume.md"))
			gotIt(t, root)
			if note := shown(t, root); note != "" {
				t.Fatalf("said again before any change: %s", note)
			}
			testenv.SetAccess(t, filepath.Join(left, part), "D:P"+mine+"(A;OICI;FR;;;WD)")
			if shown(t, root) == "" {
				t.Error("not said again")
			}
		})
	}
}
