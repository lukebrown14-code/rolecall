package screens_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The Owner is told where the backup from before the first open is: a notice until they
// dismiss it, and Settings › Backup and export after that.
func TestTheOwnerIsToldWhereTheFirstOpenBackupIs(t *testing.T) {
	t.Parallel()
	root := testenv.BeforeV1Workspace(t, "../../../../fixtures")
	r := startIn(t, root)
	backups := testenv.BackupsBeside(t, root)
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	name := filepath.Base(backups[0])
	owner := signedInMover(t, r, root)
	if body := owner.get("/today"); !strings.Contains(body, "first-backup-notice") || !strings.Contains(body, name) {
		t.Fatal("Today does not say where the backup is")
	}
	owner.post("/backup-notice/dismiss", url.Values{})
	if body := owner.get("/today"); strings.Contains(body, name) {
		t.Error("the notice is back after dismissing it")
	}
	if body := owner.get("/settings?page=backup-and-export"); !strings.Contains(body, name) {
		t.Error("Settings does not say where the backup is")
	}
}

// The notice stays true once the backup is gone.
func TestTheNoticeSaysWhenTheBackupIsGone(t *testing.T) {
	t.Parallel()
	root := testenv.BeforeV1Workspace(t, "../../../../fixtures")
	r := startIn(t, root)
	owner := signedInMover(t, r, root)
	if err := os.Rename(testenv.BackupsBeside(t, root)[0], filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{"/today", "/settings?page=backup-and-export"} {
		says(t, owner.get(page), "The backup is not there now")
	}
}

func TestTheNoticeNamesWhatTheBackupDoesNotHold(t *testing.T) {
	t.Parallel()
	root := testenv.BeforeV1Workspace(t, "../../../../fixtures")
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "papers")); err != nil {
		t.Skip("this system makes no symbolic links:", err)
	}
	r := startIn(t, root)
	owner := signedInMover(t, r, root)
	for _, page := range []string{"/today", "/settings?page=backup-and-export"} {
		says(t, owner.get(page), "does not hold these in full", "<code>papers</code>", "not what it leads to")
	}
}

func TestTheNoticeNamesAFileThatDiffers(t *testing.T) {
	t.Parallel()
	root := testenv.BeforeV1Workspace(t, "../../../../fixtures")
	const sent = "jobs/SWE/ironbark-energy-software-engineer-grid-systems-2026-09-29/sent/resume.md"
	writeFile(t, filepath.Join(root, sent), "# Edited by hand\n")
	r := startIn(t, root)
	owner := signedInMover(t, r, root)
	for _, page := range []string{"/today", "/settings?page=backup-and-export"} {
		says(t, owner.get(page), sent, "did not match what Rolecall had recorded", "as it was found")
	}
}
