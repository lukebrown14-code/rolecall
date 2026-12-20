package tracker_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// TestMain pins the environment (internal/testenv): config.toml resolves under each test's
// temp home, never the developer's real config directory, and $VISUAL/$EDITOR are unset.
func TestMain(m *testing.M) { testenv.Main(m) }
