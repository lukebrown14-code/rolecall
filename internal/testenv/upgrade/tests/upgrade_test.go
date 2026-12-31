package upgrade_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/testenv/upgrade"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const fixtures = "../../../../fixtures"

// Those made to hold something in every place an Owner can put it
// (fixtures/old-releases/README.md). The damage tests use them.
const (
	fullDatabase = "v0.11.2, every place filled"
	fullLast     = "v0.12, every place filled"
	// The same at version 4, as main wrote it before v0.12 kept form records.
	beforeForms = "v0.12 before form records"
	fullFiles   = "before the database, every place filled"
	// Made from v0.7.4's, with Applications added that kept no Status history.
	emptyHistories = "before the database, an empty Status history"
)

// releaseFolders are the Workspaces under fixtures/old-releases that the comparison takes
// from a folder, by name.
var releaseFolders = map[string]string{
	"v0.7.4":     "old-releases/v0.7.4",
	"v0.8.0":     "old-releases/v0.8.0",
	"v0.9.0":     "old-releases/v0.9.0",
	"v0.10.1":    "old-releases/v0.10.1",
	fullDatabase: "old-releases/v0.11.2-full",
	fullLast:     "old-releases/v0.12-full",
	fullFiles:    "old-releases/v0.7.4-full",
}

// collected are the Workspaces old releases left, by name. #523 collected the releases'.
func collected() map[string]func(testing.TB) string {
	found := testenv.ExistingWorkspaces(fixtures)
	// v0.7.4 read a record with no Status history as a Lead (#617).
	found[emptyHistories] = func(t testing.TB) string {
		t.Helper()
		root := testenv.EmptyHistoryWorkspace(t, fixtures)
		fixTimes(t, root)
		return root
	}
	// What v0.7.4 opened and an import keeps apart from its records (#636).
	for name, cases := range oldDetailWorkspaces() {
		found[name] = func(t testing.TB) string {
			t.Helper()
			root := testenv.OldDetailsWorkspace(t, fixtures, cases...)
			fixTimes(t, root)
			return root
		}
	}
	for name, folder := range releaseFolders {
		found[name] = func(t testing.TB) string {
			t.Helper()
			root := filepath.Join(t.TempDir(), "workspace")
			copyFolder(t, filepath.Join(fixtures, filepath.FromSlash(folder)), root)
			fixTimes(t, root)
			return root
		}
	}
	found[beforeForms] = func(t testing.TB) string {
		t.Helper()
		root := found[fullLast](t)
		write(t, root, "DROP TABLE application_form_files", "DROP TABLE application_form_items", "DROP TABLE application_forms", "PRAGMA user_version=4")
		fixTimes(t, root)
		return root
	}
	return found
}

// allOldDetails names the Workspace with every one of testenv.OldDetailCases.
const allOldDetails = "before the database, all four old details"

func oldDetailWorkspaces() map[string][]string {
	found := map[string][]string{allOldDetails: testenv.OldDetailCases}
	for _, name := range testenv.OldDetailCases {
		found["before the database, "+name] = []string{name}
	}
	return found
}

// copyFolder copies a Workspace, keeping each file's time.
func copyFolder(t testing.TB, src, dest string) {
	t.Helper()
	if err := os.CopyFS(dest, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	eachFile(t, src, func(rel string, info fs.FileInfo) error {
		return os.Chtimes(filepath.Join(dest, rel), info.ModTime(), info.ModTime())
	})
}

func eachFile(t testing.TB, root string, act func(rel string, info fs.FileInfo) error) {
	t.Helper()
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		return act(rel, info)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// writtenAt is the time every file of a collected Workspace is given, as a checkout gives
// none that says anything. An attached Cover letter is an hour older, so that its draft is
// the newer and it shows as stale; an attached Resume counts.
var writtenAt = time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)

func fixTimes(t testing.TB, root string) {
	t.Helper()
	eachFile(t, root, func(rel string, _ fs.FileInfo) error {
		at := writtenAt
		if older, _ := path.Match("jobs/*/*/attached/cover-letter/*", filepath.ToSlash(rel)); older {
			at = at.Add(-time.Hour)
		}
		return os.Chtimes(filepath.Join(root, rel), at, at)
	})
}

// upgraded is one Workspace as it was, as this build left it, and what the upgrade did.
type upgraded struct {
	original upgrade.Original
	root     string
	upgrade  upgrade.Upgrade
}

var (
	upgradesMu sync.Mutex
	upgrades   = map[string]func() (upgraded, error){}
)

// upgradedOnce upgrades the named Workspace once for every test that asks. A test that
// changes it works on a copy.
func upgradedOnce(t *testing.T, name string) upgraded {
	t.Helper()
	upgradesMu.Lock()
	once, ok := upgrades[name]
	if !ok {
		once = sync.OnceValues(func() (upgraded, error) {
			dir, err := os.MkdirTemp("", "rolecall-upgrade-*")
			if err != nil {
				return upgraded{}, err
			}
			testenv.RegisterCleanup(func() { _ = os.RemoveAll(dir) })
			root := filepath.Join(dir, "workspace")
			copyFolder(t, collected()[name](t), root)
			original := upgrade.Read(t, root)
			done, err := opened(t, root)
			return upgraded{original, root, done}, err
		})
		upgrades[name] = once
	}
	upgradesMu.Unlock()
	u, err := once()
	if err != nil {
		t.Fatal(err)
	}
	if u.root == "" {
		t.Fatal("the upgrade failed in another test")
	}
	return u
}

// open opens the Workspace as Rolecall does, which upgrades it, and closes it.
func open(root string) error {
	s, err := store.OpenWorkspace(root)
	if err != nil {
		return err
	}
	_, err = s.Scan()
	return errors.Join(err, s.Close())
}

// opened upgrades the Workspace at root, and is when it did and the one backup it saved.
func opened(t testing.TB, root string) (upgrade.Upgrade, error) {
	t.Helper()
	done := upgrade.Upgrade{Began: time.Now()}
	if err := open(root); err != nil {
		return done, err
	}
	done.Ended = time.Now()
	backups := testenv.BackupsBeside(t, root)
	if len(backups) != 1 {
		return done, errors.New("the upgrade did not save one backup")
	}
	done.Backup = backups[0]
	return done, nil
}

func nothing(t *testing.T, what string, differences []string) {
	t.Helper()
	for _, d := range differences {
		t.Errorf("%s: %s", what, d)
	}
}

// oldReleases are the Workspaces the comparison runs on, by name. It runs on every system, so
// a name missing here, or a folder missing, or a test that skips, fails.
var oldReleases = []string{
	"v0.7.4", "v0.8.0", "v0.9.0", "v0.10.1", "v0.11.2", "last release before V1", "without its recovery folder",
	"before the database", fullDatabase, fullLast, beforeForms, fullFiles, emptyHistories, allOldDetails,
	"before the database, " + testenv.UnknownKeys, "before the database, " + testenv.OddFollowUp,
	"before the database, " + testenv.UnlistedOnly, "before the database, " + testenv.NoRecord,
}

// failIfSkipped makes a skip of t a failure, so that a comparison which does not run cannot
// pass.
func failIfSkipped(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		if t.Skipped() {
			t.Error("skipped: a comparison that does not run cannot pass")
		}
	})
}

// TestEveryOldReleaseIsCompared fails if the Workspaces the comparison runs on are not exactly
// oldReleases, or if one of them is not there.
func TestEveryOldReleaseIsCompared(t *testing.T) {
	t.Parallel()
	failIfSkipped(t)
	want := slices.Clone(oldReleases)
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(collected())); !slices.Equal(got, want) {
		t.Fatalf("the comparison runs on %q, want %q", got, want)
	}
	for name, folder := range releaseFolders {
		if info, err := os.Stat(filepath.Join(fixtures, filepath.FromSlash(folder))); err != nil || !info.IsDir() {
			t.Errorf("%s: its folder %s is not there: %v", name, folder, err)
		}
	}
}

func TestUpgradingACollectedWorkspaceLosesNothing(t *testing.T) {
	t.Parallel()
	failIfSkipped(t)
	for _, name := range slices.Sorted(maps.Keys(collected())) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			failIfSkipped(t)
			u := upgradedOnce(t, name)
			nothing(t, "upgraded", upgrade.Differences(u.original, u.root, u.upgrade))
			nothing(t, "schema", upgrade.SchemaProblems(t, u.root))

			// The backup the upgrade saved gives back what was there.
			restored := filepath.Join(t.TempDir(), "restored")
			// A copy of a Workspace from before the database may have no seal, and is used
			// as it is.
			_, err := os.Stat(filepath.Join(u.upgrade.Backup, "rolecall-backup.sha256"))
			if errors.Is(err, fs.ErrNotExist) && !u.original.HasDatabase() {
				copyFolder(t, u.upgrade.Backup, restored)
			} else if err := store.RestoreBackup(u.upgrade.Backup, restored); err != nil {
				t.Fatal(err)
			}
			want := u.original.AfterRestore()
			nothing(t, "restored", upgrade.Unopened(t, want, restored))
			done, err := opened(t, restored)
			if err != nil {
				t.Fatal(err)
			}
			nothing(t, "restored and upgraded", upgrade.Differences(want, restored, done))
		})
	}
}

// A new Workspace has the schema this build makes from nothing, which an upgraded one need
// not have.
func TestEveryTableAndColumnIsComparedOrLeftOut(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	nothing(t, "a new Workspace", upgrade.SchemaProblems(t, root))
}
