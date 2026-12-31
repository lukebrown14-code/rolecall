package store_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// An undo puts a preference back as it was: a saved value returns, and one that was only a
// default is a default again, so it keeps following what it defaults to.
func TestUndoOfASearchPreference(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"],"sources":[{"name":"seek","type":"manual"},{"name":"linkedin","type":"browser"}]}`)
	read := func(track string) store.SearchPreferences {
		t.Helper()
		p, err := s.SearchPreferences(track)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	save := func(track string, patch store.SearchPreferenceValues) (undo func()) {
		t.Helper()
		back, err := s.Undoable(func(s *store.Store) error {
			return s.SaveSearchPreferences(track, read(track).Revision, patch, nil)
		}, "changed since")
		if err != nil {
			t.Fatal(err)
		}
		return func() {
			t.Helper()
			if err := back(); err != nil {
				t.Fatal(err)
			}
		}
	}

	only := []string{"seek"}
	save("", store.SearchPreferenceValues{Sources: &only})()
	if err := s.AddSource(store.Source{Name: "careers", Type: "manual"}); err != nil {
		t.Fatal(err)
	}
	if got := *read("").Effective.Sources; len(got) != 3 {
		t.Errorf("Sources = %v; the default no longer follows the enabled ones", got)
	}

	salary, higher := "100k", "150k"
	save("SWE", store.SearchPreferenceValues{Salary: &salary})
	save("SWE", store.SearchPreferenceValues{Salary: &higher})()
	if got := read("SWE"); *got.Effective.Salary != salary || got.Origins[store.PreferenceSalary] != "override" {
		t.Errorf("SWE salary = %q (%s)", *got.Effective.Salary, got.Origins[store.PreferenceSalary])
	}

	// Thresholds live in a table of their own.
	save("", store.SearchPreferenceValues{Thresholds: &store.DiscoveryThresholds{MinimumFit: store.RatingHigh}})()
	if got := read(""); got.Effective.Thresholds.MinimumFit != store.RatingMedium || got.Saved[store.PreferenceThresholds] {
		t.Errorf("thresholds = %+v, saved %v", got.Effective.Thresholds, got.Saved[store.PreferenceThresholds])
	}
}
