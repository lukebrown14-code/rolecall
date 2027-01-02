package store_test

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// saveBackup opens root and saves a backup of it in a new folder.
func saveBackup(t *testing.T, root string) (backup, note string) {
	t.Helper()
	s := openAndClose(t, root)
	backup = filepath.Join(t.TempDir(), "saved")
	said, err := s.BackupReport(backup)
	if err != nil {
		t.Fatal(err)
	}
	return backup, said.String()
}

func TestSaveBackupHoldsEveryFileOfTheWorkspace(t *testing.T) {
	root := copyOf(t, lastRelease)
	owners := map[string]string{
		"certificates/first-aid.pdf":   "%PDF-1.4 a fictional certificate",
		"notes to self.txt":            "mine",
		".git/config":                  "[core]\n",
		"rolecall-backup-files.txt":    "left by a copy of an earlier backup",
		"unapplied-sqlite-journal.bin": "also left by one",
	}
	for name, text := range owners {
		putText(t, filepath.Join(root, filepath.FromSlash(name)), text)
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Rolecall's own, which a backup leaves out on purpose.
	putText(t, filepath.Join(root, ".rolecall-privacy-seen.json"), "{}")
	backup, note := saveBackup(t, root)
	if note != "" {
		t.Errorf("note = %q, want none", note)
	}
	report, err := store.RestoreBackupReport(backup, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.NotHeld)+len(report.Unlisted)+len(report.Missing)+len(report.Changed) > 0 {
		t.Errorf("report = %+v, want nothing missing", report)
	}
	restored := filepath.Join(t.TempDir(), "again")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	for name, want := range owners {
		if got := fileText(t, filepath.Join(restored, filepath.FromSlash(name))); got != want {
			t.Errorf("restored %s = %q, want %q", name, got, want)
		}
	}
	if info, err := os.Stat(filepath.Join(restored, "empty")); err != nil || !info.IsDir() {
		t.Errorf("the empty folder was not restored: %v", err)
	}
	for _, left := range []string{".rolecall-privacy-seen.json"} {
		if _, err := os.Lstat(filepath.Join(restored, left)); !os.IsNotExist(err) {
			t.Errorf("%s was restored: %v", left, err)
		}
	}
}

func TestSaveBackupRefusesAFolderInsideTheWorkspace(t *testing.T) {
	root := copyOf(t, lastRelease)
	s := openAndClose(t, root)
	for name, dest := range map[string]string{
		"at its root": filepath.Join(root, "backup"),
		"deeper":      filepath.Join(root, "profile", "backup"),
	} {
		_, err := s.BackupReport(dest)
		if err == nil || !strings.Contains(err.Error(), "outside the Workspace") {
			t.Errorf("%s: %v, want a refusal that says where to save", name, err)
		}
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			t.Errorf("%s: something was made: %v", name, err)
		}
	}
}

// unzipped is the backup an earlier build saved, kept as testdata/backups/<name>.zip.
func unzipped(t *testing.T, name string) string {
	t.Helper()
	archive, err := zip.OpenReader(filepath.Join("testdata", "backups", name+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archive.Close() }()
	backup := t.TempDir()
	if err := os.CopyFS(backup, archive); err != nil {
		t.Fatal(err)
	}
	return backup
}

// Each was saved by the build it is named after, from a copy of a fixture Workspace. Those of
// the first open and of an update also held certificate.txt, an Owner's own.
func TestRestoreAcceptsTheBackupsOfEarlierBuilds(t *testing.T) {
	for name, owners := range map[string]bool{
		"v0.12-saved":            false,
		"v1-e985e12a-saved":      false,
		"v1-e985e12a-first-open": true,
		"v1-e985e12a-update":     true,
	} {
		t.Run(name, func(t *testing.T) {
			restored := filepath.Join(t.TempDir(), "restored")
			report, err := store.RestoreBackupReport(unzipped(t, name), restored)
			if err != nil {
				t.Fatal(err)
			}
			if note := report.Note(); strings.Contains(note, "Not restored") || strings.Contains(note, "missing") {
				t.Errorf("note = %q", note)
			}
			if _, err := os.Stat(filepath.Join(restored, "certificate.txt")); (err == nil) != owners {
				t.Errorf("certificate.txt: %v", err)
			}
			openAndClose(t, restored)
		})
	}
}

func TestRestoreSaysWhatWasAlreadyMissing(t *testing.T) {
	root := copyOf(t, lastRelease)
	sent, err := filepath.Glob(filepath.Join(root, "jobs", "*", "*", "sent", "out", "*.pdf"))
	if err != nil || len(sent) == 0 {
		t.Fatal(sent, err)
	}
	gone, err := filepath.Rel(root, sent[0])
	if err != nil {
		t.Fatal(err)
	}
	gone = filepath.ToSlash(gone)
	if err := os.Remove(sent[0]); err != nil {
		t.Fatal(err)
	}
	putText(t, filepath.Join(root, lastSent), handEdited)
	// The first open keeps a Workspace as it found it, faults and all.
	openAndClose(t, root)
	report, err := store.RestoreBackupReport(onlyBackup(t, root), filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	changed := filepath.ToSlash(lastSent)
	if !slices.Equal(report.Missing, []string{gone}) || !slices.Equal(report.Changed, []string{changed}) {
		t.Errorf("missing = %q, changed = %q", report.Missing, report.Changed)
	}
	note := report.Note()
	for _, want := range []string{"Missing from where Rolecall had recorded them", gone, "Not as Rolecall had recorded them", changed} {
		if !strings.Contains(note, want) {
			t.Errorf("note = %q, want %q", note, want)
		}
	}
}

func TestRestoringAnUpdateBackupDoesNotWarnOfItsOwnMark(t *testing.T) {
	root := copyOf(t, lastRelease)
	s := openAndClose(t, root)
	if _, err := s.BackupForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}
	found, err := filepath.Glob(root + "-backup-update-*")
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	restore := func() store.RestoreReport {
		t.Helper()
		report, err := store.RestoreBackupReport(found[0], filepath.Join(t.TempDir(), "restored"))
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	if report := restore(); len(report.Unlisted) > 0 || strings.Contains(report.Note(), "rolecall-update-backup.txt") {
		t.Errorf("note = %q", report.Note())
	}
	// What someone else put there is still named, under that name too.
	putText(t, filepath.Join(found[0], "added.txt"), "added")
	putText(t, filepath.Join(found[0], "rolecall-update-backup.txt"), "not Rolecall's mark")
	if got := restore().Unlisted; !slices.Equal(got, []string{"added.txt", "rolecall-update-backup.txt"}) {
		t.Errorf("unlisted = %q", got)
	}
}

// Rolecall gives these names to files at the top of a backup or a Workspace. An Owner's file
// with one is in the backup, comes back, and leaves a Workspace that opens.
func TestAnOwnersFileWithAReservedNameComesBack(t *testing.T) {
	const seal = "rolecall-backup.sha256"
	for _, name := range []string{
		seal, seal + "/inside.txt", "rolecall-backup-files.txt", "rolecall-backup-names.txt",
		"rolecall-update-backup.txt", "unapplied-sqlite-journal.bin", ".rolecall-lock", ".rolecall-update-use",
	} {
		for _, kind := range []string{"save", "update"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				t.Parallel()
				root := copyOf(t, lastRelease)
				s := openAndClose(t, root)
				// A copy of a backup's own seal is the likeliest file of that name.
				const mine = "Rolecall backup v1 0000\n"
				putText(t, filepath.Join(root, filepath.FromSlash(name)), mine)
				backup := filepath.Join(t.TempDir(), "saved")
				if kind == "save" {
					if err := s.Backup(backup); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := s.BackupForUpdate(t.Context()); err != nil {
						t.Fatal(err)
					}
					found, err := filepath.Glob(root + "-backup-update-*")
					if err != nil || len(found) != 1 {
						t.Fatal(found, err)
					}
					backup = found[0]
				}
				if _, err := store.OpenWorkspace(backup); err == nil {
					t.Error("the backup folder opened")
				}
				restored := filepath.Join(t.TempDir(), "restored")
				report, err := store.RestoreBackupReport(backup, restored)
				if err != nil {
					t.Fatal(err)
				}
				at := name
				if top, _, _ := strings.Cut(name, "/"); top == seal {
					at = strings.Replace(name, seal, seal+".yours", 1)
					if !strings.Contains(report.Note(), seal+" was restored as "+seal+".yours") {
						t.Errorf("note = %q", report.Note())
					}
				}
				again, err := store.OpenWorkspace(restored)
				if err != nil {
					t.Fatalf("open what was restored: %v", err)
				}
				defer func() { _ = again.Close() }()
				if got := fileText(t, filepath.Join(restored, filepath.FromSlash(at))); got != mine {
					t.Errorf("%s = %q", at, got)
				}
			})
		}
	}
}

func TestEveryFileThatIsNotHeldIsNamed(t *testing.T) {
	root := copyOf(t, lastRelease)
	s := openAndClose(t, root)
	elsewhere := t.TempDir()
	var names []string
	for i := range 25 {
		names = append(names, fmt.Sprintf("link-%02d", i))
		if err := os.Symlink(elsewhere, filepath.Join(root, names[i])); err != nil {
			t.Skip("no links on this system", err)
		}
	}
	backup := filepath.Join(t.TempDir(), "saved")
	saved, err := s.BackupReport(backup)
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.RestoreBackupReport(backup, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if !strings.Contains(saved.String(), name+" (") {
			t.Errorf("Save backup does not name %s: %q", name, saved)
		}
		if !strings.Contains(report.Note(), name+" (") {
			t.Errorf("restore does not name %s: %q", name, report.Note())
		}
	}
}

// Only the whole of an update backup's mark is taken for one.
func TestANoteNamedLikeTheUpdateMarkIsReportedAtRestore(t *testing.T) {
	root := copyOf(t, lastRelease)
	backup, _ := saveBackup(t, root)
	putText(t, filepath.Join(backup, "rolecall-update-backup.txt"), "Rolecall update backup v2\nmy note about it\n")
	report, err := store.RestoreBackupReport(backup, filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(report.Unlisted, []string{"rolecall-update-backup.txt"}) {
		t.Errorf("unlisted = %q", report.Unlisted)
	}
}

func TestAFolderTakenForABackupSaysWhatToDoInEitherCase(t *testing.T) {
	root := copyOf(t, lastRelease)
	openAndClose(t, root)
	putText(t, filepath.Join(root, "rolecall-backup.sha256"), "mine")
	s, err := store.OpenWorkspace(root)
	if err == nil {
		_ = s.Close()
		t.Fatal("opened")
	}
	for _, want := range []string{"rolecall-backup.sha256", "restore this backup to a new Workspace", "Create new Workspace",
		"Settings → Backup and export → Restore a copy", "Settings → Folders and editor → Switch Workspace", "file of your own, rename it"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

func TestALinkFollowsTheOwnersFileThatRestoreRenames(t *testing.T) {
	root := copyOf(t, lastRelease)
	s := openAndClose(t, root)
	putText(t, filepath.Join(root, "rolecall-backup.sha256"), "mine")
	putText(t, filepath.Join(root, "notes", "keep.txt"), "also mine")
	for link, target := range map[string]string{"sums": "rolecall-backup.sha256", "notes/sums": "../rolecall-backup.sha256"} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Skip("no links on this system", err)
		}
	}
	backup := filepath.Join(t.TempDir(), "saved")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"sums", "notes/sums"} {
		if got := fileText(t, filepath.Join(restored, filepath.FromSlash(link))); got != "mine" {
			t.Errorf("%s = %q", link, got)
		}
	}
}

// The link reaches the Owner's file through a link to the folder it is in.
func TestALinkThroughALinkedFolderFollowsTheFileThatRestoreRenames(t *testing.T) {
	root := copyOf(t, lastRelease)
	s := openAndClose(t, root)
	putText(t, filepath.Join(root, "rolecall-backup.sha256"), "mine")
	putText(t, filepath.Join(root, "docs", "rolecall-backup.sha256"), "another")
	links := map[string]string{
		"docs/parent": "..", "docs/via-parent": "parent/rolecall-backup.sha256", "docs/twice": "via-parent",
		"docs/there-and-back": "parent/docs/parent/rolecall-backup.sha256", "docs/beside": "parent/docs/rolecall-backup.sha256",
	}
	for link, target := range links {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Skip("no links on this system", err)
		}
	}
	backup := filepath.Join(t.TempDir(), "saved")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	for link, want := range map[string]string{"via-parent": "mine", "twice": "mine", "there-and-back": "mine", "beside": "another"} {
		if got := fileText(t, filepath.Join(restored, "docs", link)); got != want {
			t.Errorf("docs/%s = %q, want %q", link, got, want)
		}
	}
}
