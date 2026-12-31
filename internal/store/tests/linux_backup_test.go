package store_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// fixtures/linux-backup was saved by Save backup on Linux, from a copy of the fictional
// fixtures/restart-workspace. Restored on any system, Windows included, everything is there
// with the bytes, line endings and times it had.
func TestABackupSavedOnLinuxRestoresFully(t *testing.T) {
	backup := filepath.Join(t.TempDir(), "backup")
	if err := os.CopyFS(backup, os.DirFS("../../../fixtures/linux-backup")); err != nil {
		t.Fatal(err)
	}
	saved := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	files := map[string][]byte{}
	err := filepath.WalkDir(backup, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(backup, path)
		if err != nil {
			return err
		}
		if files[rel], err = os.ReadFile(path); err != nil {
			return err
		}
		return os.Chtimes(path, saved, saved)
	})
	if err != nil {
		t.Fatal(err)
	}
	// What says it is a backup, and the database, which is checked by its records below.
	delete(files, "rolecall-backup.sha256")
	delete(files, "rolecall.sqlite")

	dest := filepath.Join(t.TempDir(), "restored")
	report, err := store.RestoreBackupReport(backup, dest)
	if err != nil {
		t.Fatal(err)
	}
	if note := report.Note(); note != "" {
		t.Errorf("note = %q, want none", note)
	}
	for name, want := range files {
		at := filepath.Join(dest, name)
		got, err := os.ReadFile(at)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
			continue
		}
		info, err := os.Stat(at)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(saved) {
			t.Errorf("%s is dated %v, want %v", name, info.ModTime(), saved)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s can be read by others: %v", name, info.Mode())
		}
	}
	crlf, err := os.ReadFile(filepath.Join(dest, "profile", "written-on-windows.md"))
	if err != nil || string(crlf) != "Line one\r\nLine two\r\n" {
		t.Errorf("line endings: %q, %v", crlf, err)
	}
	s, err := store.OpenWorkspace(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	apps, err := s.Scan()
	if err != nil || len(apps) != 1 || apps[0].Malformed != nil {
		t.Errorf("Applications = %+v, %v", apps, err)
	}
}
