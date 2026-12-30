package mcp_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An AI client's save on a disk that can no longer lock is refused in the words the Owner
// needs, and writes nothing.
func TestASaveOnADiskThatCannotLockSaysWhatToDo(t *testing.T) {
	root := testenv.ImportedFixture(t, fixtures)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	session := newSession(t, s, pluginDir(t))
	before := testenv.WorkspaceState(t, root)
	t.Cleanup(store.SimulateDiskWithoutLocks(root))

	result := callTool(t, session, "capture_lead", newLead(nil))
	said := errorText(t, result)
	if !result.IsError || !strings.Contains(said, string(mcp.Refused)) || !strings.Contains(said, store.ErrCannotLock.Error()) {
		t.Errorf("capture_lead = %v %q, want it refused with %q", result.IsError, said, store.ErrCannotLock)
	}
	// The server notes every call, refused ones too, in its activity log.
	after := testenv.WorkspaceState(t, root)
	delete(after, ".rolecall-activity.log")
	delete(before, ".rolecall-activity.log")
	if !maps.Equal(before, after) {
		t.Errorf("the refused save changed the Workspace: %v, was %v", after, before)
	}
}
