package store_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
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
			if info, err := os.Stat(filepath.Join(earlier, "workspace.json")); err != nil || info.Mode().Perm()&0o200 != 0 {
				t.Errorf("the earlier backup was changed: %v, %v", info, err)
			}
		})
	}
}

// When the database cannot be put back in the recovery folder either, the next open still does
// not take in a log that SQLite would accept.
func TestALogBesideADatabaseThatCannotBePutBackIsNotTakenIn(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows ignores a folder's permissions, which this uses to keep the database out of it")
	if os.Geteuid() == 0 {
		t.Skip("root can write to a folder without write permission")
	}
	t.Cleanup(removeSmallWorkspaces)
	root := opening(t, "import", "fresh")
	path, original := filepath.Join(root, "rolecall.sqlite"), filepath.Join(root, ".rolecall-original")
	var log []byte
	changeAt(t, root, "database published", func(string) {
		log = logThatRenames(t, path)
		write(t, path+"-wal", string(log))
		if err := os.Chmod(original, 0o500); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() { _ = os.Chmod(original, 0o700) })
	for range 3 {
		_, err := openOnce(root)
		if err == nil || !strings.Contains(err.Error(), "Move rolecall.sqlite-wal out") || strings.Contains(err.Error(), "without its database") {
			t.Errorf("err = %v, want one that says to move the log", err)
		}
		if b, err := os.ReadFile(path + "-wal"); err != nil || !slices.Equal(b, log) {
			t.Errorf("the log has changed: %d bytes, was %d, %v", len(b), len(log), err)
		}
		if _, err := os.Lstat(path); err != nil {
			t.Error(err)
		}
	}
	// Nor when Rolecall cannot see whether an import made the database.
	if err := os.Chmod(original, 0o100); err != nil {
		t.Fatal(err)
	}
	if _, err := openOnce(root); !errors.Is(err, os.ErrPermission) {
		t.Errorf("err = %v, want one about permission", err)
	}
	if b, err := os.ReadFile(path + "-wal"); err != nil || !slices.Equal(b, log) {
		t.Errorf("the log has changed: %d bytes, was %d, %v", len(b), len(log), err)
	}
	if err := errors.Join(os.Remove(path+"-wal"), os.Chmod(original, 0o700)); err != nil {
		t.Fatal(err)
	}
	told, err := openOnce(root)
	if err != nil {
		t.Fatal(err)
	}
	requireOpened(t, root, true)
	requireHeld(t, root, told)
	if got := titles(t, path); slices.Contains(got, "theirs") {
		t.Errorf("titles = %q", got)
	}
}

// A log of a program that keeps one is the database's own, and is not refused.
func TestALogOfTheDatabasesOwnIsTakenIn(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	root := opening(t, "current", "fresh")
	path := filepath.Join(root, "rolecall.sqlite")
	write(t, filepath.Join(root, ".rolecall-original", "workspace.json"), "{}")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; UPDATE applications SET title='theirs'"); err != nil {
		t.Fatal(err)
	}
	b, readErr := os.ReadFile(path)
	log, logErr := os.ReadFile(path + "-wal")
	if err := errors.Join(readErr, logErr, db.Close()); err != nil || len(log) == 0 {
		t.Fatal(len(log), err)
	}
	// As a program that stopped without closing it leaves them.
	write(t, path, string(b))
	write(t, path+"-wal", string(log))
	if _, err := openOnce(root); err != nil {
		t.Fatal(err)
	}
	if got := titles(t, path); !slices.Contains(got, "theirs") {
		t.Errorf("titles = %q", got)
	}
}

// logThatRenames is a write-ahead log that SQLite accepts for the database at path, and that
// renames each Application.
func logThatRenames(t *testing.T, path string) []byte {
	t.Helper()
	copied := filepath.Join(t.TempDir(), "copy.sqlite")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
	}
	write(t, copied, string(b))
	db, err := sql.Open("sqlite", copied)
	if err != nil {
		t.Error(err)
		return nil
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; UPDATE applications SET title='theirs'")
	log, readErr := os.ReadFile(copied + "-wal")
	if err := errors.Join(err, readErr, db.Close()); err != nil || len(log) == 0 {
		t.Error(len(log), err)
	}
	return log
}

func titles(t *testing.T, path string) (all []string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query("SELECT title FROM applications")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatal(err)
		}
		all = append(all, title)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return all
}

// writing is told once, before the backup or anything else is written, however many tries the
// open takes: a program that never returns from it has changed nothing.
func TestAnOpenSaysOnceThatItIsAboutToWrite(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	for shape := range openingShapes {
		for _, backup := range []string{"fresh", "reuse"} {
			t.Run(shape+"/"+backup, func(t *testing.T) {
				t.Parallel()
				root := opening(t, shape, backup)
				beside := filepath.Dir(root)
				before, told, tries := testenv.WorkspaceState(t, beside), 0, 0
				hook(beside, store.OpeningHooks{Step: func(_, step string) error {
					if step == "start" {
						if tries++; told != 1 {
							t.Errorf("try %d started with writing told %d times", tries, told)
						}
					}
					if step == "backup saved" && tries == 1 {
						write(t, filepath.Join(root, "profile", "projects.md"), "late")
					}
					return nil
				}})
				s, err := store.OpenWorkspaceReporting(root, nil, func() {
					told++
					if now := testenv.WorkspaceState(t, beside); !maps.Equal(now, before) {
						t.Error("something had changed already")
					}
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := s.Close(); err != nil {
					t.Error(err)
				}
				if told != 1 || tries != 2 {
					t.Errorf("told %d times in %d tries, want 1 in 2", told, tries)
				}
			})
		}
	}
}
