package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The rule these tests hold a first open to: what is marked as opened equals what the backup
// holds, but for what this open made itself, and nothing is replaced that it did not make.

// afterDatabase are the steps from a backup to the mark for a Workspace with a database.
var afterDatabase = []string{"recovery folder made", "database upgraded", "folders synced", "backup checked again", "compared with the backup"}

// openingShapes are Workspaces that take different ways through a first open: with no upgrade
// step, with one, and with an import.
var openingShapes = map[string]struct {
	fixture string
	// after are the steps between the backup and the mark.
	after []string
}{
	"current": {"v0.12-workspace", afterDatabase},
	"upgrade": {"old-releases/v0.10.1", afterDatabase},
	"import": {"old-releases/v0.7.4", append([]string{"files taken for the import", "recovery folder published", "Document versions published",
		"database about to be published", "database published", "database opened"}, afterDatabase...)},
}

var backupSteps = map[string][]string{
	"fresh": {"database copied", "files copied", "list and seal written", "backup read back", "backup about to be saved", "copy named", "backup saved"},
	"reuse": {"database copied", "earlier backup matches", "earlier backup verified", "backup saved"},
}

// stepsOf are the steps a first open of shape takes, with an earlier backup or without.
func stepsOf(shape, backup string) []string {
	steps := []string{"start", "database opened"}
	if shape == "import" {
		steps = []string{"start", "looked for records to import"}
	}
	return slices.Concat(steps, backupSteps[backup], openingShapes[shape].after)
}

var errInjected = errors.New("injected failure")

func fixtureCopy(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(besides(t), "workspace")
	if err := os.CopyFS(root, os.DirFS(filepath.Join("../../fixtures", name))); err != nil {
		t.Fatal(err)
	}
	return root
}

// besides is a new folder for a Workspace, by the name the store has for it.
func besides(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hook(dir, store.OpeningHooks{})
	return dir
}

func hook(beside string, hooks store.OpeningHooks) { store.HookOpening(beside, hooks) }

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Error(err)
	}
}

// copyTree copies a folder with its permissions, which os.CopyFS does not keep.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			return errors.Join(err, os.Symlink(link, target))
		}
		b, err := os.ReadFile(path)
		return errors.Join(err, os.WriteFile(target, b, 0o600))
	})
	if err != nil {
		t.Fatal(err)
	}
}

// keepPrivate makes a copied backup private on Windows, as copyTree's modes do elsewhere.
func keepPrivate(t *testing.T, backup string) {
	t.Helper()
	if private.Windows == nil {
		return
	}
	_, err := private.Windows.Folder(backup)
	err = errors.Join(err, filepath.WalkDir(backup, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || path == backup {
			return err
		}
		_, err = private.Windows.Inside(path)
		return err
	}))
	if err != nil {
		t.Fatal(err)
	}
}

// openOnce opens root and closes it, and returns what it told of the backup.
func openOnce(root string) (store.FirstOpen, error) {
	s, err := store.OpenWorkspace(root)
	if err != nil {
		return store.FirstOpen{}, err
	}
	return s.FirstOpenBackup(), s.Close()
}

// failAt makes the first open of root fail as it reaches step.
func failAt(root, step string) {
	hook(filepath.Dir(root), store.OpeningHooks{Step: func(_, at string) error {
		if at == step {
			return errInjected
		}
		return nil
	}})
}

// earlierBackup leaves the backup of a try that stopped just after saving it.
func earlierBackup(t *testing.T, root string) {
	t.Helper()
	failAt(root, "backup saved")
	if _, err := openOnce(root); !errors.Is(err, errInjected) {
		t.Fatalf("err = %v", err)
	}
	hook(filepath.Dir(root), store.OpeningHooks{})
	if found := testenv.BackupsBeside(t, root); len(found) != 1 {
		t.Fatalf("backups = %v", found)
	}
}

// smallWorkspaces are folders that each hold a small Workspace of one shape, and with "reuse"
// a backup of it too. The tests copy them: making one takes far longer.
var smallWorkspaces = struct {
	sync.Mutex
	made map[string]string
}{made: map[string]string{}}

const (
	oneApplication = "jobs/Platform/quillfeather-mining-reliability-engineer-2026-12-30"
	linkedFile     = "mine/late.md"
)

// opening is a copy of the small Workspace of shape, with an earlier backup for "reuse".
func opening(t *testing.T, shape, backup string) (root string) {
	t.Helper()
	smallWorkspaces.Lock()
	defer smallWorkspaces.Unlock()
	from, ok := smallWorkspaces.made[shape+backup]
	if !ok {
		dir, err := os.MkdirTemp("", "small-workspace-")
		if err != nil {
			t.Fatal(err)
		}
		if from, err = filepath.EvalSymlinks(dir); err != nil {
			t.Fatal(err)
		}
		hook(from, store.OpeningHooks{})
		at := filepath.Join(from, "workspace")
		old := filepath.Join("../../fixtures/old-releases/v0.7.4")
		for _, name := range []string{"workspace.json", "profile", "cv/general.md", oneApplication} {
			if info, err := os.Stat(filepath.Join(old, name)); err == nil && info.IsDir() {
				copyTree(t, filepath.Join(old, name), filepath.Join(at, name))
				continue
			}
			b, err := os.ReadFile(filepath.Join(old, name))
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(at, name), string(b))
		}
		write(t, filepath.Join(at, linkedFile), "first")
		if shape != "import" {
			if _, err := openOnce(at); err != nil {
				t.Fatal(err)
			}
			for _, saved := range testenv.BackupsBeside(t, at) {
				if err := os.RemoveAll(saved); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Unopen(at, map[string]int{"current": 3, "upgrade": 2}[shape]); err != nil {
				t.Fatal(err)
			}
			// An import takes no links.
			if err := os.Symlink("../"+linkedFile, filepath.Join(at, "cv", "linked.md")); err != nil {
				t.Log("this system makes no symbolic links:", err)
			}
		}
		if backup == "reuse" {
			earlierBackup(t, at)
		}
		smallWorkspaces.made[shape+backup] = from
	}
	dir := besides(t)
	copyTree(t, from, dir)
	root = filepath.Join(dir, "workspace")
	for _, saved := range testenv.BackupsBeside(t, root) {
		keepPrivate(t, saved)
	}
	return root
}

func removeSmallWorkspaces() {
	smallWorkspaces.Lock()
	defer smallWorkspaces.Unlock()
	for _, dir := range smallWorkspaces.made {
		_ = os.RemoveAll(dir)
	}
	clear(smallWorkspaces.made)
}

// eachOpening runs test side by side for each shape of Workspace, with and without an earlier
// backup, at each step it takes. An upgrade differs from no upgrade only after the backup.
func eachOpening(t *testing.T, test func(t *testing.T, shape, root, step string)) {
	t.Cleanup(removeSmallWorkspaces)
	for _, shape := range slices.Sorted(maps.Keys(openingShapes)) {
		for _, backup := range []string{"fresh", "reuse"} {
			steps := stepsOf(shape, backup)
			if shape == "upgrade" {
				steps = openingShapes[shape].after
			}
			for _, step := range steps {
				t.Run(shape+"/"+backup+"/"+step, func(t *testing.T) {
					t.Parallel()
					test(t, shape, opening(t, shape, backup), step)
				})
			}
		}
	}
}

func requireOpened(t *testing.T, root string, want bool) {
	t.Helper()
	opened := false
	if _, err := os.Lstat(filepath.Join(root, "rolecall.sqlite")); err == nil {
		if opened, err = store.Opened(root); err != nil {
			t.Fatal(err)
		}
	}
	if opened != want {
		t.Errorf("marked as opened = %v, want %v", opened, want)
	}
}

// records are the titles and settings in the database at path. It writes nothing there.
func records(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", store.DatabaseURL(filepath.ToSlash(path), "mode=ro&immutable=1"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var all string
	if err := db.QueryRow(`SELECT (SELECT coalesce(group_concat(title,char(10)),'') FROM (SELECT title FROM applications ORDER BY title))
 || char(10) || (SELECT coalesce(group_concat(name,char(10)),'') FROM (SELECT name FROM preferences WHERE name NOT LIKE 'first_open_backup%' ORDER BY name))`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	return strings.Split(all, "\n")
}

// requireHeld checks that the backup told of holds what is in the Workspace now: the files
// named, and the records, unless it is from before there was a database.
func requireHeld(t *testing.T, root string, told store.FirstOpen, names ...string) {
	t.Helper()
	if told.Backup == "" || told.Gone {
		t.Fatalf("told %+v", told)
	}
	for _, name := range names {
		is, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if held, err := os.ReadFile(filepath.Join(told.Backup, name)); err != nil || string(held) != string(is) {
			t.Errorf("the backup holds %s as %.40q (%v), and the Workspace as %.40q", name, held, err, is)
		}
	}
	if err := store.RestoreBackup(told.Backup, filepath.Join(t.TempDir(), "restored")); err != nil {
		t.Error(err)
	}
	database := filepath.Join(told.Backup, "rolecall.sqlite")
	if _, err := os.Lstat(database); errors.Is(err, fs.ErrNotExist) {
		return
	}
	if got, want := records(t, database), records(t, filepath.Join(root, "rolecall.sqlite")); !slices.Equal(got, want) {
		t.Errorf("the backup holds the records %q, want %q", got, want)
	}
}

// The steps the tests below run at are all there are, in this order, for whole Workspaces of
// old releases as for the small ones.
func TestAFirstOpenTakesTheStepsThatAreTested(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	var mu sync.Mutex
	var all []string
	t.Run("each", func(t *testing.T) {
		for shape := range openingShapes {
			for _, backup := range []string{"fresh", "reuse"} {
				for _, size := range []string{"small", "whole"} {
					t.Run(shape+"/"+backup+"/"+size, func(t *testing.T) {
						t.Parallel()
						var root string
						if size == "small" {
							root = opening(t, shape, backup)
						} else if root = fixtureCopy(t, openingShapes[shape].fixture); backup == "reuse" {
							earlierBackup(t, root)
						}
						var reached []string
						hook(filepath.Dir(root), store.OpeningHooks{Step: func(_, at string) error { reached = append(reached, at); return nil }})
						if _, err := openOnce(root); err != nil {
							t.Fatal(err)
						}
						if want := stepsOf(shape, backup); !slices.Equal(reached, want) {
							t.Errorf("steps = %q, want %q", reached, want)
						}
						mu.Lock()
						defer mu.Unlock()
						all = append(all, reached...)
					})
				}
			}
		}
	})
	for _, step := range store.OpeningSteps() {
		if !slices.Contains(all, step) {
			t.Errorf("no test at %q", step)
		}
	}
}

// Whatever step fails, the database is not marked, the Owner's files are as they were, and the
// next open saves or finds a backup and marks it.
func TestAFailureAtAnyStepLeavesTheFirstOpenToDo(t *testing.T) {
	eachOpening(t, func(t *testing.T, _, root, step string) {
		before := testenv.WorkspaceState(t, filepath.Join(root, "jobs"))
		failAt(root, step)
		if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), errInjected.Error()) {
			t.Fatalf("err = %v", err)
		}
		hook(filepath.Dir(root), store.OpeningHooks{})
		requireOpened(t, root, false)
		testenv.RequireUnchanged(t, filepath.Join(root, "jobs"), before)
		told, err := openOnce(root)
		if err != nil {
			t.Fatal(err)
		}
		requireOpened(t, root, true)
		if told.Backup == "" || told.Gone {
			t.Errorf("told %+v", told)
		}
	})
}

// changeAt makes change once, as the first open of root reaches step.
func changeAt(t *testing.T, root, step string, change func(at string)) {
	t.Helper()
	done := false
	hook(filepath.Dir(root), store.OpeningHooks{Step: func(at, now string) error {
		if now == step && !done {
			done = true
			change(at)
		}
		return nil
	}})
	t.Cleanup(func() {
		if !done {
			t.Errorf("never reached %q", step)
		}
	})
}

// lastStep is after the last comparison. TestWhatComesAfterTheLastComparison says what happens
// to a change there.
const lastStep = "compared with the backup"

// Whenever another program changes files, the backup that the mark names holds the changes, and
// so do the records an import makes of them.
func TestFilesChangedAtAnyStepAreInTheBackup(t *testing.T) {
	const meta, projects = oneApplication + "/meta.yml", "profile/projects.md"
	title := regexp.MustCompile(`(?m)^title: .*$`)
	eachOpening(t, func(t *testing.T, shape, root, step string) {
		if step == lastStep {
			return
		}
		was, err := os.ReadFile(filepath.Join(root, meta))
		if err != nil {
			t.Fatal(err)
		}
		changeAt(t, root, step, func(string) {
			write(t, filepath.Join(root, meta), title.ReplaceAllString(string(was), "title: Changed Meanwhile"))
			write(t, filepath.Join(root, projects), "changed")
		})
		projectsWas, err := os.ReadFile(filepath.Join(root, projects))
		if err != nil {
			t.Fatal(err)
		}
		told, err := openOnce(root)
		if shape == "import" && step == "recovery folder published" {
			// What was imported and what is there now differ, and only the Owner knows which is
			// right. As in the last release, nothing goes on until they agree.
			if err == nil || !strings.Contains(err.Error(), meta) {
				t.Fatalf("err = %v, want one that names %s", err, meta)
			}
			requireOpened(t, root, false)
			write(t, filepath.Join(root, meta), string(was))
			write(t, filepath.Join(root, projects), string(projectsWas))
			told, err = openOnce(root)
		}
		if err != nil {
			t.Fatal(err)
		}
		requireOpened(t, root, true)
		requireHeld(t, root, told, meta, projects)
		imported := slices.Index(store.OpeningSteps(), step) > slices.Index(store.OpeningSteps(), "files taken for the import")
		if got := records(t, filepath.Join(root, "rolecall.sqlite")); shape == "import" && !imported && !slices.Contains(got, "Changed Meanwhile") {
			t.Errorf("the change was not imported: %q", got)
		}
	})
}

// A link among Rolecall's files stands for what it leads to, so a change there counts too.
func TestTheTargetOfALinkChangedAtAnyStepIsInTheBackup(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // links are not made there without a permission
	}
	eachOpening(t, func(t *testing.T, shape, root, step string) {
		if step == lastStep || shape == "import" { // an import takes no links
			return
		}
		changeAt(t, root, step, func(string) { write(t, filepath.Join(root, linkedFile), "late") })
		told, err := openOnce(root)
		if err != nil {
			t.Fatal(err)
		}
		requireOpened(t, root, true)
		requireHeld(t, root, told, linkedFile, "cv/linked.md")
	})
}

// A file that another program puts in one of Rolecall's own folders is not taken for one that
// opening made there.
func TestFilesAddedToRolecallsFoldersAtAnyStepAreInTheBackup(t *testing.T) {
	eachOpening(t, func(t *testing.T, shape, root, step string) {
		if step == lastStep {
			return
		}
		var added []string
		changeAt(t, root, step, func(string) {
			added = []string{".versions/1/theirs", ".versions/theirs.txt"}
			if _, err := os.Lstat(filepath.Join(root, ".rolecall-original")); err == nil {
				added = append(added, ".rolecall-original/theirs.txt", ".rolecall-original/.versions/1/theirs", ".rolecall-original/jobs/theirs.txt")
			}
			for _, name := range added {
				write(t, filepath.Join(root, name), "theirs")
			}
		})
		told, err := openOnce(root)
		for _, name := range added {
			if b, readErr := os.ReadFile(filepath.Join(root, name)); readErr != nil || string(b) != "theirs" {
				t.Errorf("%s was replaced: %q, %v", name, b, readErr)
			}
		}
		if shape == "import" && err != nil {
			// An import does not mix its Document versions with others. As in the last release,
			// it stops.
			requireOpened(t, root, false)
			for _, name := range added {
				if err := os.Remove(filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			}
			// The folders it made for them too, as far as they are empty.
			_, _ = os.Remove(filepath.Join(root, ".versions", "1")), os.Remove(filepath.Join(root, ".versions"))
			added = nil
			told, err = openOnce(root)
		}
		if err != nil {
			t.Fatal(err)
		}
		requireOpened(t, root, true)
		requireHeld(t, root, told, added...)
	})
}

const theirs = "a_setting_of_another_program"

func addSetting(path string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO preferences VALUES(?,'1')", theirs)
	return errors.Join(err, db.Close())
}

// Whenever another program changes the database, or puts another in its place, the backup that
// the mark names holds that too.
func TestADatabaseChangedAtAnyStepIsInTheBackup(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, path string){
		"changed": func(t *testing.T, path string) {
			if err := addSetting(path); err != nil {
				t.Error(err)
			}
		},
		"replaced": func(t *testing.T, path string) {
			// A whole copy, with nothing of the old one's beside it.
			b, err := os.ReadFile(path)
			if err != nil {
				t.Error(err)
			}
			write(t, path+".new", string(b))
			if err := errors.Join(addSetting(path+".new"), os.Remove(path+".new-wal"), os.Rename(path+".new", path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "replaced" && runtime.GOOS == "windows" {
				return // Windows does not replace a file that is open
			}
			eachOpening(t, func(t *testing.T, shape, root, step string) {
				published := slices.Index(store.OpeningSteps(), step) >= slices.Index(store.OpeningSteps(), "database published")
				if step == lastStep || shape == "import" && !published { // there is no database yet
					return
				}
				path := filepath.Join(root, "rolecall.sqlite")
				changeAt(t, root, step, func(string) { change(t, path) })
				told, err := openOnce(root)
				if err != nil {
					t.Fatal(err)
				}
				requireOpened(t, root, true)
				if got := records(t, path); !slices.Contains(got, theirs) {
					t.Errorf("the change is gone: %q", got)
				}
				if got := records(t, filepath.Join(told.Backup, "rolecall.sqlite")); !slices.Contains(got, theirs) {
					t.Errorf("the change is not in the backup: %q", got)
				}
				requireHeld(t, root, told, "profile/projects.md")
			})
		})
	}
}

// Nothing can write in the database between the last comparison and the mark. A file can still
// change there: SCHEMA.md says so. Its change stays, and is one to an open Workspace.
func TestWhatComesAfterTheLastComparison(t *testing.T) {
	root := opening(t, "current", "fresh")
	t.Cleanup(removeSmallWorkspaces)
	var err error
	changeAt(t, root, lastStep, func(string) {
		err = addSetting(filepath.Join(root, "rolecall.sqlite"))
		write(t, filepath.Join(root, "profile", "projects.md"), "last")
	})
	if _, err := openOnce(root); err != nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Error("another program wrote in the database after the last comparison")
	}
	requireOpened(t, root, true)
	if b, err := os.ReadFile(filepath.Join(root, "profile", "projects.md")); err != nil || string(b) != "last" {
		t.Errorf("the change is gone: %q, %v", b, err)
	}
}

// Something that gets a name just before opening gives it to something of its own is not
// replaced.
func TestOpeningReplacesNothingThatAppears(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	t.Run("database", func(t *testing.T) {
		for _, step := range []string{"Document versions published", "database about to be published"} {
			root := opening(t, "import", "fresh")
			path := filepath.Join(root, "rolecall.sqlite")
			other := filepath.Join(opening(t, "current", "fresh"), "rolecall.sqlite")
			if err := addSetting(other); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(other)
			if err != nil {
				t.Fatal(err)
			}
			changeAt(t, root, step, func(string) { write(t, path, string(b)) })
			told, err := openOnce(root)
			if err != nil {
				t.Fatal(err)
			}
			if got := records(t, path); !slices.Contains(got, theirs) {
				t.Errorf("%s: their database was replaced by one with %q", step, got)
			}
			requireHeld(t, root, told, "profile/projects.md")
		}
	})
	t.Run("log of a lost database", func(t *testing.T) {
		root := opening(t, "import", "fresh")
		write(t, filepath.Join(root, "rolecall.sqlite-wal"), "theirs")
		if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), "rolecall.sqlite-wal") {
			t.Errorf("err = %v", err)
		}
		if b, err := os.ReadFile(filepath.Join(root, "rolecall.sqlite-wal")); err != nil || string(b) != "theirs" {
			t.Errorf("the log = %q, %v", b, err)
		}
	})
	t.Run("recovery folder", func(t *testing.T) {
		root := opening(t, "import", "fresh")
		their := filepath.Join(root, ".rolecall-original", "theirs.txt")
		changeAt(t, root, "files taken for the import", func(string) { write(t, their, "theirs") })
		if _, err := openOnce(root); err == nil {
			t.Error("imported over another recovery folder")
		}
		if b, err := os.ReadFile(their); err != nil || string(b) != "theirs" {
			t.Errorf("their file = %q, %v", b, err)
		}
	})
	t.Run("backup", func(t *testing.T) {
		root, taken := opening(t, "current", "fresh"), ""
		changeAt(t, root, "backup about to be saved", func(at string) {
			taken = at
			write(t, at, "theirs")
		})
		told, err := openOnce(root)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(taken); err != nil || string(b) != "theirs" {
			t.Errorf("their file = %q, %v", b, err)
		}
		requireHeld(t, root, told, "profile/projects.md")
	})
	t.Run("restored folder", func(t *testing.T) {
		root := opening(t, "current", "reuse")
		dest := filepath.Join(besides(t), "restored")
		for name, take := range map[string]func(){
			"file":   func() { write(t, dest, "theirs") },
			"folder": func() { write(t, filepath.Join(dest, "theirs.txt"), "theirs") },
		} {
			changeAt(t, dest, "backup about to be saved", func(string) { take() })
			if err := store.RestoreBackup(testenv.BackupsBeside(t, root)[0], dest); err == nil {
				t.Errorf("%s: restored over it", name)
			}
			if err := os.RemoveAll(dest); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// The backup that the mark names is still there as it was saved, or another is.
func TestABackupChangedAtAnyStepIsNotTheOneNamed(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	for name, spoil := range map[string]func(t *testing.T, backup string) error{
		"deleted":   func(_ *testing.T, backup string) error { return os.RemoveAll(backup) },
		"moved":     func(t *testing.T, backup string) error { return os.Rename(backup, filepath.Join(besides(t), "moved")) },
		"file gone": func(_ *testing.T, backup string) error { return os.Remove(filepath.Join(backup, "workspace.json")) },
		"file changed": func(t *testing.T, backup string) error {
			write(t, filepath.Join(backup, "workspace.json"), "{}")
			return nil
		},
		"seal gone": func(_ *testing.T, backup string) error {
			return os.Remove(filepath.Join(backup, "rolecall-backup.sha256"))
		},
	} {
		for _, backup := range []string{"fresh", "reuse"} {
			for _, shape := range []string{"current", "import"} {
				for _, step := range []string{"backup saved", "folders synced"} {
					t.Run(name+"/"+shape+"/"+backup+"/"+step, func(t *testing.T) {
						t.Parallel()
						root := opening(t, shape, backup)
						changeAt(t, root, step, func(string) {
							for _, saved := range testenv.BackupsBeside(t, root) {
								if err := spoil(t, saved); err != nil {
									t.Error(err)
								}
							}
						})
						told, err := openOnce(root)
						if err != nil {
							t.Fatal(err)
						}
						requireOpened(t, root, true)
						requireHeld(t, root, told, "workspace.json", "profile/projects.md")
					})
				}
			}
		}
	}
}

// Records that are gone at the look for them and appear after it, as a sync program can do, are not
// imported without a backup.
func TestAnImportNeverStartsWithoutABackup(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	root := opening(t, "import", "fresh")
	away := filepath.Join(besides(t), "away")
	copyTree(t, root, away)
	looks, saved := 0, false
	hook(filepath.Dir(root), store.OpeningHooks{Step: func(_, step string) error {
		switch {
		case step == "start" && looks == 0:
			for _, name := range []string{"workspace.json", "profile", "cv", "jobs"} {
				if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
					return err
				}
			}
		case step == "looked for records to import":
			if looks++; looks == 1 {
				copyTree(t, away, root)
			}
		case step == "backup saved":
			saved = true
			if started, err := filepath.Glob(filepath.Join(root, ".rolecall-import-*")); err != nil || len(started) != 0 {
				t.Errorf("the import had started by then: %q, %v", started, err)
			}
		case step == "files taken for the import":
			if n := len(testenv.BackupsBeside(t, root)); !saved || n != 1 {
				t.Errorf("the import started with %d backups, saved %v", n, saved)
			}
		}
		return nil
	}})
	told, err := openOnce(root)
	if err != nil {
		t.Fatal(err)
	}
	if looks != 2 {
		t.Errorf("looked %d times, want a second look that finds them", looks)
	}
	requireOpened(t, root, true)
	requireHeld(t, root, told, "profile/projects.md", oneApplication+"/meta.yml")
}

// What a managed link leads to is compared through every link on the way, and when it is not
// there at first.
func TestALinkIsFollowedAllTheWay(t *testing.T) {
	if runtime.GOOS == "windows" {
		return // links are not made there without a permission
	}
	t.Cleanup(removeSmallWorkspaces)
	for name, c := range map[string]struct {
		links  map[string]string // at to where
		files  []string
		change func(t *testing.T, root string)
		held   string
	}{
		"target that appears": {
			links:  map[string]string{"cv/l.md": "../mine/new.md"},
			change: func(t *testing.T, root string) { write(t, filepath.Join(root, "mine/new.md"), "late") },
			held:   "mine/new.md",
		},
		"file in a folder": {
			links:  map[string]string{"cv/l": "../mine/dir"},
			files:  []string{"mine/dir/a.md"},
			change: func(t *testing.T, root string) { write(t, filepath.Join(root, "mine/dir/deep/b.md"), "late") },
			held:   "mine/dir/deep/b.md",
		},
		"link on the way": {
			links: map[string]string{"cv/l.md": "../mine/on.md", "mine/on.md": "../other/a.md"},
			files: []string{"other/a.md", "other/b.md"},
			change: func(t *testing.T, root string) {
				on := filepath.Join(root, "mine/on.md")
				if err := errors.Join(os.Remove(on), os.Symlink("../other/b.md", on)); err != nil {
					t.Error(err)
				}
			},
			held: "mine/on.md",
		},
		"end of a link on the way": {
			links:  map[string]string{"cv/l.md": "../mine/way/a.md", "mine/way": "../other"},
			files:  []string{"other/a.md"},
			change: func(t *testing.T, root string) { write(t, filepath.Join(root, "other/a.md"), "late") },
			held:   "other/a.md",
		},
		"link in a linked folder": {
			links:  map[string]string{"cv/l": "../mine/dir", "mine/dir/on.md": "../../other/a.md"},
			files:  []string{"mine/dir/x.md", "other/a.md"},
			change: func(t *testing.T, root string) { write(t, filepath.Join(root, "other/a.md"), "late") },
			held:   "other/a.md",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := opening(t, "current", "fresh")
			for _, file := range c.files {
				write(t, filepath.Join(root, file), "first")
			}
			for at, to := range c.links {
				if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(root, at)), 0o700), os.Symlink(to, filepath.Join(root, at))); err != nil {
					t.Fatal(err)
				}
			}
			changeAt(t, root, "folders synced", func(string) { c.change(t, root) })
			told, err := openOnce(root)
			if err != nil {
				t.Fatal(err)
			}
			requireHeld(t, root, told, c.held)
		})
	}
}

// A Document version that was missing when the backup was saved, and is put back meanwhile, is
// not one that opening made, though the database records it.
func TestAMissingVersionPutBackIsInTheBackup(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	root := opening(t, "current", "fresh")
	found, err := filepath.Glob(filepath.Join(root, ".versions", "*", "*"))
	if err != nil || len(found) == 0 {
		t.Fatal(found, err)
	}
	b, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(found[0]); err != nil {
		t.Fatal(err)
	}
	changeAt(t, root, "folders synced", func(string) { write(t, found[0], string(b)) })
	told, err := openOnce(root)
	if err != nil {
		t.Fatal(err)
	}
	name, err := filepath.Rel(root, found[0])
	if err != nil {
		t.Fatal(err)
	}
	requireHeld(t, root, told, name)
}

// A database that cannot be written, and so not marked, opens. What the Owner is told of is a
// backup of what is there all the same.
func TestAReadOnlyDatabaseIsComparedToo(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	root := opening(t, "current", "fresh")
	if err := os.Chmod(filepath.Join(root, "rolecall.sqlite"), 0o400); err != nil {
		t.Fatal(err)
	}
	changeAt(t, root, "folders synced", func(string) { write(t, filepath.Join(root, "profile", "projects.md"), "late") })
	told, err := openOnce(root)
	if err != nil {
		t.Fatal(err)
	}
	requireHeld(t, root, told, "profile/projects.md")
}

// A program that never stops changing one of Rolecall's files stops the open, unmarked.
func TestAManagedFileThatKeepsChangingStopsTheOpen(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	root := opening(t, "current", "fresh")
	n := 0
	hook(filepath.Dir(root), store.OpeningHooks{Step: func(_, at string) error {
		if at == "folders synced" {
			n++
			write(t, filepath.Join(root, "profile", "projects.md"), fmt.Sprint(n))
		}
		return nil
	}})
	if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), "profile/projects.md") {
		t.Errorf("err = %v", err)
	}
	requireOpened(t, root, false)
}

// Every folder that has to be durable before the mark is, or there is no mark: also those of a
// backup that an earlier try saved, which may have stopped before it did this. One failure is
// enough, though the same folder is synced again after it: a disk may report one only once.
func TestAFolderThatCannotBeMadeDurableStopsTheMark(t *testing.T) {
	t.Cleanup(removeSmallWorkspaces)
	random := regexp.MustCompile(`(\.rolecall-[a-z]+-|-backup-v\d+-)\d[^/]*`)
	// watched calls at with each folder that is synced, by a name that is the same each time,
	// and how often it was before.
	watched := func(root string, at func(name string, before int) error) {
		var mu sync.Mutex
		times := map[string]int{}
		hook(filepath.Dir(root), store.OpeningHooks{Sync: func(dir string) error {
			mu.Lock()
			defer mu.Unlock()
			rel, err := filepath.Rel(filepath.Dir(root), dir)
			if err != nil {
				return err
			}
			name := random.ReplaceAllString(filepath.ToSlash(rel), "$1*")
			times[name]++
			return at(name, times[name]-1)
		}})
	}
	for _, shape := range []string{"current", "import"} {
		for _, backup := range []string{"fresh", "reuse"} {
			synced := map[string]int{}
			root := opening(t, shape, backup)
			watched(root, func(name string, _ int) error { synced[name]++; return nil })
			if _, err := openOnce(root); err != nil {
				t.Fatal(err)
			}
			want := []string{".", "workspace", ".rolecall-copy-*", ".rolecall-copy-*/profile", ".rolecall-copy-*/" + oneApplication}
			if backup == "reuse" {
				saved := "workspace-backup-v" + map[string]string{"current": "5", "import": "0"}[shape] + "-*"
				want = []string{".", "workspace", saved, saved + "/profile", saved + "/" + oneApplication}
			}
			for _, name := range want {
				if synced[name] == 0 {
					t.Errorf("%s/%s: %s was not made durable: %v", shape, backup, name, synced)
				}
			}
			for name, times := range synced {
				for failing := range times {
					t.Run(fmt.Sprintf("%s/%s/%s/%d", shape, backup, strings.ReplaceAll(name, "/", ">"), failing), func(t *testing.T) {
						t.Parallel()
						root := opening(t, shape, backup)
						watched(root, func(at string, before int) error {
							if at == name && before == failing {
								return errInjected
							}
							return nil
						})
						if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), errInjected.Error()) {
							t.Errorf("err = %v", err)
						}
						requireOpened(t, root, false)
						hook(filepath.Dir(root), store.OpeningHooks{})
						if _, err := openOnce(root); err != nil {
							t.Fatal(err)
						}
						requireOpened(t, root, true)
					})
				}
			}
		}
	}
}
