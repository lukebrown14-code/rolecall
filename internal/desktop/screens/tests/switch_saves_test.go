package screens_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// switchDuringSave is a run on one Workspace, whose lock another program holds, with a second
// Workspace to switch to.
type switchDuringSave struct {
	*switchEnv
	next    string
	other   *store.Store // the other program's
	release func()       // lets go of the lock
	answer  chan string  // what the save's page is told
	// patched runs once, when the switch has written config.toml and has not yet swapped.
	patched func()
}

func startSwitchDuringSave(t *testing.T) *switchDuringSave {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Workspace lock yet (#503)")
	}
	root, next, home := newNamedWorkspace(t, "ws-a", "Alpha Corp"), newNamedWorkspace(t, "ws-b", "Beta Labs"), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	path := config.Path(home)
	must(t, config.Ensure(path))
	must(t, os.WriteFile(path, []byte("workspace = "+strconv.Quote(root)+"\n"), 0o600))
	s := &switchDuringSave{next: next, answer: make(chan string, 1)}
	read := func() (config.Config, error) {
		cfg, err := config.Load(home, "")
		if run := s.patched; run != nil && cfg.Workspace == next {
			s.patched = nil
			run()
		}
		return cfg, err
	}
	host := &fakeHost{picks: []folderPick{{path: next, ok: true}, {path: next, ok: true}}}
	r := startIn(t, root, screens.WithHost(host), screens.WithMachine(screens.Machine{Path: path, Read: read}))
	s.switchEnv = &switchEnv{signed: signed{r, r.signIn()}, root: root, home: home, configPath: path, host: host}

	s.other = another(t, root)
	held, let, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- s.other.Exclusively(context.Background(), func(*store.Store) error {
			close(held)
			<-let
			return nil
		})
	}()
	<-held
	s.release = sync.OnceFunc(func() {
		close(let)
		must(t, <-done)
	})
	t.Cleanup(s.release)
	return s
}

// save adds a Track from a page, and returns once that waits for the lock.
func (s *switchDuringSave) save() {
	s.t.Helper()
	go func() {
		_, out := s.post(s.base+"/settings/track/add", "application/x-www-form-urlencoded", strings.NewReader("name=Robotics"))
		s.answer <- out
	}()
	awaitWriter(s.t, s.store)
}

func (s *switchDuringSave) wantSaved() {
	s.t.Helper()
	says(s.t, <-s.answer, "Added Track Robotics")
	if names, err := s.other.Tracks(); err != nil || !slices.Contains(names, "Robotics") {
		s.t.Errorf("Tracks = %v, %v; the save was lost", names, err)
	}
}

func (s *switchDuringSave) wantSwitched() {
	s.t.Helper()
	if res, out := s.postSwitch("/settings/workspace/switch"); res.StatusCode != http.StatusNoContent {
		s.t.Fatalf("switch = %d %q, want 204", res.StatusCode, out)
	}
	if got := s.server.WorkspaceRoot(); got != s.next {
		s.t.Errorf("WorkspaceRoot = %q, want %q", got, s.next)
	}
}

// A switch is refused while a save waits for another program, and changes nothing. Once the
// save has ended the same switch is made: it does not count itself as a save.
func TestSwitchWorkspaceIsRefusedDuringASave(t *testing.T) {
	s := startSwitchDuringSave(t)
	before := s.configText()
	s.save()
	res, out := s.postSwitch("/settings/workspace/switch")
	if res.StatusCode != http.StatusOK || !strings.Contains(out, "A save is still in progress. Wait for it to finish, then switch Workspace.") {
		t.Errorf("switch during a save = %d %q, want to hear that a save is in progress", res.StatusCode, out)
	}
	if got := s.configText(); got != before {
		t.Errorf("the refused switch changed config.toml:\n%s", got)
	}
	if got := s.server.WorkspaceRoot(); got != s.root || s.host.reloads != 0 {
		t.Errorf("after the refusal the Workspace is %q and the window reloaded %d times", got, s.host.reloads)
	}
	s.release()
	s.wantSaved()
	s.wantSwitched()
}

// A save that arrives when the switch is past its check is still made, and the switch does
// not wait for it: the lock is held until the switch has answered.
func TestSwitchWorkspaceKeepsASaveThatArrivesLate(t *testing.T) {
	s := startSwitchDuringSave(t)
	s.patched = s.save
	s.wantSwitched()
	if s.patched != nil {
		t.Fatal("no save arrived during the switch")
	}
	s.release()
	s.wantSaved()
	s.server.Close()
	if _, err := s.store.Tracks(); err == nil {
		t.Error("the Workspace switched away from is still open after the run")
	}
}
