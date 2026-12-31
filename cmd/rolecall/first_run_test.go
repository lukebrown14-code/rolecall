package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

type stubDesktopHost struct {
	picks   []string
	reloads int
}

func (h *stubDesktopHost) PickFolder(_ context.Context, _, _ string) (string, bool, error) {
	if len(h.picks) == 0 {
		return "", false, nil
	}
	p := h.picks[0]
	h.picks = h.picks[1:]
	return p, true, nil
}
func (h *stubDesktopHost) Reveal(...string) error     { return nil }
func (h *stubDesktopHost) OpenExternal(string) error  { return nil }
func (h *stubDesktopHost) SetAppearance(string) error { return nil }
func (h *stubDesktopHost) Reload() error              { h.reloads++; return nil }

var postTokenRe = regexp.MustCompile(`"X-Rolecall-Token":"([0-9a-f]{64})"`)

func signInServer(t *testing.T, s *screens.Server) (host, base string, cookie *http.Cookie) {
	t.Helper()
	t.Cleanup(func() {
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		_ = s.Serve(ended)
	})
	u, err := url.Parse(s.WindowURL())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
	req.Host = u.Host
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	res := w.Result()
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
		t.Fatalf("WindowURL sign-in = %d cookies=%d", res.StatusCode, len(res.Cookies()))
	}
	return u.Host, strings.TrimSuffix(u.Path, "/"), res.Cookies()[0]
}

func fetchServer(t *testing.T, s *screens.Server, method, host, target string, cookie *http.Cookie, token string) (*http.Response, string) {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	req.AddCookie(cookie)
	if method == http.MethodPost {
		req.Header.Set("Origin", "http://"+host)
		req.Header.Set("X-Rolecall-Token", token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	res := w.Result()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

func TestFirstRunAutoCreatesStarterWorkspaceAndConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")

	s, err := startDesktopServer(home, "", screens.WithHost(&stubDesktopHost{}))
	if err != nil {
		t.Fatalf("startDesktopServer: %v", err)
	}
	starter := filepath.Join(home, ".rolecall", "workspace")
	if s.WorkspaceRoot() != starter {
		t.Fatalf("WorkspaceRoot = %q, want %q", s.WorkspaceRoot(), starter)
	}
	if !tracker.IsWorkspace(starter) {
		t.Fatal("starter Workspace missing rolecall.sqlite")
	}
	if _, err := os.Stat(filepath.Join(starter, ".git")); !os.IsNotExist(err) {
		t.Fatal("unexpected Git repository")
	}
	cfg, err := config.Load(home, "")
	if err != nil || cfg.Workspace != starter {
		t.Fatalf("config.Load = (%+v, %v), want workspace %q", cfg, err, starter)
	}

	host, base, cookie := signInServer(t, s)
	res, body := fetchServer(t, s, http.MethodGet, host, base+"/today", cookie, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /today = %d, want 200", res.StatusCode)
	}
	for _, want := range []string{"No applications yet", "Set up Rolecall", "Rolecall skill", `/settings?page=connect-ai-client">Connect your AI client</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("first-run Today page missing %q", want)
		}
	}
}

func TestFirstRunNonEmptyDefaultFolderShowsRecoveryAndLeavesItUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	conflict := filepath.Join(home, ".rolecall", "workspace")
	if err := os.MkdirAll(conflict, 0o700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(conflict, "existing.txt")
	if err := os.WriteFile(note, []byte("owner file"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := startDesktopServer(home, "", screens.WithHost(&stubDesktopHost{}))
	if err != nil {
		t.Fatalf("startDesktopServer: %v", err)
	}
	if s.WorkspaceRoot() != "" {
		t.Fatalf("WorkspaceRoot = %q, want empty (recovery mode)", s.WorkspaceRoot())
	}

	host, base, cookie := signInServer(t, s)
	res, body := fetchServer(t, s, http.MethodGet, host, base+"/", cookie, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", res.StatusCode)
	}
	for _, want := range []string{"Couldn’t create your starter Workspace", conflict, "Choose folder…", "Create new Workspace"} {
		if !strings.Contains(body, want) {
			t.Errorf("recovery page missing %q", want)
		}
	}

	if got, err := os.ReadFile(note); err != nil || string(got) != "owner file" {
		t.Fatalf("existing file in ~/.rolecall/workspace changed: %q %v", got, err)
	}
	if _, err := os.Stat(config.Path(home)); !os.IsNotExist(err) {
		t.Fatalf("config.toml was unexpectedly written: %v", err)
	}
}

func TestDesktopLaunchBrokenConfigRecoveryAndRetry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	cfgPath := config.Path(home)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	broken := "workspace = \"private-path\"\neditor = [\n"
	if err := os.WriteFile(cfgPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	h := &stubDesktopHost{}
	s, err := startDesktopServer(home, "", screens.WithHost(h))
	if err != nil {
		t.Fatalf("startDesktopServer: %v", err)
	}

	host, base, cookie := signInServer(t, s)
	res, body := fetchServer(t, s, http.MethodGet, host, base+"/", cookie, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", res.StatusCode)
	}
	for _, want := range []string{cfgPath, "line 2, column 11", "array is incomplete", "Try again"} {
		if !strings.Contains(body, want) {
			t.Errorf("broken-config recovery missing %q", want)
		}
	}
	if strings.Contains(body, "private-path") {
		t.Error("broken-config recovery leaked private config value")
	}

	// Owner fixes config.toml to point at a valid Workspace and clicks Try again.
	validWS := filepath.Join(t.TempDir(), "repaired-ws")
	if err := store.InitializeStarterWorkspace(validWS); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("workspace = "+quoteTOMLString(validWS)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := postTokenRe.FindStringSubmatch(body)
	if len(m) < 2 {
		t.Fatal("missing POST token on recovery page")
	}
	retryRes, _ := fetchServer(t, s, http.MethodPost, host, base+"/recovery/retry", cookie, m[1])
	if retryRes.StatusCode != http.StatusNoContent || retryRes.Header.Get("HX-Redirect") != base+"/" {
		t.Fatalf("retry = %d HX-Redirect=%q", retryRes.StatusCode, retryRes.Header.Get("HX-Redirect"))
	}
	if s.WorkspaceRoot() != validWS {
		t.Errorf("WorkspaceRoot after retry = %q, want %q", s.WorkspaceRoot(), validWS)
	}
	if h.reloads != 1 {
		t.Errorf("host.Reload = %d, want 1", h.reloads)
	}
}

func quoteTOMLString(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

func TestDesktopLaunchMigratesLegacyWorkspaceAfterRepair(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "ws")
	if err := os.CopyFS(root, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(root, "workspace.json")
	original, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := startDesktopServer(home, root, screens.WithHost(&stubDesktopHost{}))
	if err != nil {
		t.Fatal(err)
	}
	host, base, cookie := signInServer(t, s)
	if s.WorkspaceRoot() != "" {
		t.Fatal("invalid legacy Workspace opened without recovery")
	}
	_, body := fetchServer(t, s, http.MethodGet, host, base+"/", cookie, "")
	match := postTokenRe.FindStringSubmatch(body)
	if len(match) < 2 {
		t.Fatal("missing recovery retry token")
	}
	if err := os.WriteFile(settings, original, 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ := fetchServer(t, s, http.MethodPost, host, base+"/recovery/retry", cookie, match[1])
	if res.StatusCode != http.StatusNoContent || s.WorkspaceRoot() != root {
		_, page := fetchServer(t, s, http.MethodGet, host, base+"/", cookie, "") // it says why
		t.Fatalf("retry status %d, Workspace %q, page:\n%s", res.StatusCode, s.WorkspaceRoot(), page)
	}
	if _, err := os.Stat(filepath.Join(root, "rolecall.sqlite")); err != nil {
		t.Fatalf("retry did not migrate Workspace: %v", err)
	}
}

func TestLostConfigReopensFormerDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	legacy := filepath.Join(home, "rolecall")
	if err := store.InitializeStarterWorkspace(legacy); err != nil {
		t.Fatal(err)
	}
	ws, cfg, rec := resolveDesktopLaunch(home, "", nil)
	if rec != nil {
		t.Fatal(rec)
	}
	defer ws.Close()
	if ws.Root() != legacy || cfg.Workspace != legacy {
		t.Fatal("lost existing Workspace")
	}
}
