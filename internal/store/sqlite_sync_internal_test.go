package store

import (
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"modernc.org/sqlite"
)

func TestWorkspaceConnectionsUseDurableSQLiteSettings(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		supported bool
	}{
		{"delete", true},
		{"truncate", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			previous := probeDirectorySync
			probeDirectorySync = func(string) (bool, error) { return tc.supported, nil }
			t.Cleanup(func() { probeDirectorySync = previous })
			testWorkspaceConnectionSettings(t, tc.mode)
		})
	}
}

func testWorkspaceConnectionSettings(t *testing.T, mode string) {
	t.Helper()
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
		{"backup", func(t *testing.T) error {
			// Open a fresh snapshot connection and let the pool retain it if safe.
			s.db.SetMaxIdleConns(0)
			s.db.SetMaxIdleConns(1)
			if err := s.Backup(backup); err != nil {
				return err
			}
			var level int
			if err := s.db.QueryRow("PRAGMA synchronous").Scan(&level); err != nil {
				return err
			}
			if level != 3 {
				t.Errorf("live synchronous after backup = %d, want EXTRA (3)", level)
			}
			return nil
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
				wantMode := mode
				if strings.Contains(dsn, "immutable=1") {
					wantMode = "delete"
				}
				for pragma, want := range map[string]driver.Value{"PRAGMA synchronous": int64(3), "PRAGMA fullfsync": wantFullSync, "PRAGMA journal_mode": wantMode} {
					rows, err := conn.QueryContext(t.Context(), pragma, nil)
					if err != nil {
						t.Errorf("%s on %s: %v", pragma, dsn, err)
						continue
					}
					values := make([]driver.Value, 1)
					if err := rows.Next(values); err != nil || values[0] != want {
						t.Errorf("%s on %s = %v, %v, want %v", pragma, dsn, values[0], err, want)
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

func TestWorkspaceOpenReportsDirectoryIOFailure(t *testing.T) {
	root := t.TempDir()
	if err := InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	previous := probeDirectorySync
	probeDirectorySync = func(string) (bool, error) { return false, syscall.EIO }
	t.Cleanup(func() { probeDirectorySync = previous })
	s, err := OpenWorkspace(root)
	if s != nil {
		_ = s.Close()
	}
	if !errors.Is(err, syscall.EIO) {
		t.Fatalf("OpenWorkspace error = %v, want EIO", err)
	}
}
