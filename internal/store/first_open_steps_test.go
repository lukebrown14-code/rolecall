package store_test

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// openingShapes are Workspaces that take different ways through a first open: with no upgrade
// step, with one, and with an import.
var openingShapes = map[string]struct {
	fixture string
	// steps between the backup and the mark.
	after []string
}{
	"current": {"v0.11-workspace", []string{"recovery folder made", "database upgraded", "folders synced"}},
	"upgrade": {"old-releases/v0.10.1", []string{"recovery folder made", "database upgraded", "folders synced"}},
	"import": {"old-releases/v0.7.4", []string{"files taken for the import", "recovery folder published",
		"Document versions published", "database published", "database opened", "recovery folder made", "database upgraded", "folders synced"}},
}

var (
	freshSteps = []string{"database copied", "files copied", "list and seal written", "backup read back", "backup saved"}
	reuseSteps = []string{"database copied", "earlier backup matches", "earlier backup verified", "backup saved"}
)

var errInjected = errors.New("injected failure")

func fixtureCopy(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(filepath.Join("../../fixtures", name))); err != nil {
		t.Fatal(err)
	}
	// Not every fixture has this part of a Profile.
	projects := filepath.Join(root, "profile", "projects.md")
	if _, err := os.Lstat(projects); errors.Is(err, os.ErrNotExist) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(projects), 0o700), os.WriteFile(projects, []byte("# Projects\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// failAt makes the first open fail as it reaches step, every time.
func failAt(t *testing.T, step string) {
	t.Helper()
	store.AtOpeningStep(func(at string) error {
		if at == step {
			return errInjected
		}
		return nil
	})
	t.Cleanup(func() { store.AtOpeningStep(nil) })
}

// openOnce opens root and closes it, and returns what it told of the backup.
func openOnce(root string) (store.FirstOpen, error) {
	s, err := store.OpenWorkspace(root)
	if err != nil {
		return store.FirstOpen{}, err
	}
	return s.FirstOpenBackup(), s.Close()
}

// withEarlierBackup leaves the backup of a try that stopped just after saving it.
func withEarlierBackup(t *testing.T, root string) {
	t.Helper()
	failAt(t, "backup saved")
	if _, err := openOnce(root); !errors.Is(err, errInjected) {
		t.Fatalf("err = %v", err)
	}
	store.AtOpeningStep(nil)
	if found := testenv.BackupsBeside(t, root); len(found) != 1 {
		t.Fatalf("backups = %v", found)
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

func records(t *testing.T, root string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var all string
	if err := db.QueryRow(`SELECT (SELECT group_concat(title,char(10)) FROM (SELECT title FROM applications ORDER BY title))
 || char(10) || (SELECT coalesce(group_concat(name,char(10)),'') FROM (SELECT name FROM preferences WHERE name NOT LIKE 'first_open_backup%' ORDER BY name))`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	return strings.Split(all, "\n")
}

// requireHeld checks that the backup told of holds what is in the Workspace now: its files,
// and records a restored copy opens with.
func requireHeld(t *testing.T, root string, told store.FirstOpen, changed string) {
	t.Helper()
	if told.Backup == "" || told.Gone {
		t.Fatalf("told %+v", told)
	}
	for _, name := range []string{changed, "profile/projects.md"} {
		is, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if held, err := os.ReadFile(filepath.Join(told.Backup, name)); err != nil || string(held) != string(is) {
			t.Errorf("the backup holds %s as %.40q (%v), and the Workspace as %.40q", name, held, err, is)
		}
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(told.Backup, restored); err != nil {
		t.Fatal(err)
	}
	if _, err := openOnce(restored); err != nil {
		t.Fatal(err)
	}
	if got, want := records(t, restored), records(t, root); !slices.Equal(got, want) {
		t.Errorf("the backup restores to %q, want %q", got, want)
	}
}

// stepsOf are the steps a first open of shape takes, with an earlier backup or without.
func stepsOf(shape, backup string) []string {
	steps := []string{"start"}
	if shape != "import" {
		steps = append(steps, "database opened")
	}
	return slices.Concat(steps, map[string][]string{"fresh": freshSteps, "reuse": reuseSteps}[backup], openingShapes[shape].after)
}

// opening is a copy of the Workspace of shape, with an earlier backup for "reuse".
func opening(t *testing.T, shape, backup string) (root string) {
	t.Helper()
	root = fixtureCopy(t, openingShapes[shape].fixture)
	if backup == "reuse" {
		withEarlierBackup(t, root)
	}
	return root
}

// eachOpening runs test for each shape of Workspace, with and without an earlier backup, at
// each step it takes. An upgrade differs from no upgrade only after the backup.
func eachOpening(t *testing.T, test func(t *testing.T, shape, root, step string)) {
	for _, shape := range slices.Sorted(maps.Keys(openingShapes)) {
		for _, backup := range []string{"fresh", "reuse"} {
			steps := stepsOf(shape, backup)
			if shape == "upgrade" {
				steps = openingShapes[shape].after
			}
			for _, step := range steps {
				t.Run(shape+"/"+backup+"/"+step, func(t *testing.T) {
					test(t, shape, opening(t, shape, backup), step)
				})
			}
		}
	}
}

// The steps the tests below run at are all there are, in this order.
func TestAFirstOpenTakesTheStepsThatAreTested(t *testing.T) {
	var all []string
	for shape := range openingShapes {
		for _, backup := range []string{"fresh", "reuse"} {
			t.Run(shape+"/"+backup, func(t *testing.T) {
				root := opening(t, shape, backup)
				var reached []string
				store.AtOpeningStep(func(at string) error { reached = append(reached, at); return nil })
				defer store.AtOpeningStep(nil)
				if _, err := openOnce(root); err != nil {
					t.Fatal(err)
				}
				if want := stepsOf(shape, backup); !slices.Equal(reached, want) {
					t.Errorf("steps = %q, want %q", reached, want)
				}
				all = append(all, reached...)
			})
		}
	}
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
		failAt(t, step)
		if _, err := openOnce(root); !errors.Is(err, errInjected) && !strings.Contains(fmt.Sprint(err), errInjected.Error()) {
			t.Fatalf("err = %v", err)
		}
		store.AtOpeningStep(nil)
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

// changeAt makes change once, as the first open reaches step.
func changeAt(t *testing.T, step string, change func()) {
	t.Helper()
	done := false
	store.AtOpeningStep(func(at string) error {
		if at == step && !done {
			done = true
			change()
		}
		return nil
	})
	t.Cleanup(func() {
		store.AtOpeningStep(nil)
		if !done {
			t.Errorf("never reached %q", step)
		}
	})
}

// Whenever another program changes files, the backup that the mark names holds the changes, and
// so do the records an import makes of them.
func TestFilesChangedAtAnyStepAreInTheBackup(t *testing.T) {
	title := regexp.MustCompile(`(?m)^title: .*$`)
	eachOpening(t, func(t *testing.T, shape, root, step string) {
		names, was := []string{"profile/projects.md"}, map[string]string{}
		found, err := filepath.Glob(filepath.Join(root, "jobs/*/*/meta.yml"))
		if err != nil {
			t.Fatal(err)
		}
		if shape == "import" {
			name, err := filepath.Rel(root, found[0])
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, filepath.ToSlash(name))
		}
		for _, name := range names {
			b, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			was[name] = string(b)
		}
		write := func(change func(string) string) {
			for _, name := range names {
				if err := os.WriteFile(filepath.Join(root, name), []byte(change(was[name])), 0o600); err != nil {
					t.Error(err)
				}
			}
		}
		changeAt(t, step, func() {
			write(func(text string) string { return title.ReplaceAllString(text, "title: Changed Meanwhile") + "\n" })
		})
		told, err := openOnce(root)
		if shape == "import" && step == "recovery folder published" {
			// What was imported and what is there now differ, and only the Owner knows which is
			// right. As in the last release, nothing goes on until they agree.
			if err == nil || !strings.Contains(err.Error(), names[1]) {
				t.Fatalf("err = %v, want one that names %s", err, names[1])
			}
			requireOpened(t, root, false)
			write(func(text string) string { return text })
			told, err = openOnce(root)
		}
		if err != nil {
			t.Fatal(err)
		}
		requireOpened(t, root, true)
		requireHeld(t, root, told, names[len(names)-1])
		imported := slices.Index(store.OpeningSteps(), step) > slices.Index(store.OpeningSteps(), "files taken for the import")
		if got := slices.Contains(records(t, root), "Changed Meanwhile"); shape == "import" && !imported && !got {
			t.Errorf("the change was not imported: %q", records(t, root))
		}
	})
}

// Whenever another program changes the database, the backup that the mark names holds that too.
func TestADatabaseChangedAtAnyStepIsInTheBackup(t *testing.T) {
	const theirs = "a_setting_of_another_program"
	eachOpening(t, func(t *testing.T, shape, root, step string) {
		if published := []string{"database published", "database opened", "recovery folder made", "database upgraded", "folders synced"}; shape == "import" && !slices.Contains(published, step) {
			return // there is no database yet
		}
		changeAt(t, step, func() {
			db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
			if err != nil {
				t.Error(err)
				return
			}
			if _, err = db.Exec("INSERT INTO preferences VALUES(?,'1')", theirs); err != nil {
				t.Error(err)
			}
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		told, err := openOnce(root)
		if err != nil {
			t.Fatal(err)
		}
		requireOpened(t, root, true)
		if got := records(t, root); !slices.Contains(got, theirs) {
			t.Errorf("the change is gone: %q", got)
		}
		if shape == "import" && step == "database published" {
			// It came before this Rolecall first read the database that the import made.
			return
		}
		requireHeld(t, root, told, "profile/projects.md")
	})
}

// A database that another program puts there while an import runs is not replaced.
func TestAnImportReplacesNoDatabaseThatAppears(t *testing.T) {
	root := fixtureCopy(t, openingShapes["import"].fixture)
	theirs, err := os.ReadFile("../../fixtures/v0.11-workspace/rolecall.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	changeAt(t, "Document versions published", func() {
		if err := os.WriteFile(filepath.Join(root, "rolecall.sqlite"), theirs, 0o600); err != nil {
			t.Error(err)
		}
	})
	want := records(t, fixtureCopy(t, "v0.11-workspace"))
	if _, err := openOnce(root); err != nil {
		t.Log(err)
	}
	if got := records(t, root); !slices.Equal(got, want) {
		t.Errorf("the database holds %q, want %q", got, want)
	}
}

// A program that never stops changing one of Rolecall's files stops the open, unmarked.
func TestAManagedFileThatKeepsChangingStopsTheOpen(t *testing.T) {
	root := fixtureCopy(t, "v0.11-workspace")
	n := 0
	store.AtOpeningStep(func(at string) error {
		if at != "folders synced" {
			return nil
		}
		n++
		return os.WriteFile(filepath.Join(root, "profile", "projects.md"), fmt.Appendf(nil, "%d", n), 0o600)
	})
	defer store.AtOpeningStep(nil)
	if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), "profile/projects.md") {
		t.Errorf("err = %v", err)
	}
	requireOpened(t, root, false)
}

// Every folder that has to be durable before the mark is, or there is no mark: also those of a
// backup that an earlier try saved, which may have stopped before it did this.
func TestAFolderThatCannotBeMadeDurableStopsTheMark(t *testing.T) {
	random := regexp.MustCompile(`(\.rolecall-[a-z]+-|-backup-v\d+-)[^/]*`)
	for _, shape := range slices.Sorted(maps.Keys(openingShapes)) {
		for _, path := range []string{"fresh", "reuse"} {
			prepare := func(t *testing.T) (root string, name func(string) string) {
				root = opening(t, shape, path)
				real, err := filepath.EvalSymlinks(filepath.Dir(root))
				if err != nil {
					t.Fatal(err)
				}
				return root, func(dir string) string {
					for _, parent := range []string{real, filepath.Dir(root)} {
						if rel, ok := strings.CutPrefix(dir, parent); ok {
							return random.ReplaceAllString("beside"+filepath.ToSlash(rel), "$1*")
						}
					}
					return dir
				}
			}
			var mu sync.Mutex
			synced := map[string]bool{}
			root, name := prepare(t)
			store.SyncingDir(func(dir string) error {
				mu.Lock()
				defer mu.Unlock()
				synced[name(dir)] = true
				return nil
			})
			_, err := openOnce(root)
			store.SyncingDir(nil)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"beside", "beside/workspace"}
			if path == "fresh" {
				want = append(want, "beside/.rolecall-copy-*", "beside/.rolecall-copy-*/profile")
			} else {
				for dir := range synced {
					if strings.HasPrefix(dir, "beside/workspace-backup-v") {
						want = append(want, dir)
					}
				}
				if len(want) < 4 {
					t.Errorf("%s: the earlier backup was not made durable: %q", shape, slices.Sorted(maps.Keys(synced)))
				}
			}
			for _, dir := range want {
				if !synced[dir] {
					t.Errorf("%s/%s: %s was not made durable", shape, path, dir)
				}
			}
			for _, dir := range slices.Sorted(maps.Keys(synced)) {
				// One folder of many alike is enough, and so is one Workspace that is not imported.
				if strings.Count(dir, "/") > 2 || shape == "upgrade" {
					continue
				}
				t.Run(shape+"/"+path+"/"+strings.ReplaceAll(dir, "/", ">"), func(t *testing.T) {
					root, name := prepare(t)
					store.SyncingDir(func(at string) error {
						if name(at) == dir {
							return errInjected
						}
						return nil
					})
					defer store.SyncingDir(nil)
					if _, err := openOnce(root); err == nil || !strings.Contains(err.Error(), errInjected.Error()) {
						t.Errorf("err = %v", err)
					}
					requireOpened(t, root, false)
					store.SyncingDir(nil)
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
		}
	}
}
