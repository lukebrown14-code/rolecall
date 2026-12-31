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
	for _, name := range []string{".rolecall-update-use", ".rolecall-update-id"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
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
	for _, name := range []string{"rolecall.sqlite", "jobs", "jobs/SWE", ".rolecall-update-use", ".rolecall-update-id", ".rolecall-original", ".previous/old.md"} {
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
func TestImportStagesArePrivateFromTheStart(t *testing.T) {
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
	for _, stage := range []string{".rolecall-import-", ".rolecall-versions-", ".rolecall-db-", ".rolecall-copy-"} {
		if !slices.ContainsFunc(k.NewFolders, func(path string) bool { return strings.HasPrefix(filepath.Base(path), stage) }) {
			t.Errorf("%s… is not among %q", stage, k.NewFolders)
		}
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
	if !slices.Contains(k.NewFolders, root) {
		t.Errorf("a new Workspace is not among %q", k.NewFolders)
	}
	s := openNoted(t, root)
	before := len(k.NewFolders)
	if note, err := s.BackupReport(backup); err != nil || note.String() != "" {
		t.Fatalf("backup: %q, %v", note, err)
	}
	report, err := store.RestoreBackupReport(backup, filepath.Join(dir, "restored"))
	if err != nil || report.Exposed != "" {
		t.Fatalf("restore: %q, %v", report.Exposed, err)
	}
	if made := len(k.NewFolders) - before; made != 2 {
		t.Errorf("%d copies were made private, want the backup and the restored Workspace", made)
	}

	k.Err = private.ErrNoPermissions
	if note, err := s.BackupReport(filepath.Join(dir, "open")); err != nil || !strings.Contains(note.String(), "This backup") {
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

// SQLite puts the records it replaces in a journal in the Workspace folder, so the folder is private
// before anything is written there. Until the backup is saved nothing is changed.
func TestTheWorkspaceIsPrivateAfterTheBackupAndBeforeTheUpgrade(t *testing.T) {
	const upgraded = 3
	version := func(root string) byte {
		b, err := os.ReadFile(filepath.Join(root, "rolecall.sqlite"))
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return b[63] // the end of SQLite's user_version
	}
	for name, was := range map[string]byte{"v0.10.1": 2, "v0.7.4": 0} { // to upgrade, and to import
		t.Run(name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(dir, "workspace")
			if err := os.CopyFS(root, os.DirFS("../../../fixtures/old-releases/"+name)); err != nil {
				t.Fatal(err)
			}
			looked := false
			testenv.UseKeeper(t, &testenv.Keeper{Before: func(path string) {
				if path != root || looked {
					return
				}
				looked = true
				if got := version(root); got != was {
					t.Errorf("the database is at version %d by then, want %d", got, was)
				}
				if n := len(testenv.BackupsBeside(t, root)); n != 1 {
					t.Errorf("%d backups by then, want 1", n)
				}
			}})
			openNoted(t, root)
			if got := version(root); !looked || got < upgraded {
				t.Errorf("looked %v, version %d after", looked, got)
			}
		})
	}
}

// What a crash of an earlier release left was made as open as the folder around it.
func TestWhatAnEarlierReleaseLeftIsMadePrivate(t *testing.T) {
	root, err := filepath.EvalSymlinks(restartDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	ours := []string{".rolecall-import-123456/rolecall.sqlite", ".rolecall-import-123456/jobs/SWE/role/meta.yml",
		".rolecall-versions-7/.versions/1/abc", ".rolecall-db-42/rolecall.sqlite-journal", ".meta-99"}
	// Each has something of the wrong name, type or kind of folder.
	unsure := []string{".meta-5/a.txt", ".rolecall-db-2/rolecall.sqlite/personal.txt", ".rolecall-db-3/jobs/a.md",
		".rolecall-import-55/desktop.ini", ".rolecall-import-55/rolecall.sqlite", ".rolecall-import-66",
		".rolecall-versions-4/.versions", ".rolecall-versions-5/rolecall.sqlite"}
	theirs := []string{".rolecall-import-notes/rolecall.sqlite", ".meta-99.txt"}
	for _, name := range slices.Concat(ours, unsure, theirs) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("fictional"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{Tight: true}) // the folder's own list says nothing of what is in it
	notes := openNoted(t, root).PrivacyNotes()
	for _, name := range append(ours, ".rolecall-import-123456") {
		if !slices.Contains(k.Insides, filepath.Join(root, filepath.FromSlash(name))) {
			t.Errorf("%s was left as it was", name)
		}
	}
	for _, name := range slices.Concat(unsure, theirs) {
		top, _, _ := strings.Cut(name, "/")
		if slices.ContainsFunc(k.Insides, func(path string) bool {
			return path == filepath.Join(root, top) || strings.HasPrefix(path, filepath.Join(root, top)+string(filepath.Separator))
		}) {
			t.Errorf("%s was changed", top)
		}
	}
	oneNote(t, notes, ": .meta-5, .rolecall-db-2, .rolecall-db-3, .rolecall-import-55, .rolecall-import-66, .rolecall-versions-4, .rolecall-versions-5.")
}

// A link with the name of a temporary folder, or in one, leads to something of the Owner's.
func TestALinkAmongWhatWasLeftIsNotFollowed(t *testing.T) {
	root, err := filepath.EvalSymlinks(restartDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := errors.Join(os.WriteFile(filepath.Join(outside, "rolecall.sqlite"), nil, 0o600),
		os.Mkdir(filepath.Join(root, ".rolecall-import-8"), 0o700)); err != nil {
		t.Fatal(err)
	}
	links := []string{".rolecall-import-7", ".rolecall-import-8/jobs", "../.rolecall-copy-9"}
	for _, link := range links {
		if err := os.Symlink(outside, filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Skip("this system makes no symbolic links:", err)
		}
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{Tight: true})
	oneNote(t, openNoted(t, root).PrivacyNotes(), ": .rolecall-copy-9, .rolecall-import-7, .rolecall-import-8.")
	if len(k.Looked) != 0 {
		t.Errorf("looked where a link leads: %q", k.Looked)
	}
	for _, path := range k.Insides {
		if strings.Contains(path, ".rolecall-import-") {
			t.Errorf("%s was changed", path)
		}
	}
}

// What is in use comes first, and what was left cannot stop it.
func TestWhatWasLeftDoesNotStopTheRest(t *testing.T) {
	root, err := filepath.EvalSymlinks(restartDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(root, ".meta-99")
	if err := os.WriteFile(left, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{Refuse: func(path string) error {
		if path == left {
			return private.ErrRules
		}
		return nil
	}})
	oneNote(t, openNoted(t, root).PrivacyNotes(), "affected: 1.")
	if database := slices.Index(k.Insides, filepath.Join(root, "rolecall.sqlite")); database < 0 || database > slices.Index(k.Insides, left) {
		t.Errorf("made private in the order %q", k.Insides)
	}
}

// An unfinished copy beside the Workspace may be of another one, so it is only named.
func TestAnOpenCopyBesideTheWorkspaceIsNamed(t *testing.T) {
	for name, tight := range map[string]bool{"open": false, "private": true} {
		t.Run(name, func(t *testing.T) {
			root := restartDatabase(t)
			if err := os.Mkdir(filepath.Join(filepath.Dir(root), ".rolecall-copy-5"), 0o700); err != nil {
				t.Fatal(err)
			}
			k := testenv.UseKeeper(t, &testenv.Keeper{Tight: tight})
			notes := openNoted(t, root).PrivacyNotes()
			if tight && len(notes) != 0 {
				t.Errorf("notes = %q", notes)
			} else if !tight {
				oneNote(t, notes, ": .rolecall-copy-5.")
			}
			if slices.ContainsFunc(slices.Concat(k.Folders, k.Insides), func(path string) bool { return strings.Contains(path, "-copy-") }) {
				t.Error("it was changed")
			}
		})
	}
}

// A folder picked by mistake is not a Workspace, and stays as others use it.
func TestAFolderThatIsNoWorkspaceIsLeftAsItIs(t *testing.T) {
	for name, settings := range map[string]string{"no records": "", "broken": "{", "another program's": `{"tracks": "none of ours"}`, "of another shape": `["a"]`} {
		t.Run(name, func(t *testing.T) {
			k := testenv.UseKeeper(t, &testenv.Keeper{})
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "holiday.jpg"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if settings != "" {
				if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(settings), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.OpenWorkspace(root); err == nil {
				t.Fatal("it opened")
			}
			if changed := slices.Concat(k.Folders, k.Insides); len(changed) != 0 {
				t.Errorf("changed %q", changed)
			}
			if _, err := os.Lstat(filepath.Join(root, ".rolecall-lock")); settings == "" && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a lock file was left: %v", err)
			}
		})
	}
}

func TestANewLockFileIsPrivateFromTheStart(t *testing.T) {
	root := restartDatabase(t)
	if err := os.Remove(filepath.Join(root, ".rolecall-lock")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	openNoted(t, root)
	if !slices.ContainsFunc(k.NewFiles, func(path string) bool { return filepath.Base(path) == ".rolecall-lock" }) {
		t.Errorf("made private = %q", k.NewFiles)
	}
}

// A crash while an old update backup was removed leaves it in a folder beside the Workspace. Nobody
// has looked at what is in it, so it is named even when the folder itself is private.
func TestARetiringBackupLeftBesideTheWorkspaceIsNamed(t *testing.T) {
	root := restartDatabase(t)
	left := filepath.Join(filepath.Dir(root), ".rolecall-retiring-6")
	if err := os.MkdirAll(filepath.Join(left, "001-backup-update-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{Tight: true})
	oneNote(t, openNoted(t, root).PrivacyNotes(), ": .rolecall-retiring-6.")
	if slices.ContainsFunc(slices.Concat(k.Folders, k.Insides), func(path string) bool { return strings.Contains(path, "-retiring-") }) {
		t.Error("it was changed")
	}
}

func TestUpdateBackupsArePrivateFromTheStart(t *testing.T) {
	s := openNoted(t, restartDatabase(t))
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	made := func(name string) bool {
		return slices.ContainsFunc(k.NewFolders, func(path string) bool { return strings.HasPrefix(filepath.Base(path), name) })
	}
	for range 4 { // one more than are kept
		if _, err := s.BackupForUpdate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".rolecall-copy-", ".rolecall-retiring-"} {
		if !made(name) {
			t.Errorf("%s… is not among %q", name, k.NewFolders)
		}
	}
	if notes := s.PrivacyNotes(); len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	k.NewErr = private.ErrRules
	if _, err := s.BackupForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}
	oneNote(t, s.PrivacyNotes(), "The backup Rolecall saved beside this Workspace could not be made private")
}
