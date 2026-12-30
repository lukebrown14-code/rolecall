package testenv

import (
	"runtime"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// HoldUnopened takes the lock of a Workspace as a program does that is about to open or import
// it, until release is called. That program then ends, and never opened the database.
func HoldUnopened(t testing.TB, workspace string) (release func()) {
	t.Helper()
	held, let, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		_, err := store.OpenWorkspaceReporting(workspace, nil, func() {
			close(held)
			<-let
			runtime.Goexit() // gives the lock back, and goes no further
		})
		t.Errorf("the Workspace was opened, or its lock not taken: %v", err)
	}()
	select {
	case <-held:
	case <-ended:
		t.FailNow()
	}
	release = sync.OnceFunc(func() {
		close(let)
		<-ended
	})
	t.Cleanup(release)
	return release
}
