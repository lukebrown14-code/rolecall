package store

import (
	"database/sql/driver"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"modernc.org/sqlite"
)

func TestWorkspaceConnectionsUseDurableSQLiteSettings(t *testing.T) {
	beside := t.TempDir()
	root := filepath.Join(beside, "workspace")
	if err := os.CopyFS(root, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	var s *Store
	t.Cleanup(func() {
		if s != nil {
			_ = s.Close()
		}
	})
	backup := filepath.Join(beside, "backup")
	wantFullSync := int64(0)
	if runtime.GOOS == "darwin" {
		wantFullSync = 1
	}
	for _, step := range []struct {
		name string
		run  func(*testing.T) error
	}{
		{"initialization", func(*testing.T) error { return InitializeStarterWorkspace(filepath.Join(beside, "starter")) }},
		{"import", func(*testing.T) error {
			var err error
			s, err = OpenWorkspace(root)
			return err
		}},
		{"backup", func(*testing.T) error {
			// Force the snapshot to open a fresh connection from the live pool.
			s.db.SetMaxIdleConns(0)
			return s.Backup(backup)
		}},
		{"restore", func(t *testing.T) error {
			asWindows(t) // Exercise the staging connection used to update paths.
			return RestoreBackup(backup, filepath.Join(beside, "restored"))
		}},
		{"existing Workspace", func(*testing.T) error {
			reopened, err := OpenWorkspace(root)
			if err != nil {
				return err
			}
			return reopened.Close()
		}},
		{"inspection", func(*testing.T) error {
			reader, err := Open(root)
			if err != nil {
				return err
			}
			return reader.Close()
		}},
	} {
		if !t.Run(step.name, func(t *testing.T) {
			opened := 0
			inspectConnection = func(conn sqlite.ExecQuerierContext, dsn string) {
				opened++
				for pragma, want := range map[string]int64{"PRAGMA synchronous": 3, "PRAGMA fullfsync": wantFullSync} {
					rows, err := conn.QueryContext(t.Context(), pragma, nil)
					if err != nil {
						t.Errorf("%s on %s: %v", pragma, dsn, err)
						continue
					}
					values := make([]driver.Value, 1)
					if err := rows.Next(values); err != nil || values[0] != want {
						t.Errorf("%s on %s = %v, %v, want %d", pragma, dsn, values[0], err, want)
					}
					_ = rows.Close()
				}
			}
			t.Cleanup(func() { inspectConnection = nil })
			if err := step.run(t); err != nil {
				t.Fatal(err)
			}
			if opened == 0 {
				t.Fatal("no SQLite connections observed")
			}
		}) {
			break
		}
	}
}
