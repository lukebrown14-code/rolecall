package store_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A recovery folder that is a link, here to the Workspace itself, is refused before anything
// is tidied up in it: the database is the same file by both paths, and has only one name.
func TestARecoveryFolderThatIsALinkCostsNoDatabase(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // links are not made there without a permission
	}
	t.Cleanup(removeSmallWorkspaces)
	for name, to := range map[string]func(root string) string{
		"to the Workspace":              func(string) string { return "." },
		"to the Workspace by full path": func(root string) string { return root },
		"to a folder beside it":         func(root string) string { return filepath.Join(filepath.Dir(root), "beside") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := opening(t, "current", "fresh")
			path, original := filepath.Join(root, "rolecall.sqlite"), filepath.Join(root, ".rolecall-original")
			want := records(t, path)
			if err := os.Mkdir(filepath.Join(filepath.Dir(root), "beside"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(path, filepath.Join(filepath.Dir(root), "beside", "rolecall.sqlite")); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(os.RemoveAll(original), os.Symlink(to(root), original)); err != nil {
				t.Fatal(err)
			}
			if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), ".rolecall-original") || !strings.Contains(err.Error(), "link") {
				t.Errorf("err = %v, want one that says .rolecall-original is a link", err)
			}
			if got := records(t, path); !slices.Equal(got, want) {
				t.Errorf("the database holds %q, want %q", got, want)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(root), "beside", "rolecall.sqlite")); err != nil {
				t.Errorf("the other name is gone: %v", err)
			}
		})
	}
}

// A log that appears as an import publishes its database is not SQLite's to take in. Both files
// stay, each try says what to do, and once the log is moved away the import goes on.
func TestALogThatAppearsBesideAnImportedDatabaseIsNotTakenIn(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	for _, step := range []string{"database about to be published", "database published"} {
		for _, suffix := range []string{"-wal", "-journal"} {
			t.Run(step+"/"+suffix, func(t *testing.T) {
				t.Parallel()
				root := opening(t, "import", "fresh")
				log := filepath.Join(root, "rolecall.sqlite"+suffix)
				changeAt(t, root, step, func(string) { write(t, log, "theirs") })
				for range 2 {
					if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), "rolecall.sqlite"+suffix) || !strings.Contains(err.Error(), "move it out") {
						t.Errorf("err = %v, want one that says what to do with the log", err)
					}
					if b, err := os.ReadFile(log); err != nil || string(b) != "theirs" {
						t.Errorf("the log = %q, %v", b, err)
					}
					if got := records(t, filepath.Join(root, ".rolecall-original", "rolecall.sqlite")); len(got) == 0 {
						t.Error("the imported database is gone")
					}
				}
				if err := os.Remove(log); err != nil {
					t.Fatal(err)
				}
				told, err := openOnce(root)
				if err != nil {
					t.Fatal(err)
				}
				requireOpened(t, root, true)
				requireHeld(t, root, told, "profile/projects.md")
			})
		}
	}
}

// A saved file damaged with its size and modification time kept is found by what is in it.
func TestADamagedBackupThatLooksTheSameIsNotTheOneNamed(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	for _, backup := range []string{"fresh", "reuse"} {
		for _, shape := range []string{"current", "import"} {
			for _, step := range []string{"backup saved", "folders synced", "backup checked again"} {
				t.Run(shape+"/"+backup+"/"+step, func(t *testing.T) {
					t.Parallel()
					root := opening(t, shape, backup)
					changeAt(t, root, step, func(string) {
						path := filepath.Join(testenv.BackupsBeside(t, root)[0], "workspace.json")
						info, err := os.Stat(path)
						if err != nil || info.Size() == 0 {
							t.Error(info, err)
							return
						}
						write(t, path, strings.Repeat("x", int(info.Size())))
						if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
							t.Error(err)
						}
					})
					told, err := openOnce(root)
					if err != nil {
						t.Fatal(err)
					}
					requireOpened(t, root, true)
					requireHeld(t, root, told, "workspace.json")
				})
			}
		}
	}
}

// An earlier backup that cannot be opened to make it durable is passed over, and left as it is.
// A folder of it that fails to sync still stops the open.
func TestAReadOnlyEarlierBackupIsPassedOver(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	for _, shape := range []string{"current", "import"} {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			root := opening(t, shape, "reuse")
			earlier := testenv.BackupsBeside(t, root)[0]
			modes := func(file, folder fs.FileMode) {
				var folders []string
				err := filepath.WalkDir(earlier, func(path string, entry fs.DirEntry, err error) error {
					if err != nil || entry.Type()&fs.ModeSymlink != 0 {
						return err
					}
					if entry.IsDir() {
						folders = append(folders, path)
						return nil
					}
					return os.Chmod(path, file)
				})
				for _, path := range folders {
					err = errors.Join(err, os.Chmod(path, folder))
				}
				if err != nil {
					t.Error(err)
				}
			}
			modes(0o400, 0o500)
			t.Cleanup(func() { modes(0o600, 0o700) })
			if f, err := os.OpenFile(filepath.Join(earlier, "workspace.json"), os.O_RDWR, 0); err == nil {
				_ = f.Close()
				t.Skip("this user can write it all the same")
			}
			told, err := openOnce(root)
			if err != nil {
				t.Fatal(err)
			}
			requireOpened(t, root, true)
			if filepath.Base(told.Backup) == filepath.Base(earlier) {
				t.Error("the read-only backup was used")
			}
			requireHeld(t, root, told, "profile/projects.md")
			if info, err := os.Stat(filepath.Join(earlier, "workspace.json")); err != nil || info.Mode().Perm() != 0o400 {
				t.Errorf("the earlier backup was changed: %v, %v", info, err)
			}
		})
	}
}
