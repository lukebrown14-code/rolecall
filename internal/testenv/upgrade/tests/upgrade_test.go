package upgrade_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/testenv/upgrade"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const fixtures = "../../../../fixtures"

// The two made to hold something in every place an Owner can put it
// (fixtures/old-releases/README.md). The damage tests use them.
const (
	fullDatabase = "v0.11.2, every place filled"
	fullFiles    = "before the database, every place filled"
)

// collected are the Workspaces old releases left, by name. #523 collected the releases'.
func collected() map[string]func(testing.TB) string {
	found := testenv.ExistingWorkspaces(fixtures)
	for name, folder := range map[string]string{
		"v0.7.4":     "old-releases/v0.7.4",
		"v0.8.0":     "old-releases/v0.8.0",
		"v0.9.0":     "old-releases/v0.9.0",
		"v0.10.1":    "old-releases/v0.10.1",
		fullDatabase: "old-releases/v0.11.2-full",
		fullFiles:    "old-releases/v0.7.4-full",
	} {
		found[name] = func(t testing.TB) string {
			t.Helper()
			root := filepath.Join(t.TempDir(), "workspace")
			copyFolder(t, filepath.Join(fixtures, filepath.FromSlash(folder)), root)
			return root
		}
	}
	return found
}

func copyFolder(t testing.TB, src, dest string) {
	t.Helper()
	if err := os.CopyFS(dest, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
}

// upgraded is one Workspace as it was, as this build left it, and the backup it saved first.
type upgraded struct {
	original     upgrade.Original
	root, backup string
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
			if err := os.CopyFS(root, os.DirFS(collected()[name](t))); err != nil {
				return upgraded{}, err
			}
			original := upgrade.Read(t, root)
			if err := open(root); err != nil {
				return upgraded{}, err
			}
			backups := testenv.BackupsBeside(t, root)
			if len(backups) != 1 {
				return upgraded{}, errors.New("the upgrade did not save one backup")
			}
			return upgraded{original, root, backups[0]}, nil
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

func nothing(t *testing.T, what string, differences []string) {
	t.Helper()
	for _, d := range differences {
		t.Errorf("%s: %s", what, d)
	}
}

func TestUpgradingACollectedWorkspaceLosesNothing(t *testing.T) {
	t.Parallel()
	for _, name := range slices.Sorted(maps.Keys(collected())) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			u := upgradedOnce(t, name)
			nothing(t, "upgraded", upgrade.Differences(u.original, u.root))
			nothing(t, "schema", upgrade.SchemaProblems(t, u.root))

			// The backup the upgrade saved gives back what was there.
			restored := filepath.Join(t.TempDir(), "restored")
			// A copy of a Workspace from before the database may have no seal, and is used
			// as it is.
			_, err := os.Stat(filepath.Join(u.backup, "rolecall-backup.sha256"))
			if errors.Is(err, fs.ErrNotExist) && !u.original.HasDatabase() {
				copyFolder(t, u.backup, restored)
			} else if err := store.RestoreBackup(u.backup, restored); err != nil {
				t.Fatal(err)
			}
			want := u.original.AfterRestore()
			nothing(t, "restored", upgrade.Unopened(t, want, restored))
			if err := open(restored); err != nil {
				t.Fatal(err)
			}
			nothing(t, "restored and upgraded", upgrade.Differences(want, restored))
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
