// Package testenv makes a test binary's environment the same on every machine. It is for
// tests only: each test package that renders a frame, resolves an Editor or launches
// Rolecall calls Main from its TestMain. Tests that exercise environment settings set
// the corresponding variable with t.Setenv.
package testenv

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"modernc.org/sqlite"
)

// Unset lists the settings that could select a developer's own Editor, Plugin or config.
var Unset = []string{"VISUAL", "EDITOR", "ROLECALL_PLUGIN", "ROLECALL_HANDOFF_ADAPTER", "XDG_CONFIG_HOME"}

var (
	cleanupMu sync.Mutex
	cleanups  []func()
)

// RegisterCleanup schedules fn to run after the test binary's tests finish in Main,
// before the process exits. Use it for package-scoped temporary folders shared across
// tests via sync.OnceValues.
func RegisterCleanup(fn func()) {
	cleanupMu.Lock()
	cleanups = append(cleanups, fn)
	cleanupMu.Unlock()
}

func runCleanups() {
	cleanupMu.Lock()
	fns := cleanups
	cleanups = nil
	cleanupMu.Unlock()
	for i := len(fns) - 1; i >= 0; i-- {
		fns[i]()
	}
}

// Hermetic clears Unset in this process, and so in every child started with
// os.Environ(). It panics if the environment cannot be changed, since every test after it
// would then run against the developer's shell.
func Hermetic() {
	for _, key := range Unset {
		if err := os.Unsetenv(key); err != nil {
			panic(err)
		}
	}
}

// skipDatabaseSyncs stops SQLite waiting for the disk in this process, which no test can see
// and which is slow where many tests share one disk. The programs that tests start still wait.
func skipDatabaseSyncs() {
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
		// It fails on a database that is damaged or locked, which is for the test to see.
		_, _ = conn.ExecContext(context.Background(), "PRAGMA synchronous=OFF", nil)
		return nil
	})
}

// Main is a TestMain body: Hermetic, the package's tests, then any package cleanups.
func Main(m *testing.M) {
	fakeWindowsTool()
	Hermetic()
	skipDatabaseSyncs()
	if os.Getenv("ROLECALL_UNSYNCED_TEST_FS") == "1" {
		store.SetUnsyncedForTest(true)
	}
	code := m.Run()
	runCleanups()
	os.Exit(code)
}
