package store

import (
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// What an update must never do: lose the Owner's records or files.

func backupsOf(t *testing.T, root string) []string {
	t.Helper()
	found, err := filepath.Glob(root + "-backup-v*")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func ownerFiles(t *testing.T, root string) map[string][sha256.Size]byte {
	t.Helper()
	files := map[string][sha256.Size]byte{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Base(path) == lockFile {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if matched, _ := filepath.Match(databaseName+"*", rel); matched {
			return nil
		}
		data, err := os.ReadFile(path)
		files[rel] = sha256.Sum256(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Upgrading each earlier shape keeps every Owner file, and first saves a backup that
// restores at the version the database had.
func TestAnUpgradeBacksUpAndKeepsEveryFile(t *testing.T) {
	t.Parallel()
	for name, shape := range map[string][]string{
		"f10a597": shapeF10a597, "before settings": shapeBeforeSettings,
		"before events": shapeBeforeEvents, "narrow history": shapeNarrowHistory,
	} {
		t.Run(name, func(t *testing.T) {
			root := currentDatabase(t)
			execAll(t, root, shape...)
			before := ownerFiles(t, root)
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			after := ownerFiles(t, root)
			for file, sum := range before {
				if after[file] != sum {
					t.Errorf("upgrade changed or removed %s", file)
				}
			}
			backups := backupsOf(t, root)
			if len(backups) != 1 {
				t.Fatalf("backups = %v, want 1", backups)
			}
			restored := filepath.Join(t.TempDir(), "restored")
			if err = RestoreBackup(backups[0], restored); err != nil {
				t.Fatal(err)
			}
			if v := versionOf(t, restored); v != 1 {
				t.Errorf("backup version = %d, want 1", v)
			}
		})
	}
}

func TestACurrentDatabaseIsNotBackedUp(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if backups := backupsOf(t, root); len(backups) != 0 {
		t.Errorf("backups = %v", backups)
	}
}

// Without a backup there is no upgrade: here a link among the managed files stops it.
func TestAFailedBackupStopsTheUpgrade(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	execAll(t, root, shapeF10a597...)
	if err := os.MkdirAll(filepath.Join(root, "cv"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "cv", "linked")); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("upgraded without a backup")
	}
	if v := versionOf(t, root); v != 1 {
		t.Errorf("version = %d, want 1", v)
	}
}

// installAs makes the store believe it runs from executable under a new temporary folder.
func installAs(t *testing.T, executable string) string {
	t.Helper()
	prefix := t.TempDir()
	path := filepath.Join(prefix, executable)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	previous := executablePath
	executablePath = func() (string, error) { return path, nil }
	t.Cleanup(func() { executablePath = previous })
	return prefix
}

func TestTheProgramFolderHoldsNoWorkspace(t *testing.T) {
	for executable, program := range map[string]string{
		"share/rolecall/rolecall":              "share/rolecall",
		"Rolecall.app/Contents/MacOS/rolecall": "Rolecall.app",
	} {
		t.Run(program, func(t *testing.T) {
			source := currentDatabase(t)
			folder := filepath.Join(installAs(t, executable), program)
			inside := filepath.Join(folder, "mine")
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(folder, link); err != nil {
				t.Fatal(err)
			}
			for _, root := range []string{folder, inside, filepath.Join(link, "mine")} {
				if err := InitializeStarterWorkspace(root); !errors.Is(err, ErrInProgramFolder) {
					t.Errorf("create %s: %v", root, err)
				}
			}
			s, err := OpenWorkspace(source)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			if err := s.Backup(inside); !errors.Is(err, ErrInProgramFolder) {
				t.Errorf("backup: %v", err)
			}
			if err := os.CopyFS(inside, os.DirFS(source)); err != nil {
				t.Fatal(err)
			}
			if opened, err := OpenWorkspace(inside); !errors.Is(err, ErrInProgramFolder) {
				if opened != nil {
					_ = opened.Close()
				}
				t.Errorf("open: %v", err)
			}
		})
	}
}

func TestABuildFromSourceHasNoProgramFolder(t *testing.T) {
	root := filepath.Join(installAs(t, "repo/rolecall"), "repo", "demo")
	if err := InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
}

// The first open of a database that also needs upgrading saves one backup, not one for each
// reason, and a failed backup is not recorded as a first open.
func TestAFirstOpenThatUpgradesSavesOneBackup(t *testing.T) {
	t.Parallel()
	root := currentDatabase(t)
	execAll(t, root, shapeF10a597...)
	execAll(t, root, "PRAGMA application_id=0")
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	path := s.FirstOpenBackup().Backup
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if backups := backupsOf(t, root); len(backups) != 1 || filepath.Base(backups[0]) != filepath.Base(path) {
		t.Errorf("backups = %v, recorded %q", backups, path)
	}
}
