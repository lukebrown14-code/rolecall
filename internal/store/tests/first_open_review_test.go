package store_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// copyOf is a copy of the fixture Workspace name, with nothing beside it.
func copyOf(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(filepath.Join(firstOpenFixtures, name))); err != nil {
		t.Fatal(err)
	}
	return root
}

const (
	// lastRelease is the Workspace of the last release before V1, whose database this build
	// does not upgrade.
	lastRelease = "v0.12-workspace"
	lastSent    = "jobs/SWE/ironbark-energy-software-engineer-grid-systems-2026-09-29/sent/resume.md"
	handEdited  = "# Edited by hand after it was sent\n"
)

var oldReleases = []string{"old-releases/v0.7.4", "old-releases/v0.8.0", "old-releases/v0.9.0", "old-releases/v0.10.1", "v0.11-workspace"}

func putText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func onlyBackup(t *testing.T, root string) string {
	t.Helper()
	backups := testenv.BackupsBeside(t, root)
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want 1", backups)
	}
	return backups[0]
}

func TestEveryOldReleaseIsBackedUpInFullAndRestores(t *testing.T) {
	for _, name := range oldReleases {
		t.Run(name, func(t *testing.T) {
			root := copyOf(t, name)
			putText(t, filepath.Join(root, "extra.txt"), "the Owner's own")
			before := testenv.RecordBefore(t, root)
			openAndClose(t, root)
			testenv.RequireFullBackup(t, root, onlyBackup(t, root), before)
		})
	}
}

// A setting of the Owner's, whatever its name, is not Rolecall's record of the first open.
func TestNoSettingStandsInForTheFirstOpen(t *testing.T) {
	const imitation = `{"rolecall":"first-open","example":true}`
	t.Run("imported from workspace.json", func(t *testing.T) {
		root := copyOf(t, "old-releases/v0.7.4")
		settings := filepath.Join(root, "workspace.json")
		putText(t, settings, strings.Replace(fileText(t, settings), "{", `{"first_open":`+imitation+`,`, 1))
		openAndClose(t, root)
		onlyBackup(t, root)
	})
	t.Run("in the database", func(t *testing.T) {
		root := copyOf(t, lastRelease)
		db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec("INSERT INTO preferences VALUES('first_open',?)", imitation)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if err != nil {
			t.Fatal(err)
		}
		before := testenv.RecordBefore(t, root)
		openAndClose(t, root)
		testenv.RequireFullBackup(t, root, onlyBackup(t, root), before)
	})
}

// The release before this one opens a Workspace whose files have drifted from its records,
// so this one does too, with a backup of them as they are.
func TestAWorkspaceWithAHandEditedSentFileOpensWithAFaithfulBackup(t *testing.T) {
	root := copyOf(t, lastRelease)
	putText(t, filepath.Join(root, lastSent), handEdited)
	before := testenv.RecordBefore(t, root)
	s := openAndClose(t, root)
	backup := onlyBackup(t, root)
	if got := fileText(t, filepath.Join(backup, lastSent)); got != handEdited {
		t.Errorf("backup holds %q", got)
	}
	testenv.RequireFullBackup(t, root, backup, before)
	// An ordinary backup stays strict.
	if err := s.Backup(filepath.Join(t.TempDir(), "ordinary")); err == nil {
		t.Error("an ordinary backup accepted a changed sent file")
	}
	// Damage to the as-found backup itself is still noticed.
	putText(t, filepath.Join(backup, lastSent), "damaged")
	if err := store.RestoreBackup(backup, filepath.Join(t.TempDir(), "restored")); err == nil {
		t.Error("restored a damaged backup")
	}
}

func TestAMissingDocumentVersionDoesNotLockTheOwnerOut(t *testing.T) {
	root := copyOf(t, lastRelease)
	versions, err := filepath.Glob(filepath.Join(root, ".versions", "*", "*"))
	if err != nil || len(versions) == 0 {
		t.Fatal(versions, err)
	}
	for _, version := range versions {
		if err := os.Remove(version); err != nil {
			t.Fatal(err)
		}
	}
	before := testenv.RecordBefore(t, root)
	openAndClose(t, root)
	testenv.RequireFullBackup(t, root, onlyBackup(t, root), before)
}

// An upgrade needs records that check out, as it did before.
func TestAnUpgradeStillRefusesAHandEditedSentFile(t *testing.T) {
	root := copyOf(t, "old-releases/v0.10.1")
	sent, err := filepath.Glob(filepath.Join(root, "jobs", "*", "*", "sent", "resume.md"))
	if err != nil || len(sent) == 0 {
		t.Fatal(sent, err)
	}
	putText(t, sent[0], handEdited)
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("upgraded records that disagree with the files")
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

func TestTheOwnersOwnFilesAreBackedUpAndRestored(t *testing.T) {
	for _, name := range []string{lastRelease, "old-releases/v0.10.1"} {
		t.Run(name, func(t *testing.T) {
			root := copyOf(t, name)
			putText(t, filepath.Join(root, "extra.txt"), "extra")
			putText(t, filepath.Join(root, "mine", "note.txt"), "note")
			openAndClose(t, root)
			backup := onlyBackup(t, root)
			restored := filepath.Join(t.TempDir(), "restored")
			if err := store.RestoreBackup(backup, restored); err != nil {
				t.Fatal(err)
			}
			for file, want := range map[string]string{"extra.txt": "extra", "mine/note.txt": "note"} {
				if got := fileText(t, filepath.Join(restored, file)); got != want {
					t.Errorf("restored %s = %q", file, got)
				}
			}
			putText(t, filepath.Join(backup, "extra.txt"), "damaged")
			if err := store.RestoreBackup(backup, filepath.Join(t.TempDir(), "again")); err == nil {
				t.Error("restored a damaged backup")
			}
		})
	}
}

func TestAFailingImportKeepsOneCopyOfTheSameFiles(t *testing.T) {
	root := copyOf(t, "old-releases/v0.7.4")
	records, err := filepath.Glob(filepath.Join(root, "jobs", "*", "*", "meta.yml"))
	if err != nil || len(records) == 0 {
		t.Fatal(records, err)
	}
	putText(t, records[0], "title: [broken\n")
	fail := func() {
		t.Helper()
		if s, err := store.OpenWorkspace(root); err == nil {
			_ = s.Close()
			t.Fatal("imported a broken record")
		}
	}
	fail()
	first := onlyBackup(t, root)
	fail()
	fail()
	if again := onlyBackup(t, root); again != first {
		t.Errorf("backup = %s, want %s", again, first)
	}
	// Changed since, so the earlier copy no longer holds it. Neither is removed.
	putText(t, filepath.Join(root, "extra.txt"), "new")
	fail()
	if backups := testenv.BackupsBeside(t, root); len(backups) != 2 || backups[0] != first {
		t.Errorf("backups = %v", backups)
	}
}

// The release before this one opens such a folder, but nothing says its other files are
// Rolecall's, so they are not copied.
func TestAFolderNotKnownToBeAWorkspaceHasOnlyItsPartsCopied(t *testing.T) {
	root := filepath.Join(t.TempDir(), "folder")
	putText(t, filepath.Join(root, "workspace.json"), "{}\n")
	putText(t, filepath.Join(root, "private.txt"), "not Rolecall's")
	putText(t, filepath.Join(root, "papers", "tax.txt"), "not Rolecall's")
	openAndClose(t, root)
	backup := onlyBackup(t, root)
	if got := fileText(t, filepath.Join(backup, "workspace.json")); got != "{}\n" {
		t.Errorf("workspace.json = %q", got)
	}
	for _, private := range []string{"private.txt", "papers"} {
		if _, err := os.Lstat(filepath.Join(backup, private)); !os.IsNotExist(err) {
			t.Errorf("%s was copied: %v", private, err)
		}
	}
}

// Neither stops the release before this one opening the Workspace.
func TestALinkOrAnUnreadableFileOfTheOwnersDoesNotLockThemOut(t *testing.T) {
	t.Run("a link among the parts", func(t *testing.T) {
		root := copyOf(t, lastRelease)
		if err := os.Symlink("general.md", filepath.Join(root, "cv", "linked.md")); err != nil {
			t.Skip("this system makes no symbolic links:", err)
		}
		openAndClose(t, root)
		restored := filepath.Join(t.TempDir(), "restored")
		if err := store.RestoreBackup(onlyBackup(t, root), restored); err != nil {
			t.Fatal(err)
		}
		if to, err := os.Readlink(filepath.Join(restored, "cv", "linked.md")); err != nil || to != "general.md" {
			t.Errorf("link = %q, %v", to, err)
		}
	})
	t.Run("an unreadable file", func(t *testing.T) {
		root := copyOf(t, lastRelease)
		locked := filepath.Join(root, "locked.txt")
		putText(t, locked, "no")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(locked); err == nil {
			t.Skip("this user can read it all the same")
		}
		s := openAndClose(t, root)
		onlyBackup(t, root)
		if missed := s.FirstOpenBackup().NotHeld; len(missed) != 1 || missed[0].Path != "locked.txt" {
			t.Errorf("missed = %v", missed)
		}
	})
}
