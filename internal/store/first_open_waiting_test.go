package store_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A second program that gives up while the first is still backing up says so. It takes the
// whole lock wait, about ten seconds.
func TestAProgramThatTimesOutDuringABackupSaysNothingIsWrong(t *testing.T) {
	root := testenv.BeforeV1Workspace(t, "../../fixtures")
	inBackup, release := make(chan struct{}), make(chan struct{})
	store.DuringBackup(func() {
		close(inBackup)
		<-release
	})
	defer store.DuringBackup(nil)
	first := make(chan error)
	go func() {
		s, err := store.OpenWorkspace(root)
		if err == nil {
			err = s.Close()
		}
		first <- err
	}()
	<-inBackup
	s, err := store.OpenWorkspace(root)
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err == nil {
		_ = s.Close()
		t.Fatal("opened while another program held the lock")
	}
	if !errors.Is(err, store.ErrLocked) {
		t.Errorf("err = %v, want ErrLocked", err)
	}
	for _, want := range []string{"may be saving a backup", "Nothing is wrong", "try again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q does not say %q", err, want)
		}
	}
}
