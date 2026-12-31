package store_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An earlier V1 that could not mark a v0.11 Workspace, such as one with a read-only database,
// left a backup of it as it was, whatever was wrong with it. This build reuses that backup
// only when it may upgrade what it holds.
func TestAnUpgradeChecksTheRecordsOfABackupItReuses(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		harm    func(t *testing.T, root string)
		refused bool
	}{
		"nothing wrong": {harm: func(*testing.T, string) {}},
		"a database that SQLite cannot copy": {refused: true, harm: func(t *testing.T, root string) {
			harmDatabase(t, root, "PRAGMA journal_mode=DELETE", "VACUUM", "CREATE TABLE damaged(name TEXT)", "INSERT INTO damaged VALUES('one')")
			// With no page free, the new table's one page is the file's last.
			path := filepath.Join(root, "rolecall.sqlite")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for i := len(data) - (int(data[16])<<8 | int(data[17])); i < len(data); i++ {
				data[i] = 0xFF
			}
			write(t, path, string(data))
		}},
		"a database that copies but fails its check": {refused: true, harm: func(t *testing.T, root string) {
			harmDatabase(t, root, "PRAGMA ignore_check_constraints=ON", "CREATE TABLE damaged(n INTEGER CHECK(n>0))", "INSERT INTO damaged VALUES(-1)")
		}},
		"an edited submitted PDF": {refused: true, harm: func(t *testing.T, root string) {
			found, err := filepath.Glob(filepath.Join(root, "jobs", "*", "*", "sent", "out", "*.pdf"))
			if err != nil || len(found) == 0 {
				t.Fatal("no submitted PDF", err)
			}
			write(t, found[0], "%PDF-1.4 edited")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := fixtureCopy(t, "v0.11-workspace")
			c.harm(t, root)
			if err := store.BackupAsFound(root); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "rolecall.sqlite")
			was, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(root)
			if err == nil {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			}
			if refused := err != nil; refused != c.refused {
				t.Errorf("refused = %v, want %v: %v", refused, c.refused, err)
			}
			if backups := testenv.BackupsBeside(t, root); len(backups) != 1 {
				t.Errorf("backups = %v, want the earlier one alone", backups)
			}
			if now, err := os.ReadFile(path); err != nil || c.refused && string(now) != string(was) {
				t.Errorf("the refused database changed: %v", err)
			}
		})
	}
}

// harmDatabase runs statements on root's database, on one connection and not through Rolecall.
func harmDatabase(t *testing.T, root string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUpgradeReusesBackupWithAnEmptyJournal(t *testing.T) {
	t.Parallel()
	root := fixtureCopy(t, "v0.11-workspace")
	if err := store.BackupAsFound(root); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "rolecall.sqlite-journal"), "")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if backups := testenv.BackupsBeside(t, root); len(backups) != 1 {
		t.Errorf("backups = %v, want the earlier one alone", backups)
	}
}

// A staged PDF that is damaged or missing does not keep the Owner out of a current Workspace.
// The backup's list names it, by the name v0.12 gave it when it is still there.
func TestAFirstOpenNamesADamagedStagedPDF(t *testing.T) {
	t.Parallel()
	const out = "jobs/Reliability/boronia-sugar-condition-monitoring-engineer-2026-11-09/.submission-*/out"
	for name, c := range map[string]struct {
		harm func(path string) error
		want string
	}{
		"edited":  {func(path string) error { return os.WriteFile(path, []byte("%PDF-1.4 edited"), 0o600) }, "Alex Quinn Resume Condition Monitoring Engineer.pdf"},
		"missing": {os.Remove, "Resume.pdf"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := fixtureCopy(t, "old-releases/v0.12-full")
			found, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(out), "*.pdf"))
			if err != nil || len(found) != 1 {
				t.Fatal(found, err)
			}
			if err := c.harm(found[0]); err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			rel, err := filepath.Rel(root, filepath.Join(filepath.Dir(found[0]), c.want))
			if err != nil {
				t.Fatal(err)
			}
			if got := s.FirstOpenBackup().Differs; !slices.Equal(got, []string{filepath.ToSlash(rel)}) {
				t.Errorf("differs = %q, want %q", got, filepath.ToSlash(rel))
			}
		})
	}
}
