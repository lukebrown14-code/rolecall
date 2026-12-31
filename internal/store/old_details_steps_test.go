package store_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An open that stops after the import and before the notice is recorded still tells the Owner
// what the import added and left out.
func TestAnOpenStoppedAfterTheImportStillSaysWhatItAddedAndLeftOut(t *testing.T) {
	t.Parallel()
	root := testenv.OldDetailsWorkspace(t, "../../fixtures", testenv.UnlistedOnly, testenv.NoRecord)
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
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	record := s.FirstOpenBackup()
	if !slices.Equal(record.TracksAdded, []string{testenv.UnlistedTrack}) || !slices.Equal(record.Skipped, []string{testenv.NoRecordFolder}) {
		t.Errorf("told of %q and %q", record.TracksAdded, record.Skipped)
	}
}
