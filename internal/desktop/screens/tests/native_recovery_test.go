package screens_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func startRecovery(t *testing.T, rec screens.Recovery, options ...screens.Option) *run {
	t.Helper()
	server, err := screens.ListenRecovery(rec, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		_ = server.Serve(ended)
	})
	server.CheckReminders(context.Background(), func(string) error { t.Fatal("unexpected reminder during recovery"); return nil })
	link := parse(t, server.URL())
	return &run{
		t:       t,
		server:  server,
		host:    link.Host,
		base:    strings.TrimSuffix(link.Path, "/"),
		token:   link.Query().Get("t"),
		handler: server.Handler(),
	}
}

func (r *run) recoveryPost(target string, cookie *http.Cookie, token string) *http.Response {
	r.t.Helper()
	return r.send(http.MethodPost, target, func(req *http.Request) {
		req.AddCookie(cookie)
		req.Header.Set("Origin", "http://"+r.host)
		req.Header.Set(tokenHeader, token)
	})
}

func (r *run) signedRecovery(t *testing.T) (*http.Cookie, string, string) {
	t.Helper()
	cookie := r.signIn()
	res := r.send(http.MethodGet, "/", func(req *http.Request) { req.AddCookie(cookie) })
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET / in recovery = %d, want 200", res.StatusCode)
	}
	page := body(t, res)
	m := pageToken.FindStringSubmatch(page)
	if len(m) < 2 {
		t.Fatalf("recovery page did not carry a POST token:\n%s", page)
	}
	return cookie, m[1], page
}

func TestFirstRunCreatesStarterWorkspaceAndShowsMCPHint(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	starter := filepath.Join(home, ".rolecall", "workspace")
	res, err := tracker.CreateWorkspace(home, starter, tracker.CreateWorkspaceOptions{})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if !res.Created || !res.WroteConfig {
		t.Fatalf("CreateWorkspace result = %+v, want Created and WroteConfig", res)
	}
	if !tracker.IsWorkspace(starter) {
		t.Fatal("starter folder is not a Workspace")
	}
	if _, err := os.Stat(filepath.Join(starter, ".git")); !os.IsNotExist(err) {
		t.Fatal("unexpected Git repository")
	}
	if _, err := os.Stat(configfile.Path(home)); err != nil {
		t.Fatalf("config.toml not created: %v", err)
	}

	s := startIn(t, starter,
		screens.WithClock(func() time.Time { return listNow }),
		screens.WithWatchWindow(10*time.Millisecond),
		screens.WithSetup(doctor.Setup{Workspace: starter, ConfigPath: configfile.Path(home)}, missing(new(int32))),
	)
	page := s.page("/today")
	for _, want := range []string{
		"No applications yet",
		"Set up Rolecall",
		"Use the Rolecall skill to build your Profile.",
		`/settings?page=connect-ai-client">Connect your AI client</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("first-run Today page missing %q", want)
		}
	}
}

func TestRecoveryDefaultConflictLeavesFolderUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	conflict := filepath.Join(home, ".rolecall", "workspace")
	if err := os.MkdirAll(conflict, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(conflict, "notes.txt")
	if err := os.WriteFile(sentinel, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{}
	r := startRecovery(t, screens.Recovery{
		Kind: screens.RecoveryDefaultConflict,
		Home: home,
		Path: conflict,
	}, screens.WithHost(h))

	_, _, page := r.signedRecovery(t)
	for _, want := range []string{
		"Couldn’t create your starter Workspace",
		conflict,
		"Choose folder…",
		"Create new Workspace",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("default-conflict recovery page missing %q", want)
		}
	}

	got, err := os.ReadFile(sentinel)
	if err != nil || string(got) != "keep me" {
		t.Fatalf("existing file in ~/.rolecall/workspace was modified: %q %v", got, err)
	}
	if tracker.IsWorkspace(conflict) {
		t.Fatal("a Workspace was unexpectedly created in ~/.rolecall/workspace")
	}
}

func TestRecoveryMissingAndInvalidWorkspaceNamesPath(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	missingPath := filepath.Join(home, "missing-ws")
	r := startRecovery(t, screens.Recovery{
		Kind:   screens.RecoveryMissingWorkspace,
		Home:   home,
		Path:   missingPath,
		Detail: missingPath + " does not exist.",
	}, screens.WithHost(&fakeHost{}))

	_, _, page := r.signedRecovery(t)
	for _, want := range []string{"Couldn’t open Workspace", missingPath, "does not exist", "Choose folder…", "Create new Workspace"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing-workspace recovery page missing %q", want)
		}
	}
}

func TestRecoveryChooseFolderValidRebindsLiveWithoutRestart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	validWS := filepath.Join(t.TempDir(), "existing-ws")
	if err := store.InitializeStarterWorkspace(validWS); err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{picks: []folderPick{{path: validWS, ok: true}}}
	cfgPath := configfile.Path(home)
	r := startRecovery(t, screens.Recovery{
		Kind: screens.RecoveryMissingWorkspace,
		Home: home,
		Path: filepath.Join(home, "gone"),
	}, screens.WithHost(h), screens.WithMachine(screens.Machine{
		Path: cfgPath,
		Read: func() (configfile.Config, error) { return configfile.Load(home, "") },
	}))

	cookie, token, _ := r.signedRecovery(t)
	res := r.recoveryPost("/recovery/choose", cookie, token)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /recovery/choose = %d (%s), want 204", res.StatusCode, body(t, res))
	}
	if got := res.Header.Get("HX-Redirect"); got != r.base+"/" {
		t.Errorf("HX-Redirect = %q, want %q", got, r.base+"/")
	}
	if h.reloads != 1 {
		t.Errorf("host.Reload calls = %d, want 1", h.reloads)
	}
	if got := r.server.WorkspaceRoot(); got != validWS {
		t.Errorf("server.WorkspaceRoot() = %q, want %q", got, validWS)
	}

	// config.toml was updated to point at the chosen Workspace.
	cfg, err := configfile.Load(home, "")
	if err != nil || cfg.Workspace != validWS {
		t.Fatalf("config.Load after Choose folder = (%+v, %v), want workspace %q", cfg, err, validWS)
	}

	// Subsequent GET / on the SAME server & session cookie redirects to /today and serves the Workspace.
	rootRes := r.send(http.MethodGet, "/", func(req *http.Request) { req.AddCookie(cookie) })
	if rootRes.StatusCode != http.StatusSeeOther || rootRes.Header.Get("Location") != r.base+"/today" {
		t.Fatalf("GET / after rebind = %d Location=%q, want 303 to /today", rootRes.StatusCode, rootRes.Header.Get("Location"))
	}
	todayRes := r.send(http.MethodGet, "/today", func(req *http.Request) { req.AddCookie(cookie) })
	if todayRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /today after rebind = %d, want 200", todayRes.StatusCode)
	}
	if page := body(t, todayRes); !strings.Contains(page, "No applications yet") {
		t.Errorf("GET /today after rebind did not serve the Workspace:\n%s", page)
	}
}

func TestRecoveryChooseFolderRefusesNonWorkspaceAndHandlesCancel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	notWS := t.TempDir()
	if err := os.WriteFile(filepath.Join(notWS, "readme.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	plainFile := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(plainFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := &fakeHost{picks: []folderPick{
		{path: notWS, ok: true},
		{path: plainFile, ok: true},
		{ok: false}, // cancelled
	}}
	r := startRecovery(t, screens.Recovery{
		Kind: screens.RecoveryDefaultConflict,
		Home: home,
		Path: filepath.Join(home, ".rolecall", "workspace"),
	}, screens.WithHost(h))

	cookie, token, _ := r.signedRecovery(t)

	// 1. Non-Workspace folder is refused with a clear reason.
	res := r.recoveryPost("/recovery/choose", cookie, token)
	msg := body(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(msg, "not a Rolecall Workspace") || !strings.Contains(msg, "workspace.json") {
		t.Fatalf("invalid folder response = %d %q, want clear non-Workspace reason", res.StatusCode, msg)
	}
	// 2. Regular file is refused.
	res = r.recoveryPost("/recovery/choose", cookie, token)
	msg = body(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(msg, "not a folder") {
		t.Fatalf("file response = %d %q, want not-a-folder reason", res.StatusCode, msg)
	}
	// 3. Cancelled dialog changes nothing.
	res = r.recoveryPost("/recovery/choose", cookie, token)
	if res.StatusCode != http.StatusNoContent || res.Header.Get("HX-Redirect") != "" {
		t.Fatalf("cancel response = %d HX-Redirect=%q, want 204 with no redirect", res.StatusCode, res.Header.Get("HX-Redirect"))
	}

	if h.reloads != 0 {
		t.Errorf("host.Reload called %d times, want 0", h.reloads)
	}
	if r.server.WorkspaceRoot() != "" {
		t.Errorf("server unexpectedly bound %q", r.server.WorkspaceRoot())
	}
	if _, err := os.Stat(configfile.Path(home)); !os.IsNotExist(err) {
		t.Fatalf("config.toml was created despite failed/cancelled picks: %v", err)
	}
}

func TestRecoveryCreateNewWorkspaceRebindsLive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "fresh-ws")

	h := &fakeHost{picks: []folderPick{
		{path: nonEmpty, ok: true},
		{path: target, ok: true},
	}}
	r := startRecovery(t, screens.Recovery{
		Kind: screens.RecoveryDefaultConflict,
		Home: home,
		Path: filepath.Join(home, ".rolecall", "workspace"),
	}, screens.WithHost(h), screens.WithMachine(screens.Machine{
		Path: configfile.Path(home),
		Read: func() (configfile.Config, error) { return configfile.Load(home, "") },
	}))

	cookie, token, _ := r.signedRecovery(t)

	// Non-empty folder is refused and untouched.
	res := r.recoveryPost("/recovery/create", cookie, token)
	if res.StatusCode != http.StatusOK || !strings.Contains(body(t, res), "not empty") {
		t.Fatalf("non-empty create = %d, want error mentioning not empty", res.StatusCode)
	}
	if tracker.IsWorkspace(nonEmpty) {
		t.Fatal("non-empty folder was modified on failed create")
	}

	// Empty/new path succeeds via tracker.CreateWorkspace and rebinds live.
	res = r.recoveryPost("/recovery/create", cookie, token)
	if res.StatusCode != http.StatusNoContent || res.Header.Get("HX-Redirect") != r.base+"/" {
		t.Fatalf("create response = %d HX-Redirect=%q (%s), want 204 + HX-Redirect", res.StatusCode, res.Header.Get("HX-Redirect"), body(t, res))
	}
	if h.reloads != 1 {
		t.Errorf("host.Reload = %d, want 1", h.reloads)
	}
	if !tracker.IsWorkspace(target) {
		t.Fatal("target is not a valid Workspace after create")
	}
	if _, err := os.Stat(filepath.Join(target, ".git")); !os.IsNotExist(err) {
		t.Fatal("unexpected Git repository")
	}
	cfg, err := configfile.Load(home, "")
	if err != nil || cfg.Workspace != target {
		t.Fatalf("config.Load after create = (%+v, %v), want %q", cfg, err, target)
	}

	// Server now serves Today with the first-run summary linking to the AI client setup.
	todayRes := r.send(http.MethodGet, "/today", func(req *http.Request) { req.AddCookie(cookie) })
	todayBody := body(t, todayRes)
	if todayRes.StatusCode != http.StatusOK || !strings.Contains(todayBody, "/settings?page=connect-ai-client") {
		t.Fatalf("GET /today after create = %d, missing AI client setup link", todayRes.StatusCode)
	}
}

// The Desktop app asks before it starts the Editor in recovery too.
func TestRecoveryAsksBeforeTheEditorStarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("editor = [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", "code")
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &editorHost{fakeHost: &fakeHost{}}
	r := startRecovery(t, screens.Recovery{Kind: screens.RecoveryBrokenConfig, Path: path, ConfigBroken: true},
		screens.WithHost(h), screens.WithExternal(e.external()),
		screens.WithMachine(screens.Machine{Path: path, Read: func() (configfile.Config, error) {
			return configfile.Config{}, &configfile.FileError{Path: path, Line: 1, Reason: "no value"}
		}}))
	cookie, token, _ := r.signedRecovery(t)
	edit := func() string { return body(t, r.recoveryPost("/files/edit?kind=config", cookie, token)) }
	says(t, edit(), "cancelled")
	if len(e.started) != 0 || !slices.Equal(h.asked, []string{`"code"`}) {
		t.Fatalf("declined Editor: %d started, asked about %q", len(e.started), h.asked)
	}
	h.allow = true
	says(t, edit(), "Opening")
	if len(e.started) != 1 || len(h.asked) != 2 {
		t.Fatalf("approved Editor: %d started, asked about %q", len(e.started), h.asked)
	}
}

func TestRecoveryBrokenConfigShowsPathAndErrorAndNeverRewritesFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	cfgPath := configfile.Path(home)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	brokenBytes := "workspace = \"secret-value-never-shown\"\neditor = [\n"
	if err := os.WriteFile(cfgPath, []byte(brokenBytes), 0o600); err != nil {
		t.Fatal(err)
	}

	_, loadErr := configfile.Load(home, "")
	var fe *configfile.FileError
	if loadErr == nil {
		t.Fatal("expected broken config error")
	}
	if !strings.Contains(loadErr.Error(), cfgPath) {
		t.Fatalf("unexpected loadErr: %v", loadErr)
	}
	fe, ok := loadErr.(*configfile.FileError)
	if !ok {
		t.Fatalf("loadErr type = %T, want *config.FileError", loadErr)
	}

	validWS := filepath.Join(t.TempDir(), "ws")
	if err := store.InitializeStarterWorkspace(validWS); err != nil {
		t.Fatal(err)
	}
	emptyTarget := filepath.Join(t.TempDir(), "should-not-create")

	h := &fakeHost{picks: []folderPick{
		{path: emptyTarget, ok: true}, // Create new Workspace must refuse & never rewrite config
		{path: validWS, ok: true},     // Choose folder opens for session & never rewrites config
	}}

	var started []*exec.Cmd
	ext := screens.External{
		Lookup: func(string) bool { return true },
		Start:  func(cmd *exec.Cmd) error { started = append(started, cmd); return nil },
	}
	t.Setenv("VISUAL", "code")

	r := startRecovery(t, screens.Recovery{
		Kind:         screens.RecoveryBrokenConfig,
		Home:         home,
		Path:         fe.Path,
		Detail:       fe.Reason,
		Line:         fe.Line,
		Column:       fe.Column,
		ConfigBroken: true,
	},
		screens.WithHost(h),
		screens.WithExternal(ext),
		screens.WithMachine(screens.Machine{
			Path: cfgPath,
			Read: func() (configfile.Config, error) { return configfile.Load(home, "") },
		}),
	)

	cookie, token, page := r.signedRecovery(t)
	for _, want := range []string{
		"Couldn’t read config.toml",
		cfgPath,
		"line 2, column 11",
		fe.Reason,
		"Open in editor",
		"will not overwrite",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("broken-config recovery page missing %q", want)
		}
	}
	if strings.Contains(page, "secret-value-never-shown") {
		t.Error("broken-config recovery page leaked config value")
	}

	// The legacy window needs terminal approval even in recovery.
	editRes := r.recoveryPost("/files/edit?kind=config&line=2", cookie, token)
	if editRes.StatusCode != http.StatusOK || len(started) != 0 || !strings.Contains(body(t, editRes), "rolecall approve-editor") {
		t.Fatalf("Open in editor = %d, started=%d", editRes.StatusCode, len(started))
	}

	// Create new Workspace refuses while config.toml is broken and creates nothing.
	createRes := r.recoveryPost("/recovery/create", cookie, token)
	if createRes.StatusCode != http.StatusOK || !strings.Contains(body(t, createRes), cfgPath) {
		t.Fatalf("create with broken config = %d, want error naming config path", createRes.StatusCode)
	}
	if _, err := os.Stat(emptyTarget); !os.IsNotExist(err) {
		t.Fatal("CreateWorkspace created a folder while config.toml was broken")
	}

	// Choose folder opens the valid Workspace for this session WITHOUT rewriting config.toml.
	chooseRes := r.recoveryPost("/recovery/choose", cookie, token)
	if chooseRes.StatusCode != http.StatusNoContent || chooseRes.Header.Get("HX-Redirect") != r.base+"/" {
		t.Fatalf("choose with broken config = %d (%s), want 204 + HX-Redirect", chooseRes.StatusCode, body(t, chooseRes))
	}
	if h.reloads != 1 {
		t.Errorf("host.Reload = %d, want 1", h.reloads)
	}
	todayRes := r.send(http.MethodGet, "/today", func(req *http.Request) { req.AddCookie(cookie) })
	if todayRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /today after session recovery = %d, want 200", todayRes.StatusCode)
	}

	// config.toml is STILL byte-for-byte identical!
	after, err := os.ReadFile(cfgPath)
	if err != nil || string(after) != brokenBytes {
		t.Fatalf("broken config.toml was modified!\ngot:  %q\nwant: %q", string(after), brokenBytes)
	}
}

func TestRecoveryRetryBindsAfterFixingConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	validWS := filepath.Join(t.TempDir(), "ws")
	if err := store.InitializeStarterWorkspace(validWS); err != nil {
		t.Fatal(err)
	}
	fixed := false
	h := &fakeHost{}
	r := startRecovery(t, screens.Recovery{
		Kind:         screens.RecoveryBrokenConfig,
		Home:         home,
		Path:         configfile.Path(home),
		Detail:       "syntax error",
		ConfigBroken: true,
		Retry: func() (*store.Store, *screens.Recovery, error) {
			if !fixed {
				return nil, &screens.Recovery{
					Kind:         screens.RecoveryBrokenConfig,
					Home:         home,
					Path:         configfile.Path(home),
					Detail:       "still broken",
					ConfigBroken: true,
				}, nil
			}
			ws, err := store.OpenWorkspace(validWS)
			t.Cleanup(func() { _ = ws.Close() })
			return ws, nil, err
		},
	}, screens.WithHost(h))

	cookie, token, page := r.signedRecovery(t)
	if !strings.Contains(page, "Try again") {
		t.Fatal("recovery page with Retry missing Try again button")
	}

	// First retry while still broken updates the recovery state and redirects to /.
	res := r.recoveryPost("/recovery/retry", cookie, token)
	if res.StatusCode != http.StatusNoContent || res.Header.Get("HX-Redirect") != r.base+"/" {
		t.Fatalf("first retry = %d HX-Redirect=%q", res.StatusCode, res.Header.Get("HX-Redirect"))
	}
	_, _, page = r.signedRecovery(t)
	if !strings.Contains(page, "still broken") {
		t.Errorf("updated recovery page did not show new detail: %s", page)
	}

	// Second retry after fix binds the Workspace live!
	fixed = true
	res = r.recoveryPost("/recovery/retry", cookie, token)
	if res.StatusCode != http.StatusNoContent || res.Header.Get("HX-Redirect") != r.base+"/" {
		t.Fatalf("second retry = %d HX-Redirect=%q", res.StatusCode, res.Header.Get("HX-Redirect"))
	}
	if h.reloads != 1 {
		t.Errorf("host.Reload = %d, want 1", h.reloads)
	}
	if r.server.WorkspaceRoot() != validWS {
		t.Errorf("WorkspaceRoot = %q, want %q", r.server.WorkspaceRoot(), validWS)
	}
}

func TestRecoveryHidesNativePickerButtonsWithoutHost(t *testing.T) {
	t.Parallel()
	r := startRecovery(t, screens.Recovery{
		Kind:   screens.RecoveryMissingWorkspace,
		Home:   t.TempDir(),
		Path:   "/tmp/missing",
		Detail: "missing",
	})
	_, _, page := r.signedRecovery(t)
	for _, hidden := range []string{"Choose folder…", "Create new Workspace"} {
		if strings.Contains(page, hidden) {
			t.Errorf("browser-mode recovery page showed host-only button %q", hidden)
		}
	}
}

func TestRecoveryPassesSecurityChecks(t *testing.T) {
	t.Parallel()
	r := startRecovery(t, screens.Recovery{
		Kind:   screens.RecoveryMissingWorkspace,
		Home:   t.TempDir(),
		Path:   "/tmp/missing",
		Detail: "missing",
	}, screens.WithHost(&fakeHost{}))

	// Wrong Host -> 403.
	res := r.send(http.MethodGet, "/", func(req *http.Request) { req.Host = "evil.example:80" })
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("wrong Host = %d, want 403", res.StatusCode)
	}

	// Outside random base path -> 404.
	res = r.sendTo(http.MethodGet, "/recovery", nil)
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("outside base path = %d, want 404", res.StatusCode)
	}

	// Unsigned GET -> 401.
	res = r.send(http.MethodGet, "/", nil)
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("unsigned GET / = %d, want 401", res.StatusCode)
	}

	// Single-use WindowURL works once, second use fails with 401.
	winLink := parse(t, r.server.WindowURL())
	first := r.sendTo(http.MethodGet, winLink.RequestURI(), nil)
	if first.StatusCode != http.StatusOK || len(first.Cookies()) != 1 {
		t.Fatalf("WindowURL sign-in = %d cookies=%d, want 200 and 1 cookie", first.StatusCode, len(first.Cookies()))
	}
	second := r.sendTo(http.MethodGet, winLink.RequestURI(), nil)
	if second.StatusCode != http.StatusUnauthorized {
		t.Errorf("WindowURL second use = %d, want 401", second.StatusCode)
	}

	cookie := first.Cookies()[0]
	pageRes := r.send(http.MethodGet, "/", func(req *http.Request) { req.AddCookie(cookie) })
	if pageRes.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", pageRes.StatusCode)
	}

	// Strict security headers on recovery page.
	for header, want := range map[string]string{
		"Content-Security-Policy":      "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
		"X-Frame-Options":              "DENY",
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cross-Origin-Opener-Policy":   "", // this server has a Host (setSecurityHeaders)
		"Cache-Control":                "no-store",
	} {
		if got := pageRes.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}

	page := body(t, pageRes)
	// No inline scripts, inline styles, or style attributes.
	if strings.Contains(page, "<style") || strings.Contains(page, "style=") {
		t.Error("recovery page contains inline styles")
	}
	for _, scriptTag := range strings.Split(page, "<script")[1:] {
		openTag, _, _ := strings.Cut(scriptTag, ">")
		if !strings.Contains(openTag, `src="`) {
			t.Errorf("recovery page contains inline script: <script%s>", openTag)
		}
	}

	// Disallowed HTTP method -> 405.
	delRes := r.send(http.MethodDelete, "/recovery/choose", func(req *http.Request) { req.AddCookie(cookie) })
	if delRes.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("DELETE = %d, want 405", delRes.StatusCode)
	}

	m := pageToken.FindStringSubmatch(page)
	if len(m) < 2 {
		t.Fatal("recovery page missing POST token")
	}
	token := m[1]

	// POST with wrong Origin -> 403.
	badOrigin := r.send(http.MethodPost, "/recovery/choose", func(req *http.Request) {
		req.AddCookie(cookie)
		req.Header.Set("Origin", "http://evil.example")
		req.Header.Set(tokenHeader, token)
	})
	if badOrigin.StatusCode != http.StatusForbidden {
		t.Errorf("POST with wrong Origin = %d, want 403", badOrigin.StatusCode)
	}

	// POST with wrong token -> 403.
	badToken := r.send(http.MethodPost, "/recovery/choose", func(req *http.Request) {
		req.AddCookie(cookie)
		req.Header.Set("Origin", "http://"+r.host)
		req.Header.Set(tokenHeader, "wrong-token")
	})
	if badToken.StatusCode != http.StatusForbidden {
		t.Errorf("POST with wrong token = %d, want 403", badToken.StatusCode)
	}
}

func TestServerSwitchWorkspaceSwapsLiveBetweenWorkspaces(t *testing.T) {
	t.Parallel()
	wsA := newNamedWorkspace(t, "ws-a", "Alpha Corp")
	wsB := newNamedWorkspace(t, "ws-b", "Beta Labs")

	r := startIn(t, wsA, screens.WithWatchWindow(10*time.Millisecond))
	cookie := r.signIn()

	resA := r.send(http.MethodGet, "/leads", func(req *http.Request) { req.AddCookie(cookie) })
	if bodyA := body(t, resA); !strings.Contains(bodyA, "Alpha Corp") || strings.Contains(bodyA, "Beta Labs") {
		t.Fatalf("before switch, /leads did not show Alpha Corp only")
	}

	storeB, err := store.OpenWorkspace(wsB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storeB.Close() })
	if err := r.server.SwitchWorkspace(storeB); err != nil {
		t.Fatalf("SwitchWorkspace: %v", err)
	}
	if got := r.server.WorkspaceRoot(); got != wsB {
		t.Errorf("WorkspaceRoot = %q, want %q", got, wsB)
	}

	resB := r.send(http.MethodGet, "/leads", func(req *http.Request) { req.AddCookie(cookie) })
	if bodyB := body(t, resB); !strings.Contains(bodyB, "Beta Labs") || strings.Contains(bodyB, "Alpha Corp") {
		t.Fatalf("after switch, /leads did not show Beta Labs only")
	}
}

func TestOpenWorkspaceFolderMigratesLegacyFiles(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	ws, err := screens.OpenWorkspaceFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	if !ws.Imported() {
		t.Fatal("opening a legacy Workspace did not migrate it")
	}
}

type slowPicker struct{ fakeHost }

func (*slowPicker) PickFolder(ctx context.Context, _, _ string) (string, bool, error) {
	select {
	case <-time.After(500 * time.Millisecond):
		return "", false, nil
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
}

func TestPickerResponseOutlivesServerWriteDeadline(t *testing.T) {
	r := startRecovery(t, screens.Recovery{Kind: screens.RecoveryBrokenConfig},
		screens.WithHost(&slowPicker{}), screens.WithWriteTimeout(200*time.Millisecond))
	cookie, token, _ := r.signedRecovery(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.server.Serve(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	origin := "http://" + r.host
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+r.base+"/recovery/choose", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	req.Header.Set("Origin", origin)
	req.Header.Set(tokenHeader, token)
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Errorf("picker cancellation = %d, want 204", res.StatusCode)
	}
}

func TestOpenWorkspaceFolderFallsBackToTrimmedPath(t *testing.T) {
	root := restartWorkspace(t)
	// A non-breaking space avoids Windows aliasing a path with a trailing ASCII space.
	if _, err := screens.OpenWorkspaceFolder(root + "\u00a0"); err == nil {
		t.Fatal("a missing picker path opened a different Workspace")
	}
	ws, err := screens.OpenWorkspaceFolderReporting(root+"\u00a0", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if ws.Root() != root {
		t.Errorf("Workspace root = %q, want %q", ws.Root(), root)
	}
}
