package main

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// everything is every file and folder under root, lock and database side files included,
// with its mode, time, size and bytes. Each path is asked for itself: on Windows, what a
// folder's listing says of a file just written can be older.
func everything(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		var sum [sha256.Size]byte
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum = sha256.Sum256(data)
		}
		found[path] = fmt.Sprintf("mode %v, time %d, size %d, sha256 %x", info.Mode(), info.ModTime().UnixNano(), info.Size(), sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// same fails naming every path under root that is not as before.
func same(t *testing.T, way, root string, before map[string]string) {
	t.Helper()
	after := everything(t, root)
	all := maps.Clone(before)
	maps.Copy(all, after)
	for _, path := range slices.Sorted(maps.Keys(all)) {
		if before[path] != after[path] {
			t.Errorf("%s changed %s\n  was: %s\n  now: %s", way, path, cmp.Or(before[path], "not there"), cmp.Or(after[path], "not there"))
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

// The Windows app refuses a Workspace inside WSL however it is asked to use one, says how to
// move it, and changes nothing there.
func TestEveryWayIntoAWorkspaceInsideWSLIsRefusedAndChangesNothing(t *testing.T) {
	workspaces := testenv.ExistingWorkspaces("../../fixtures")
	for kind, workspace := range map[string]func(testing.TB) string{
		"not yet imported": workspaces["last release before V1"],
		"imported": func(t testing.TB) string {
			return testenv.ImportedFixture(t, "../../fixtures/restart-workspace")
		},
	} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("APPDATA", filepath.Join(home, "AppData"))

			wsl := t.TempDir()
			root := filepath.Join(wsl, "ws")
			if err := os.CopyFS(root, os.DirFS(workspace(t))); err != nil {
				t.Fatal(err)
			}
			empty := filepath.Join(wsl, "empty")
			if err := os.Mkdir(empty, 0o700); err != nil {
				t.Fatal(err)
			}
			// A Workspace on this computer, with a backup of it, for what starts from one.
			local := testenv.ImportedFixture(t, "../../fixtures/restart-workspace")
			backup := filepath.Join(t.TempDir(), "backup")
			s, err := store.OpenWorkspace(local)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Backup(backup); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			before := everything(t, wsl)
			same(t, "doing nothing", wsl, before)
			t.Cleanup(store.SimulateInsideWSL(wsl))
			want := store.ErrInsideWSL.Error()
			unchanged := func(way string) {
				t.Helper()
				same(t, way, wsl, before)
			}

			for way, run := range map[string]func() error{
				"browser mode": func() error {
					return browserCommand(root, true, strings.NewReader(""), io.Discard, io.Discard)
				},
				"an AI client's server": func() error { return mcpCommand([]string{"--dir", root}, io.Discard) },
				"export": func() error {
					return exportCommand([]string{"--dir", root}, io.Discard, io.Discard, time.Now)
				},
				"doctor":                  func() error { return runDoctor(root, false) },
				"doctor --fix":            func() error { return runDoctor(root, true) },
				"restore into it":         func() error { return restoreCommand([]string{backup, filepath.Join(wsl, "new")}) },
				"restore into its folder": func() error { return restoreCommand([]string{backup, filepath.Join(empty, "new")}) },
				"a new Workspace":         func() error { return store.InitializeStarterWorkspace(empty) },
				"a new folder":            func() error { return store.InitializeStarterWorkspace(filepath.Join(wsl, "new")) },
				"reading it":              func() error { _, err := store.Open(root); return err },
			} {
				if err := run(); err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s: %v, want %q", way, err, want)
				}
				unchanged(way)
			}

			// The native window and the Electron app show the recovery screen, for --dir and
			// for config.toml.
			shows := func(way, dir string, picks ...string) (*screens.Server, func(string) string) {
				t.Helper()
				s, err := startDesktopServer(home, dir, screens.WithHost(&stubDesktopHost{picks: picks}))
				if err != nil {
					t.Fatal(err)
				}
				host, base, cookie := signInServer(t, s)
				start := base + "/"
				if dir == local {
					start = base + "/today"
				}
				_, page := fetchServer(t, s, http.MethodGet, host, start, cookie, "")
				token := postTokenRe.FindStringSubmatch(page)
				if token == nil {
					t.Fatalf("%s: no token:\n%s", way, page)
				}
				if dir != local && !strings.Contains(page, want) {
					t.Errorf("%s: the screen does not say what to do:\n%s", way, page)
				}
				unchanged(way)
				return s, func(path string) string {
					t.Helper()
					_, said := fetchServer(t, s, http.MethodPost, host, base+path, cookie, token[1])
					return said
				}
			}
			_, post := shows("--dir", root, root, empty)
			// The host hands out root, then the empty folder.
			for _, path := range []string{"/recovery/choose", "/recovery/create"} {
				if said := post(path); !strings.Contains(said, want) {
					t.Errorf("%s said %q", path, said)
				}
				unchanged(path)
			}

			// Settings › Folders and editor › Switch Workspace…
			if err := os.MkdirAll(filepath.Dir(config.Path(home)), 0o700); err != nil {
				t.Fatal(err)
			}
			named := func(workspace string) {
				t.Helper()
				if err := os.WriteFile(config.Path(home), []byte("workspace = '"+workspace+"'\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			named(local)
			server, post := shows("a local Workspace", local, root)
			if said := post("/settings/workspace/switch"); !strings.Contains(said, want) || server.WorkspaceRoot() != local {
				t.Errorf("Switch Workspace said %q", said)
			}
			unchanged("Switch Workspace")

			named(root)
			shows("config.toml", "")
		})
	}
}
