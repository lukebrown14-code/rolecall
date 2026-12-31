package testenv

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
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
		// Its database has the format of the release before that one, which this build upgrades.
		"v0.11.2": func(t testing.TB) string {
			return besideNothing(t, filepath.Join(fixtures, "v0.11-workspace"))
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
			return BeforeDatabaseWorkspace(t, fixtures)
		},
	}
}

// BeforeV1Workspace is a copy of the Workspace v0.12 left, with nothing beside it.
func BeforeV1Workspace(t testing.TB, fixtures string) string {
	t.Helper()
	return besideNothing(t, filepath.Join(fixtures, "v0.12-workspace"))
}

// BeforeDatabaseWorkspace is the same Workspace as v0.7.4 and earlier kept it: the files
// v0.11.2 imported, which it left in the recovery folder, without what the import added.
func BeforeDatabaseWorkspace(t testing.TB, fixtures string) string {
	t.Helper()
	root := besideNothing(t, filepath.Join(fixtures, "v0.11-workspace", ".rolecall-original"))
	for _, added := range []string{databaseFile, ".versions"} {
		if err := os.RemoveAll(filepath.Join(root, added)); err != nil {
			t.Fatal(err)
		}
	}
	return root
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

// Before is a Workspace as it was before V1 first opened it.
type Before struct {
	// State is what WorkspaceState saw.
	State map[string]string
	// rows are its database's records. A Workspace from before the database has none.
	rows []string
	// imported are the records importing it gives, for a Workspace from before the database.
	imported []string
}

// RecordBefore records the Workspace at root without opening it.
func RecordBefore(t testing.TB, root string) Before {
	t.Helper()
	before := Before{State: WorkspaceState(t, root)}
	var err error
	if _, hasDatabase := before.State[databaseFile]; hasDatabase {
		before.rows, err = records(root)
	} else {
		// Imported from a copy, so that root stays unopened.
		before.imported, err = importedRecords(besideNothing(t, root))
	}
	if err != nil {
		t.Fatal(err)
	}
	return before
}

// DataProblem is how the Workspace at root differs from the one before recorded, or nil when
// its records and files are the same. The Workspace may be open. A file that was added is not
// a difference. Before must have come from a Workspace with a database.
func DataProblem(t testing.TB, root string, before Before) error {
	t.Helper()
	now, err := records(root)
	if err != nil {
		return err
	}
	if !slices.Equal(now, before.rows) {
		err = fmt.Errorf("the records changed: %d rows, was %d", len(now), len(before.rows))
	}
	return errors.Join(err, holdsFiles(t, root, before.State))
}

// records is every row of every table in root's database, and its version.
func records(root string) ([]string, error) {
	return readRecords(root, func(db *sql.DB) ([]string, error) {
		tables, err := column(db, "SELECT name FROM sqlite_schema WHERE type='table'")
		if err != nil {
			return nil, err
		}
		version, err := column(db, "PRAGMA user_version")
		if err != nil {
			return nil, err
		}
		found := []string{"version " + version[0]}
		for _, table := range tables {
			rows, err := tableRows(db, table, nil, nil)
			if err != nil {
				return nil, err
			}
			found = append(found, rows...)
		}
		return found, nil
	})
}

// importedTables hold what an import reads from the Owner's files. The rest are Rolecall's
// own notes, such as when it first opened the Workspace, and may differ between two imports.
var importedTables = []string{
	"applications", "application_contacts", "application_sent_files", "status_history", "document_versions",
	"profile_sections", "profile_records", "profile_versions", "setting_items", "tracks",
}

// importTimes are the columns that say when the import ran.
var importTimes = []string{"created", "recorded"}

// importedRecords opens the Workspace at root, which imports it, and reads what it imported.
func importedRecords(root string) ([]string, error) {
	if err := opens(root); err != nil {
		return nil, err
	}
	return readRecords(root, func(db *sql.DB) ([]string, error) {
		// Two imports give a Track different ids, so it is compared by its name.
		tracks, err := trackNames(db)
		if err != nil {
			return nil, err
		}
		var found []string
		for _, table := range importedTables {
			rows, err := tableRows(db, table, importTimes, tracks)
			if err != nil {
				return nil, err
			}
			found = append(found, rows...)
		}
		return found, nil
	})
}

// trackNames are the Tracks' names by id.
func trackNames(db *sql.DB) (map[string]string, error) {
	rows, err := db.Query("SELECT id,name FROM tracks")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

// opens reports whether Rolecall opens the Workspace at root and reads every Application.
func opens(root string) error {
	s, err := store.OpenWorkspace(root)
	if err != nil {
		return err
	}
	_, err = s.Scan()
	return errors.Join(err, s.Close())
}

func readRecords(root string, read func(*sql.DB) ([]string, error)) ([]string, error) {
	db, err := sql.Open("sqlite", store.DatabaseURL(filepath.ToSlash(filepath.Join(root, databaseFile)), "mode=ro"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	found, err := read(db)
	slices.Sort(found)
	return found, err
}

// column is the first column of each row query finds.
func column(db *sql.DB, query string) ([]string, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var found []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		found = append(found, value)
	}
	return found, rows.Err()
}

// tableRows is every row of table as text, without the columns named in except. With
// tracks, a Track id is written as the name it has there, and one it lacks is an error.
func tableRows(db *sql.DB, table string, except []string, tracks map[string]string) ([]string, error) {
	rows, err := db.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values, targets := make([]any, len(columns)), make([]any, len(columns))
	for i := range values {
		targets[i] = &values[i]
	}
	var found []string
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := table
		for i, name := range columns {
			if !slices.Contains(except, name) {
				value := fmt.Sprint(values[i])
				if tracks != nil && values[i] != nil && (name == "track_id" || table == "tracks" && name == "id") {
					track, ok := tracks[value]
					if !ok {
						return nil, fmt.Errorf("%s names the Track id %s, which no Track has", table, value)
					}
					value = track
				}
				row += fmt.Sprintf(" %s=%q", name, value)
			}
		}
		found = append(found, row)
	}
	return found, rows.Err()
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
				before := RecordBefore(t, root)

				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open: %s", told)
				}
				backups := BackupsBeside(t, root)
				if len(backups) != 1 {
					t.Fatalf("backups after the first open = %v, want 1", backups)
				}
				RequireFullBackup(t, root, backups[0], before)
				full := WorkspaceState(t, backups[0])

				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open again: %s", told)
				}
				if again := BackupsBeside(t, root); !slices.Equal(again, backups) {
					t.Fatalf("backups after the second open = %v, want only %v", again, backups)
				}
				// The Owner may move a backup elsewhere, which is not a reason for another.
				kept := filepath.Join(t.TempDir(), "kept")
				if err := os.Rename(backups[0], kept); err != nil {
					t.Fatal(err)
				}
				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open without its backup beside it: %s", told)
				}
				if again := BackupsBeside(t, root); len(again) != 0 {
					t.Errorf("backed up again once the first was moved: %v", again)
				}
				if err := sameState(full, WorkspaceState(t, kept)); err != nil {
					t.Errorf("the full backup changed later: %v", err)
				}
			})
			t.Run("does not open when it cannot save one", func(t *testing.T) {
				root := workspaces[name](t)
				before := RecordBefore(t, root)
				allow := RefuseNewFiles(t, filepath.Dir(root))

				opened, told := open(t, root)
				if opened {
					t.Error("Workspace opened without a backup")
				} else if !SaysBackupFailed(told, root) {
					t.Errorf("the Owner was not told the backup failed: %q", told)
				}
				RequireUnchanged(t, root, before.State)

				// A refused open is not the first open: the backup is still owed.
				allow()
				if opened, told := open(t, root); !opened {
					t.Fatalf("Workspace did not open once the folder could be written: %s", told)
				}
				RequireOneFullBackup(t, root, before)
			})
		})
	}
}

// SaysBackupFailed reports whether told, which Rolecall said on refusing the Workspace at
// root, mentions the backup. The path of a test's own folder, which may, does not count.
func SaysBackupFailed(told, root string) bool {
	told = strings.ToLower(strings.ReplaceAll(told, filepath.Dir(root), ""))
	return strings.Contains(told, "back up") || strings.Contains(told, "backup")
}

// RequireOneFullBackup fails unless there is one backup beside the Workspace at root, and it
// is a full one.
func RequireOneFullBackup(t testing.TB, root string, before Before) {
	t.Helper()
	backups := BackupsBeside(t, root)
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want 1", backups)
	}
	RequireFullBackup(t, root, backups[0], before)
}

// RequireFullBackup fails when BackupProblem finds something wrong with backup.
func RequireFullBackup(t testing.TB, root, backup string, before Before) {
	t.Helper()
	if err := BackupProblem(t, root, backup, before); err != nil {
		t.Errorf("%s is not a full backup: %v", filepath.Base(backup), err)
	}
}

// BackupProblem is why backup could not give the Owner back the Workspace that before
// recorded, or nil when it could. The backup must hold every file and restore to a Workspace
// that opens with the same records, and still do so after every file in the live Workspace at
// root is overwritten: a backup that shares a file with it is lost with it. The live files are
// put back afterwards, so nothing may have the Workspace open.
func BackupProblem(t testing.TB, root, backup string, before Before) error {
	t.Helper()
	was := WorkspaceState(t, backup)
	if err := restores(t, backup, before); err != nil {
		return err
	}
	putBack := overwriteFiles(t, root)
	defer putBack()
	// The same bytes restore to the same Workspace, so it is not restored and opened again.
	if err := sameState(was, WorkspaceState(t, backup)); err != nil {
		return fmt.Errorf("after the live Workspace was edited: backup: %w", err)
	}
	return nil
}

// sameState reports what is missing, different or new in now, the database included.
func sameState(was, now map[string]string) error {
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(was)) {
		if found, ok := now[name]; !ok {
			problems = append(problems, fmt.Errorf("%s is missing", name))
		} else if found != was[name] {
			problems = append(problems, fmt.Errorf("%s is different", name))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if _, ok := was[name]; !ok {
			problems = append(problems, fmt.Errorf("%s is new", name))
		}
	}
	return errors.Join(problems...)
}

// RestoreProblem is the part of BackupProblem that leaves the live Workspace alone, so it may
// be open: why backup does not restore to the Workspace that before recorded, or nil.
func RestoreProblem(t testing.TB, backup string, before Before) error {
	t.Helper()
	return restores(t, backup, before)
}

func restores(t testing.TB, backup string, before Before) error {
	t.Helper()
	if err := holdsFiles(t, backup, before.State); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	// A copy of a Workspace from before the database may have no seal, and is used as it is.
	_, err := os.Lstat(filepath.Join(backup, "rolecall-backup.sha256"))
	if before.rows == nil && errors.Is(err, os.ErrNotExist) {
		err = os.CopyFS(restored, os.DirFS(backup))
	} else {
		err = store.RestoreBackup(backup, restored)
	}
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	var got []string
	want := before.rows
	if want != nil {
		// Read before opening, which may upgrade the records.
		if got, err = records(restored); err == nil {
			err = opens(restored)
		}
	} else {
		want = before.imported
		got, err = importedRecords(restored)
	}
	if err != nil {
		return fmt.Errorf("open the restored Workspace: %w", err)
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("the restored Workspace has different records: got %d rows, want %d", len(got), len(want))
	}
	if err := holdsFiles(t, restored, before.State); err != nil {
		return fmt.Errorf("restored Workspace: %w", err)
	}
	return nil
}

// holdsFiles reports the files in state that the folder at root lacks or holds differently.
// The database is compared by its records, not its bytes.
func holdsFiles(t testing.TB, root string, state map[string]string) error {
	t.Helper()
	now := WorkspaceState(t, root)
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(state)) {
		_, want, isFile := strings.Cut(state[name], " ")
		if !isFile || name == databaseFile {
			continue
		}
		if found, ok := now[name]; !ok {
			problems = append(problems, fmt.Errorf("%s is missing", name))
		} else if _, got, _ := strings.Cut(found, " "); got != want {
			problems = append(problems, fmt.Errorf("%s is different", name))
		}
	}
	return errors.Join(problems...)
}

// overwriteFiles writes over every file under root in place, as an edit does, so that a hard
// link or symbolic link to one changes with it. putBack undoes that the same way.
func overwriteFiles(t testing.TB, root string) (putBack func()) {
	t.Helper()
	type file struct {
		path string
		data []byte
		info fs.FileInfo
	}
	var files []file
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || entry.Name() == lockFile {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		files = append(files, file{path, data, info})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	putBack = func() {
		for _, f := range files {
			err := os.WriteFile(f.path, f.data, f.info.Mode().Perm())
			if err = errors.Join(err, os.Chtimes(f.path, f.info.ModTime(), f.info.ModTime())); err != nil {
				t.Error(err)
			}
		}
	}
	for _, f := range files {
		if err := os.WriteFile(f.path, []byte("edited after the backup"), f.info.Mode().Perm()); err != nil {
			putBack()
			t.Fatal(err)
		}
	}
	return putBack
}

// RefuseNewFiles makes dir a folder nothing can be added to, until allow is called or the
// test ends. It skips the test where permissions do not stop this user, such as for root.
func RefuseNewFiles(t testing.TB, dir string) (allow func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows ignores a folder's permissions, which this uses to refuse the backup (#533)")
	}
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
