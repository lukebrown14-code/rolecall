package main

import (
	"net/http"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The Desktop app saves a full backup before V1 first opens a Workspace. When it cannot, the
// window shows the recovery screen, with the reason, instead of the Workspace.
func TestDesktopBacksUpBeforeV1FirstOpensAWorkspace(t *testing.T) {
	t.Skip("#521 saves the backup before V1 first opens a Workspace")
	testenv.FirstOpen(t, "../../fixtures", func(t *testing.T, root string) (opened bool, page string) {
		// A subtest, so that the server has stopped once this returns.
		t.Run("open", func(t *testing.T) {
			s, err := startDesktopServer(t.TempDir(), root, screens.WithHost(&stubDesktopHost{}))
			if err != nil {
				t.Fatal(err)
			}
			opened = s.WorkspaceRoot() != ""
			host, base, cookie := signInServer(t, s)
			_, page = fetchServer(t, s, http.MethodGet, host, base+"/", cookie, "")
		})
		return opened, page
	})
}
