package store_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// stoppedAfterItsBackup is a Workspace whose import stopped, and the backup saved before it.
func stoppedAfterItsBackup(t *testing.T) (root, backup string) {
	t.Helper()
	root = copyOf(t, beforeV08)
	putText(t, firstMatch(t, root, "jobs/*/*/meta.yml"), "title: [broken\n")
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("imported a broken record")
	}
	return root, onlyBackup(t, root)
}

// A retry uses an earlier backup only when a restore would accept it and no one else can read
// it. Otherwise it saves another, and leaves the earlier one as it is.
func TestARetryPassesOverABackupThatIsNotSound(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, backup string){
		"seal is not one": func(t *testing.T, backup string) {
			putText(t, filepath.Join(backup, backupSeal), "not a seal\n")
		},
		"seal is of other files": func(t *testing.T, backup string) {
			putText(t, filepath.Join(backup, backupSeal), strings.Repeat("0", 64)+"\n")
		},
		"seal is gone": func(t *testing.T, backup string) {
			if err := os.Remove(filepath.Join(backup, backupSeal)); err != nil {
				t.Fatal(err)
			}
		},
		"file is damaged": func(t *testing.T, backup string) {
			putText(t, filepath.Join(backup, "workspace.json"), "{}")
		},
		"folder can be read by others": func(t *testing.T, backup string) {
			loosen(t, backup, 0o755)
		},
		"file can be read by others": func(t *testing.T, backup string) {
			loosen(t, filepath.Join(backup, "workspace.json"), 0o644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, backup := stoppedAfterItsBackup(t)
			spoil(t, backup)
			was, modes := contents(t, backup), modesOf(t, backup)
			if s, err := store.OpenWorkspace(root); err == nil {
				_ = s.Close()
				t.Fatal("imported a broken record")
			}
			backups := testenv.BackupsBeside(t, root)
			if len(backups) != 2 {
				t.Fatalf("backups = %v, want 2", backups)
			}
			i := slices.IndexFunc(backups, func(b string) bool { return filepath.Base(b) != filepath.Base(backup) })
			if _, err := restoreOf(t, backups[i]); err != nil {
				t.Error(err)
			}
			for path, mode := range modesOf(t, backups[i]) {
				if mode.Perm()&0o077 != 0 && mode&fs.ModeSymlink == 0 && runtime.GOOS != "windows" {
					t.Errorf("%s has mode %v", path, mode)
				}
			}
			if changed := missing(was, contents(t, backup)); len(changed) > 0 {
				t.Errorf("changed %q in the earlier backup", changed)
			}
			for path, mode := range modesOf(t, backup) {
				if modes[path] != mode {
					t.Errorf("changed the mode of %s in the earlier backup", path)
				}
			}
		})
	}
}

func loosen(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func modesOf(t *testing.T, root string) map[string]fs.FileMode {
	t.Helper()
	modes := map[string]fs.FileMode{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		modes[path] = info.Mode()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return modes
}

// Reusing a backup that holds a database leaves no files of SQLite's beside it.
func TestReusingABackupChangesNothingInIt(t *testing.T) {
	root := copyOf(t, lastRelease)
	path := filepath.Join(root, database)
	unopened := fileText(t, path)
	openAndClose(t, root)
	backup := onlyBackup(t, root)
	names := func() []string {
		entries, err := os.ReadDir(backup)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, entry := range entries {
			found = append(found, entry.Name())
		}
		return found
	}
	was := names()
	putText(t, path, unopened) // so that the next open is a first one too
	openAndClose(t, root)
	if onlyBackup(t, root) != backup {
		t.Error("saved another backup")
	}
	if now := names(); !slices.Equal(was, now) {
		t.Errorf("the backup held %q, and now %q", was, now)
	}
}

// However long the path to the Workspace, the first open either saves a backup that restores,
// or refuses, says why, and leaves nothing behind.
func TestALongPathGivesABackupThatRestoresOrARefusal(t *testing.T) {
	const deepest = 4096 // the longest path Linux takes, with its closing zero
	if runtime.GOOS != "linux" {
		t.Skip("lengths here are those of Linux")
	}
	var refused, saved atomic.Int32
	t.Run("each", func(t *testing.T) {
		for _, name := range []string{lastRelease, beforeV08} {
			// How far each length is from that at which the longest path in the copy no longer fits.
			for spare := 0; spare <= 70; spare += 10 {
				t.Run(fmt.Sprintf("%s/%d to spare", name, spare), func(t *testing.T) {
					t.Parallel()
					root := copyOf(t, name)
					// Folders made one inside another, for the path of a file in them to be as long as
					// it can be. They are the Owner's own.
					base := filepath.Join(root, "deep")
					if err := os.Mkdir(base, 0o700); err != nil {
						t.Fatal(err)
					}
					for left := deepest - 1 - spare - len(base); left > 1; left = deepest - 1 - spare - len(base) {
						part := strings.Repeat("d", min(200, left-1))
						if left-1-len(part) == 1 {
							part = part[1:]
						}
						base = filepath.Join(base, part)
						if err := os.Mkdir(base, 0o700); err != nil {
							t.Fatal(spare, len(base), err)
						}
					}
					s, err := store.OpenWorkspace(root)
					if err != nil {
						refused.Add(1)
						for _, want := range []string{"too long", "shorter", "Nothing was changed"} {
							if !strings.Contains(err.Error(), want) {
								t.Errorf("%s, %d to spare: %v does not say %q", name, spare, err, want)
							}
						}
						if left := testenv.BackupsBeside(t, root); len(left) != 0 {
							t.Errorf("%s, %d to spare: refused, and left %q", name, spare, left)
						}
						if entries, err := os.ReadDir(filepath.Dir(root)); err != nil || len(entries) != 1 {
							t.Errorf("%s, %d to spare: refused, and left %v, %v", name, spare, entries, err)
						}
						return
					}
					saved.Add(1)
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					if err := store.RestoreBackup(onlyBackup(t, root), filepath.Join(filepath.Dir(root), "r")); err != nil {
						t.Errorf("%s, %d to spare: %.300v", name, spare, err)
					}
				})
			}
		}
	})
	if refused.Load() == 0 || saved.Load() == 0 {
		t.Errorf("refused %d and saved %d, want some of each", refused.Load(), saved.Load())
	}
}

// SQLite takes shorter paths than the system does. One that opens has a backup that restores.
func TestALongWayToTheWorkspaceGivesABackupThatRestores(t *testing.T) {
	for _, name := range []string{lastRelease, beforeV08} {
		for length := 400; length <= 520; length += 15 {
			t.Run(fmt.Sprintf("%s/%d", name, length), func(t *testing.T) {
				t.Parallel()
				parent := t.TempDir()
				for left := length - len(parent); left > 1; left = length - len(parent) {
					parent = filepath.Join(parent, strings.Repeat("p", min(200, left-1)))
				}
				root := filepath.Join(parent, "workspace")
				if err := os.CopyFS(root, os.DirFS(filepath.Join(firstOpenFixtures, name))); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					s, err := store.OpenWorkspace(root)
					if err != nil {
						t.Logf("%s, %d: %.200v", name, length, err)
						break
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					if err := store.RestoreBackup(onlyBackup(t, root), filepath.Join(t.TempDir(), "r")); err != nil {
						t.Errorf("%s, %d: %.300v", name, length, err)
					}
				}
				if n := len(testenv.BackupsBeside(t, root)); n > 1 {
					t.Errorf("%s, %d: %d backups", name, length, n)
				}
			})
		}
	}
}

// An import checks its database with a copy whose path is no longer than the import's own, so a
// Workspace deep in other folders opens, backs up and restores as it did in the last release.
func TestAnImportWorksAsDeepAsInTheLastRelease(t *testing.T) {
	testenv.SkipOnWindows(t, "the length here is the longest path that SQLite takes on Linux and macOS")
	const length = 455                                // with the import's folder and file names, just under SQLite's 512
	parent, err := filepath.EvalSymlinks(t.TempDir()) // SQLite counts what a link leads to
	if err != nil {
		t.Fatal(err)
	}
	for left := length - len("/workspace") - len(parent); left > 1; left = length - len("/workspace") - len(parent) {
		parent = filepath.Join(parent, strings.Repeat("p", min(200, left-1)))
	}
	root := filepath.Join(parent, "workspace")
	if err := os.CopyFS(root, os.DirFS(filepath.Join(firstOpenFixtures, beforeV08))); err != nil {
		t.Fatal(err)
	}
	s := openWorkspace(t, root)
	beside := filepath.Join(parent, "mybackup1")
	if err := s.Backup(beside); err != nil {
		t.Fatal(err)
	}
	for i, backup := range []string{onlyBackup(t, root), beside} {
		for _, dest := range []string{
			filepath.Join(t.TempDir(), "r"),
			filepath.Join(parent, fmt.Sprintf("restored%d", i)),
		} {
			if err := store.RestoreBackup(backup, dest); err != nil {
				t.Fatal(err)
			}
			openAndClose(t, dest)
		}
	}
}
