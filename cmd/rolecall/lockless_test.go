package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A Workspace on a disk that cannot lock files is not opened. However Rolecall is started it
// says so and what to do, and a copy on another disk opens.
func TestEveryStartSaysWhatToDoAboutADiskThatCannotLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	root := testenv.ExistingWorkspaces("../../fixtures")["last release before V1"](t)
	before := testenv.WorkspaceState(t, root)
	t.Cleanup(store.SimulateDiskWithoutLocks(root))
	want := store.ErrCannotLock.Error()

	// The command line prints a command's error as it is.
	for name, run := range map[string]func() error{
		"browser mode": func() error {
			return browserCommand(root, true, strings.NewReader(""), io.Discard, io.Discard)
		},
		"an AI client's server": func() error { return mcpCommand([]string{"--dir", root}, io.Discard) },
	} {
		if err := run(); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}

	// The native window and the Electron app show the recovery screen.
	copied := filepath.Join(t.TempDir(), "copy")
	if err := os.CopyFS(copied, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	s, err := startDesktopServer(home, root, screens.WithHost(&stubDesktopHost{picks: []string{copied}}))
	if err != nil {
		t.Fatal(err)
	}
	host, base, cookie := signInServer(t, s)
	_, page := fetchServer(t, s, http.MethodGet, host, base+"/", cookie, "")
	token := postTokenRe.FindStringSubmatch(page)
	if !strings.Contains(page, want) || token == nil {
		t.Fatalf("the recovery screen does not say what to do:\n%s", page)
	}
	// Choose folder… on that screen opens the copy.
	_, said := fetchServer(t, s, http.MethodPost, host, base+"/recovery/choose", cookie, token[1])
	if s.WorkspaceRoot() != copied {
		t.Errorf("WorkspaceRoot = %q, want the copy; the screen said %q", s.WorkspaceRoot(), said)
	}
	testenv.RequireUnchanged(t, root, before)
}
