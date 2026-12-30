package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// These say what Rolecall does with Windows's access lists, with a stand-in for them. The lists
// themselves are tested on Windows, in private_windows_test.go and internal/private.

func openNoted(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func oneNote(t *testing.T, notes []string, want string) {
	t.Helper()
	if len(notes) != 1 || !strings.Contains(notes[0], want) {
		t.Errorf("notes = %q, want one with %q", notes, want)
	}
}

func TestOpeningMakesOnlyRolecallsFilesPrivate(t *testing.T) {
	root := restartDatabase(t)
	for _, name := range []string{"holiday.jpg", "Rolecall talk.pptx", ".meta-family", ".rolecall-talk/slides.md", ".git/config", ".previous/old.md"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fictional"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	s := openNoted(t, root)
	if notes := s.PrivacyNotes(); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Folders, real) {
		t.Errorf("the Workspace folder is not among %q", k.Folders)
	}
	for _, name := range []string{"rolecall.sqlite", "jobs", "jobs/SWE", ".rolecall-original", ".previous/old.md"} {
		if !slices.Contains(k.Insides, filepath.Join(real, filepath.FromSlash(name))) {
			t.Errorf("%s was left as it was", name)
		}
	}
	for _, path := range k.Insides {
		if strings.Contains(path, "holiday") || strings.Contains(path, "talk") || strings.Contains(path, "family") || strings.Contains(path, ".git"+string(filepath.Separator)) {
			t.Errorf("%s is the Owner's own", path)
		}
	}
}

func TestADiskWithoutPermissionsIsNotedOnce(t *testing.T) {
	root := restartDatabase(t)
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrNoPermissions})
	s := openNoted(t, root)
	oneNote(t, s.NewPrivacyNotes(), "FAT or exFAT")
	if err := s.DismissPrivacyNotes(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openNoted(t, root)
	if again := s.NewPrivacyNotes(); len(again) != 0 {
		t.Errorf("noted again: %q", again)
	}
	oneNote(t, s.PrivacyNotes(), "FAT or exFAT") // Settings still says it
}

func TestAFailureToMakeItPrivateIsNotedUntilItIsPutRight(t *testing.T) {
	root := restartDatabase(t)
	refused := &os.PathError{Op: "open", Path: filepath.Join(root, "jobs", "Secret Employer"), Err: errors.New("Access is denied.")}
	for name, k := range map[string]*testenv.Keeper{
		"folder": {Err: refused},
		"files":  {InsideErr: refused},
		"other":  {Err: private.ErrOtherAccount},
	} {
		t.Run(name, func(t *testing.T) {
			testenv.UseKeeper(t, k)
			for range 2 {
				s := openNoted(t, root)
				notes := s.NewPrivacyNotes()
				want := "Access is denied"
				if name == "other" {
					want = "another Windows account"
				}
				oneNote(t, notes, want)
				if strings.Contains(strings.Join(notes, ""), "Secret Employer") {
					t.Errorf("a note names a file, which an AI client may read: %q", notes)
				}
				if err := s.DismissPrivacyNotes(); err != nil {
					t.Fatal(err)
				}
				if left := s.NewPrivacyNotes(); len(left) != 0 {
					t.Errorf("still shown after dismissing it: %q", left)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestTheOwnerIsToldWhoWasShutOut(t *testing.T) {
	root := restartDatabase(t)
	testenv.UseKeeper(t, &testenv.Keeper{Closed: []string{`HOME-PC\Sam`}})
	notes := openNoted(t, root).NewPrivacyNotes()
	oneNote(t, notes, `HOME-PC\Sam`)
	oneNote(t, notes, "each time it opens the Workspace")
	oneNote(t, notes, "an exported copy")
	if strings.Count(notes[0], "Sam") != 1 {
		t.Errorf("each file names them again: %q", notes)
	}
}

func TestAnAccountThatCannotBeLookedUpIsSaidOnce(t *testing.T) {
	root := restartDatabase(t)
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrUnknownAccount, InsideErr: private.ErrUnknownAccount})
	oneNote(t, openNoted(t, root).NewPrivacyNotes(), "This Workspace could not be confirmed as private")
}

// An import copies the records to temporary folders, which a crash can leave.
func TestImportStagesArePrivateBeforeTheyAreFilled(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(root, restartFolder, ".previous", "resume.md") // becomes a Document version
	if err := os.MkdirAll(filepath.Dir(previous), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(previous, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	openNoted(t, root)
	for _, stage := range []string{".rolecall-import-", ".rolecall-versions-", ".rolecall-check-", ".rolecall-copy-"} {
		if !slices.ContainsFunc(k.Folders, func(path string) bool { return strings.HasPrefix(filepath.Base(path), stage) }) {
			t.Errorf("%s… is not among %q", stage, k.Folders)
		}
	}
	if len(k.Filled) != 0 {
		t.Errorf("filled before they were private: %q", k.Filled)
	}
}

// A copy is private before anything is in it, and one that cannot be is kept and said to be open.
func TestNewWorkspacesAndCopiesArePrivateFromTheStart(t *testing.T) {
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	dir := t.TempDir()
	root, backup := filepath.Join(dir, "new"), filepath.Join(dir, "backup")
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(k.Folders, root) {
		t.Errorf("a new Workspace is not among %q", k.Folders)
	}
	s := openNoted(t, root)
	before := len(k.Folders)
	if note, err := s.BackupReport(backup); err != nil || note != "" {
		t.Fatalf("backup: %q, %v", note, err)
	}
	report, err := store.RestoreBackupReport(backup, filepath.Join(dir, "restored"))
	if err != nil || report.Exposed != "" {
		t.Fatalf("restore: %q, %v", report.Exposed, err)
	}
	if made := len(k.Folders) - before; made != 2 {
		t.Errorf("%d copies were made private, want the backup and the restored Workspace", made)
	}
	if len(k.Filled) != 0 {
		t.Errorf("filled before they were private: %q", k.Filled)
	}

	k.Err = private.ErrNoPermissions
	if note, err := s.BackupReport(filepath.Join(dir, "open")); err != nil || !strings.Contains(note, "This backup") {
		t.Errorf("backup: %q, %v", note, err)
	}
	report, err = store.RestoreBackupReport(backup, filepath.Join(dir, "open-restored"))
	if err != nil || !strings.Contains(report.Note(), "The restored Workspace") {
		t.Errorf("restore: %q, %v", report.Note(), err)
	}
}

func TestTheFirstOpenBackupSaysWhenOthersCanReadIt(t *testing.T) {
	refused := &os.PathError{Op: "open", Path: "x", Err: errors.New("Access is denied.")}
	testenv.UseKeeper(t, &testenv.Keeper{Err: refused})
	root := testenv.BeforeV1Workspace(t, "../../../fixtures")
	notes := strings.Join(openNoted(t, root).NewPrivacyNotes(), "\n")
	for _, want := range []string{"This Workspace could not be made private", "The backup Rolecall saved beside this Workspace could not be made private"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	if n := len(testenv.BackupsBeside(t, root)); n != 1 {
		t.Errorf("%d backups", n)
	}
}
