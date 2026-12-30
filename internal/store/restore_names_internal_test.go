package store

import (
	"bytes"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// asWindows makes a restore keep to what Windows can hold, on every system.
func asWindows(t *testing.T) {
	t.Helper()
	was := windowsNames
	windowsNames = true
	t.Cleanup(func() { windowsNames = was })
}

func TestRestoreNames(t *testing.T) {
	asWindows(t)
	got := restoreNames([]string{
		"profile", "profile/CON", "profile/nul.md", "profile/a:b.md", "profile/a_b.md", `profile/q?"<>|*\.md`,
		"profile/trail.", "profile/space ", "profile/Case.md", "profile/case.md",
		"jobs", "jobs/x:y", "jobs/x:y/ad.md",
	})
	want := map[string]string{
		"profile": "profile", "profile/CON": "profile/CON_", "profile/nul.md": "profile/nul_.md",
		"profile/a_b.md": "profile/a_b.md", "profile/a:b.md": "profile/a_b-2.md",
		`profile/q?"<>|*\.md`: "profile/q_______.md",
		"profile/trail.":      "profile/trail_", "profile/space ": "profile/space_",
		"profile/Case.md": "profile/Case.md", "profile/case.md": "profile/case-2.md",
		"jobs": "jobs", "jobs/x:y": "jobs/x_y", "jobs/x:y/ad.md": "jobs/x_y/ad.md",
	}
	if !maps.Equal(got, want) {
		t.Errorf("restoreNames = %q, want %q", got, want)
	}
}

// linuxBackup is a backup as one saved on Linux and copied to this computer: odd files are
// added under the names it holds them by, sql runs on its database, and it is sealed again.
func linuxBackup(t *testing.T, odd map[string]string, sql ...string) string {
	t.Helper()
	root, backup := filepath.Join(t.TempDir(), "ws"), filepath.Join(t.TempDir(), "backup")
	if err := InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.Backup(backup), s.Close()); err != nil {
		t.Fatal(err)
	}
	db, err := workspaceDB(backup)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range sql {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := workspaceFiles(backup, "", sealedNames...)
	if err != nil {
		t.Fatal(err)
	}
	sealed := map[string][32]byte{}
	maps.Copy(sealed, files)
	for _, name := range slices.Sorted(maps.Keys(odd)) {
		at := storedPath(backup, name)
		if err := os.MkdirAll(at[:strings.LastIndexByte(at, filepath.Separator)], 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(odd[name]), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
		if err := os.Chtimes(at, when, when); err != nil {
			t.Fatal(err)
		}
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			sealed[filepath.FromSlash(dir)+string(filepath.Separator)] = [32]byte{}
		}
		sum, err := copyHashed(at, "", &durableBatch{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := hex.DecodeString(sum)
		if err != nil {
			t.Fatal(err)
		}
		sealed[filepath.FromSlash(name)] = [32]byte(b)
	}
	if err := os.WriteFile(filepath.Join(backup, backupSeal), []byte(backupDigest(sealed)), 0o600); err != nil {
		t.Fatal(err)
	}
	return backup
}

func TestRestoreKeepsNamesThatWindowsCannotHold(t *testing.T) {
	odd := map[string]string{
		"profile/CON": "device\r\n", "profile/a:b.md": "colon\n",
		"profile/trail.": "dot", "profile/plain.md": "Line one\r\nLine two\n",
	}
	want := map[string]string{
		"profile/CON_": "device\r\n", "profile/a_b.md": "colon\n",
		"profile/trail_": "dot", "profile/plain.md": "Line one\r\nLine two\n",
	}
	if runtime.GOOS != "windows" { // no Windows folder holds both
		odd["profile/Case.md"], odd["profile/case.md"] = "upper", "lower"
		want["profile/Case.md"], want["profile/case-2.md"] = "upper", "lower"
	}
	asWindows(t)
	backup := linuxBackup(t, odd)
	dest := filepath.Join(t.TempDir(), "restored")
	report, err := RestoreBackupReport(backup, dest)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range want {
		at := filepath.Join(dest, filepath.FromSlash(name))
		got, err := os.ReadFile(at)
		if err != nil || !bytes.Equal(got, []byte(text)) {
			t.Errorf("%s = %q, %v; want %q", name, got, err, text)
			continue
		}
		info, err := os.Stat(at)
		if err != nil {
			t.Fatal(err)
		}
		if info.ModTime().Unix() != time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC).Unix() {
			t.Errorf("%s was changed at %v, not when it was saved", name, info.ModTime())
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != privateFileMode {
			t.Errorf("%s has mode %v", name, info.Mode())
		}
	}
	for _, old := range []string{"profile/CON as profile/CON_", "profile/a:b.md as profile/a_b.md", "profile/trail. as profile/trail_"} {
		if !strings.Contains(report.Note(), old) {
			t.Errorf("the note %q does not say %q", report.Note(), old)
		}
	}
	if _, err := RestoreBackupReport(backup, filepath.Join(t.TempDir(), "again")); err != nil {
		t.Errorf("the backup no longer restores: %v", err)
	}
}

func TestRestoreRefusesWhenRecordsPointAtARenamedName(t *testing.T) {
	asWindows(t)
	backup := linuxBackup(t, map[string]string{"jobs/Go: Backend/acme-2026-01-01/ad.md": "ad"},
		"INSERT INTO tracks(name,position) VALUES('Go: Backend',90)",
		`INSERT INTO applications(folder,track_id,title,company)
		 SELECT 'jobs/Go: Backend/acme-2026-01-01',id,'Engineer','Acme' FROM tracks WHERE name='Go: Backend'`)
	parent := t.TempDir()
	_, err := RestoreBackupReport(backup, filepath.Join(parent, "restored"))
	if !errors.Is(err, ErrRecordedName) || !strings.Contains(err.Error(), "jobs/Go: Backend") ||
		!strings.Contains(err.Error(), "Rename") {
		t.Fatalf("err = %v", err)
	}
	if left, _ := os.ReadDir(parent); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// A Windows disk keeps a name WSL wrote with "a:b" in it as other characters, and a backup
// saved by the Windows app is sealed with those. It restores as it is.
func TestRestoreOfABackupSavedOnWindowsKeepsTheNamesWSLWrote(t *testing.T) {
	asWindows(t)
	const name = "profile/ab.md"
	backup := linuxBackup(t, map[string]string{name: "colon"})
	dest := filepath.Join(t.TempDir(), "restored")
	report, err := RestoreBackupReport(backup, dest)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name))); err != nil || string(got) != "colon" {
		t.Errorf("%s = %q, %v", name, got, err)
	}
	if len(report.Renamed) != 0 {
		t.Errorf("renamed %v", report.Renamed)
	}
}
