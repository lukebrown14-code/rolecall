package store_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A second program that gives up while the first is still backing up says so. It takes the
// whole lock wait, about ten seconds.
func TestAProgramThatTimesOutDuringABackupSaysNothingIsWrong(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
	root := testenv.BeforeV1Workspace(t, "../../fixtures")
	inBackup, release := make(chan struct{}), make(chan struct{})
	// Only the first backup waits: a second one, were the lock not to hold, is for the test to
	// report, and not a panic.
	var once sync.Once
	store.DuringBackup(func() {
		once.Do(func() {
			close(inBackup)
			<-release
		})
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
