package store_test

import (
	"os"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// TestMain pins the environment (internal/testenv): config.toml resolves under each test's
// temp home, never the developer's real config directory, and $VISUAL/$EDITOR are unset. The
// tests of the Workspace lock run this binary again as another program.
func TestMain(m *testing.M) {
	if root := os.Getenv(lockProgramEnv); root != "" {
		testenv.Hermetic()
		os.Exit(lockProgram(root))
	}
	testenv.Main(m)
}
