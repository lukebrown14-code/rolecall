package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An open that stops after the import and before the notice is recorded still tells the Owner
// what the import added and left out.
func TestAnOpenStoppedAfterTheImportStillSaysWhatItAddedAndLeftOut(t *testing.T) {
	t.Parallel()
	root := testenv.OldDetailsWorkspace(t, "../../fixtures", testenv.UnlistedOnly, testenv.NoRecord, testenv.UnknownKeys)
	stopped := errors.New("stopped")
	fail := true
	store.HookOpening(root, store.OpeningHooks{Step: func(_, step string) error {
		if fail && step == "database published" {
			return stopped
		}
		return nil
	}})
	if _, err := store.OpenWorkspace(root); !errors.Is(err, stopped) {
		t.Fatalf("err = %v", err)
	}
	fail = false
	// The note is no setting while it waits for the notice, so no client is given it.
	noSetting := func(s *store.Store) {
		t.Helper()
		values, _, err := s.SettingValues()
		if err != nil {
			t.Fatal(err)
		}
		for name := range values {
			if strings.HasPrefix(name, "rolecall_") {
				t.Errorf("%s is read as a setting", name)
			}
		}
	}
	waiting, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	noSetting(waiting)
	_ = waiting.Close()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	record := s.FirstOpenBackup()
	if !slices.Equal(record.TracksAdded, []string{testenv.UnlistedTrack}) || !slices.Equal(record.Skipped, []string{testenv.NoRecordFolder}) {
		t.Errorf("told of %q and %q", record.TracksAdded, record.Skipped)
	}
	if want := []string{testenv.UnknownKeysFolder + "/meta.yml"}; !slices.Equal(record.OldFiles, want) {
		t.Errorf("told of %q, want %q", record.OldFiles, want)
	}
	noSetting(s)
}
