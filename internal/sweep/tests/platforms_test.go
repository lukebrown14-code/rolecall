package sweep_test

import (
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// Settings accept a Source only on a platform store names, so it must name each one a Sweep
// can read, and no other.
func TestSettingsNameThePlatformsASweepReads(t *testing.T) {
	t.Parallel()
	if got, want := store.SourcePlatforms, sweep.PlatformNames(); !slices.Equal(got, want) {
		t.Errorf("store.SourcePlatforms = %v, sweep.PlatformNames = %v", got, want)
	}
}
