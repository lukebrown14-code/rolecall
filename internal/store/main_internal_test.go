package store

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var (
	internalFixturesMu sync.Mutex
	internalFixtures   = map[string]func() (string, error){}
	internalCleanups   []func()
)

func TestMain(m *testing.M) {
	code := m.Run()
	internalFixturesMu.Lock()
	fns := internalCleanups
	internalCleanups = nil
	internalFixturesMu.Unlock()
	for i := len(fns) - 1; i >= 0; i-- {
		fns[i]()
	}
	os.Exit(code)
}

func cachedImportedTemplate(t testing.TB, key string, populate func(dir string) error, dst string) {
	t.Helper()
	internalFixturesMu.Lock()
	once, ok := internalFixtures[key]
	if !ok {
		once = sync.OnceValues(func() (string, error) {
			dir, err := os.MkdirTemp("", "rolecall-store-fixture-*")
			if err != nil {
				return "", err
			}
			internalFixturesMu.Lock()
			internalCleanups = append(internalCleanups, func() { _ = os.RemoveAll(dir) })
			internalFixturesMu.Unlock()
			if err := populate(dir); err != nil {
				return "", err
			}
			s, err := OpenWorkspace(dir)
			if err != nil {
				return "", err
			}
			if backup := s.FirstOpenBackup().Backup; backup != "" {
				internalFixturesMu.Lock()
				internalCleanups = append(internalCleanups, func() { _ = os.RemoveAll(backup) })
				internalFixturesMu.Unlock()
			}
			if err := errors.Join(s.DismissFirstOpenBackup(), s.Close()); err != nil {
				return "", err
			}
			if err := os.Remove(filepath.Join(dir, lockFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			return dir, nil
		})
		internalFixtures[key] = once
	}
	internalFixturesMu.Unlock()
	tmpl, err := once()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dst, os.DirFS(tmpl)); err != nil {
		t.Fatal(err)
	}
}

func copyRestartImported(t testing.TB) string {
	t.Helper()
	root := t.TempDir()
	cachedImportedTemplate(t, "restart-workspace", func(dir string) error {
		return os.CopyFS(dir, os.DirFS("../../fixtures/restart-workspace"))
	}, root)
	return root
}
