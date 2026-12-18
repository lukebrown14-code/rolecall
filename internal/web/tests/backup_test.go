package web_test

import (
	"os"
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
