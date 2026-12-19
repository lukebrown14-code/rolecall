package web_test

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestWorkspaceBackup(t *testing.T) {
	root := restartWorkspace(t)
	s := openProduction(t, root)
	writer := s.KeepingPrevious(nil)
	write := func(text string) {
		t.Helper()
		if err := writer.WriteDocument(filepath.Join(root, "jobs", restartID), "resume.md", []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	write("second")
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	write("later")
	dest := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	recovered := openProduction(t, dest)
	folder := filepath.Join(dest, "jobs", restartID)
	apps, err := recovered.Scan()
	if err != nil || len(apps) != 1 || apps[0].Folder != folder {
		t.Fatal(apps, err)
	}
	history, err := recovered.DocumentHistory(folder, "resume.md")
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	old, err := recovered.ReadDocumentVersion(folder, "resume.md", history[1].ID)
	if err != nil || string(old) != "first" || restartFile(t, folder, "resume.md") != "second" {
		t.Fatal(string(old), err)
	}
}

func TestWorkspaceBackupDamage(t *testing.T) {
	root := restartWorkspace(t)
	s := openProduction(t, root)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(backup, restartMeta), "damaged")
	dest := filepath.Join(t.TempDir(), "restored")
	for _, path := range []string{dest, root} {
		if err := store.RestoreBackup(backup, path); err == nil {
			t.Fatalf("accepted damaged backup at %s", path)
		}
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("published partial restore")
	}
	if apps, err := s.Scan(); err != nil || len(apps) != 1 || apps[0].Company != "Fern Systems" {
		t.Fatal(apps, err)
	}
}

func TestWorkspaceBackupDesktop(t *testing.T) {
	root := restartWorkspace(t)
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.get("/settings?group=This%20machine"), "/settings/backup", "/settings/restore", "unencrypted")
	backup := filepath.Join(t.TempDir(), "backup")
	dest := filepath.Join(t.TempDir(), "new workspace")
	says(t, desktop.post("/settings/backup", url.Values{"destination": {backup}}), "Backup saved")
	restore := func(path string) string {
		return desktop.post("/settings/restore", url.Values{"source": {backup}, "destination": {path}})
	}
	says(t, restore(filepath.Join(root, "nested")), "outside")
	says(t, restore(dest), "Restored")
	if apps, err := openProduction(t, dest).Scan(); err != nil || len(apps) != 1 {
		t.Fatal(apps, err)
	}
}

func TestWorkspaceBackupRecoveryCommand(t *testing.T) {
	s := openProduction(t, restartWorkspace(t))
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "new workspace")
	cmd := exec.CommandContext(t.Context(), build(t), "restore", backup, dest)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if apps, err := openProduction(t, dest).Scan(); err != nil || len(apps) != 1 {
		t.Fatal(apps, err)
	}
}

func TestWorkspaceBackupSentCopies(t *testing.T) {
	root := restartWorkspace(t)
	sent := filepath.Join("jobs", restartID, "sent", "resume.md")
	put(t, filepath.Join(root, sent), "submitted")
	s := openProduction(t, root)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, sent), "changed")
	dest := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	if got := restartFile(t, dest, sent); got != "submitted" {
		t.Fatal(got)
	}
	if err := s.Backup(filepath.Join(t.TempDir(), "damaged")); err == nil {
		t.Fatal("backed up a modified submission")
	}
}
