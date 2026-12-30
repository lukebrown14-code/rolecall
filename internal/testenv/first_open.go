package testenv

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Names of the Workspace files these checks treat apart. The lock and SQLite's own side files
// come and go with any open, and hold nothing of the Owner's.
const (
	databaseFile = "rolecall.sqlite"
	lockFile     = ".rolecall-lock"
)

// ExistingWorkspaces are the Workspaces an Owner may bring to V1, by name. Each function puts
// a fresh one in a folder of its own, so whatever appears beside it was put there by Rolecall,
// and returns its root. fixtures is the path to the repository's fixtures folder.
func ExistingWorkspaces(fixtures string) map[string]func(testing.TB) string {
	return map[string]func(testing.TB) string{
		// Its database already has the format this build uses.
		"last release before V1": func(t testing.TB) string {
			return BeforeV1Workspace(t, fixtures)
		},
		// Restored by a release whose backups left the recovery folder out. Opening one adds
		// that folder, which must not happen before the backup either.
		"without its recovery folder": func(t testing.TB) string {
			root := BeforeV1Workspace(t, fixtures)
			if err := os.RemoveAll(filepath.Join(root, ".rolecall-original")); err != nil {
				t.Fatal(err)
			}
			return root
		},
		// v0.7.4 and earlier: text files and no database, which the first open imports.
		"before the database": func(t testing.TB) string {
			return besideNothing(t, filepath.Join(fixtures, "restart-workspace"))
		},
	}
}

// BeforeV1Workspace is a copy of the Workspace v0.11.2 left, with nothing beside it.
func BeforeV1Workspace(t testing.TB, fixtures string) string {
	t.Helper()
	return besideNothing(t, filepath.Join(fixtures, "v0.11-workspace"))
}

func besideNothing(t testing.TB, src string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	return root
}

// BackupsBeside are the automatic backups next to the Workspace at root, named as ADR-0021
// says: <workspace>-backup-...
func BackupsBeside(t testing.TB, root string) []string {
	t.Helper()
	found, err := filepath.Glob(root + "-backup-*")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// WorkspaceState is every file and folder under root with its permissions and contents, so
// that two states are equal only when nothing changed.
func WorkspaceState(t testing.TB, root string) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if name == lockFile || strings.HasPrefix(name, databaseFile+"-") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		state[rel] = info.Mode().String()
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		state[rel] += fmt.Sprintf(" %x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// RequireUnchanged fails when the Workspace at root is not as before recorded it.
func RequireUnchanged(t testing.TB, root string, before map[string]string) {
	t.Helper()
	after := WorkspaceState(t, root)
	for name, was := range before {
		if now, ok := after[name]; !ok {
			t.Errorf("%s was removed", name)
		} else if now != was {
			t.Errorf("%s changed", name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			t.Errorf("%s was added", name)
		}
	}
}

// records is every row of every table in root's database, and its version, or nothing when
// root has no database.
func records(t testing.TB, root string) []string {
	t.Helper()
	path := filepath.Join(root, databaseFile)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var found []string
	read := func(label, query string) {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		for rows.Next() {
			if err := rows.Scan(targets...); err != nil {
				t.Fatal(err)
			}
			found = append(found, fmt.Sprintf("%s: %q", label, values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	read("version", "PRAGMA user_version")
	read("schema", "SELECT name FROM sqlite_schema WHERE type='table'")
	tables := slices.Clone(found[1:])
	for _, table := range tables {
		name := strings.Trim(strings.TrimPrefix(table, "schema: "), `[]"`)
		read(name, `SELECT * FROM "`+name+`"`)
	}
	slices.Sort(found)
	return found
}

// FirstOpen is what every way of starting Rolecall promises an Owner with a Workspace from
// before V1 (ADR-0025). open starts Rolecall on root as that way does, closes it, and reports
// whether the Workspace opened and what Rolecall told whoever started it.
func FirstOpen(t *testing.T, fixtures string, open func(t *testing.T, root string) (opened bool, told string)) {
	workspaces := ExistingWorkspaces(fixtures)
	for _, name := range slices.Sorted(maps.Keys(workspaces)) {
		t.Run(name, func(t *testing.T) {
			t.Run("saves one full backup", func(t *testing.T) {
				root := workspaces[name](t)
				files, rows := WorkspaceState(t, root), records(t, root)

				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open: %s", told)
				}
				backups := BackupsBeside(t, root)
				if len(backups) != 1 {
					t.Fatalf("backups after the first open = %v, want 1", backups)
				}
				requireFull(t, backups[0], files, rows)

				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open again: %s", told)
				}
				if again := BackupsBeside(t, root); !slices.Equal(again, backups) {
					t.Fatalf("backups after the second open = %v, want only %v", again, backups)
				}
				// The Owner may move a backup elsewhere, which is not a reason for another.
				if err := os.Rename(backups[0], filepath.Join(t.TempDir(), "kept")); err != nil {
					t.Fatal(err)
				}
				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open without its backup beside it: %s", told)
				}
				if again := BackupsBeside(t, root); len(again) != 0 {
					t.Errorf("backed up again once the first was moved: %v", again)
				}
			})
			t.Run("does not open when it cannot save one", func(t *testing.T) {
				root := workspaces[name](t)
				before := WorkspaceState(t, root)
				allow := refuseNewFiles(t, filepath.Dir(root))

				opened, told := open(t, root)
				if opened {
					t.Error("Workspace opened without a backup")
				} else if !strings.Contains(strings.ToLower(told), "back up") {
					t.Errorf("the Owner was not told the backup failed: %q", told)
				}
				RequireUnchanged(t, root, before)

				// A refused open is not the first open: the backup is still owed.
				allow()
				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open once the folder could be written: %s", told)
				}
				if backups := BackupsBeside(t, root); len(backups) != 1 {
					t.Errorf("backups once the folder could be written = %v, want 1", backups)
				}
			})
		})
	}
}

// requireFull checks that backup holds each file and record the Workspace had before V1 opened
// it and, when it had a database, that Rolecall can restore it.
func requireFull(t testing.TB, backup string, files map[string]string, rows []string) {
	t.Helper()
	contents := func(state string) string {
		_, sum, _ := strings.Cut(state, " ")
		return sum
	}
	saved := WorkspaceState(t, backup)
	for name, was := range files {
		// The database is copied by its records, not its bytes.
		if name == databaseFile || contents(was) == "" {
			continue
		}
		if now, ok := saved[name]; !ok {
			t.Errorf("backup is missing %s", name)
		} else if contents(now) != contents(was) {
			t.Errorf("backup holds a different %s", name)
		}
	}
	if rows == nil {
		return
	}
	if got := records(t, backup); !slices.Equal(got, rows) {
		t.Errorf("backup holds different records from the Workspace before it opened:\n got %d rows\nwant %d rows", len(got), len(rows))
	}
	if err := store.RestoreBackup(backup, filepath.Join(t.TempDir(), "restored")); err != nil {
		t.Errorf("backup does not restore: %v", err)
	}
}

// refuseNewFiles makes dir a folder nothing can be added to, until allow is called or the
// test ends. It skips the test where permissions do not stop this user, such as for root.
func refuseNewFiles(t testing.TB, dir string) (allow func()) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	allow = func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(allow)
	probe := filepath.Join(dir, "probe")
	if os.WriteFile(probe, nil, 0o600) == nil {
		_ = os.Remove(probe)
		t.Skip("this user can write to a read-only folder")
	}
	return allow
}
