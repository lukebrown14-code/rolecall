// Package testenv makes a test binary's environment the same on every machine. It is for
// tests only: each test package that renders a frame, resolves an Editor or launches
// Rolecall calls Main from its TestMain. Tests that exercise environment settings set
// the corresponding variable with t.Setenv.
package testenv

import (
	"os"
	"testing"
)

// Unset lists the settings that could select a developer's own Editor, Plugin or config.
var Unset = []string{"VISUAL", "EDITOR", "ROLECALL_PLUGIN", "ROLECALL_HANDOFF_ADAPTER", "XDG_CONFIG_HOME"}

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

// Main is a TestMain body: Hermetic, then the package's tests.
func Main(m *testing.M) {
	Hermetic()
	os.Exit(m.Run())
}
