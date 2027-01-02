package screens_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

type switchEnv struct {
	signed
	root       string
	home       string
	configPath string
	host       *fakeHost
}

func newNamedWorkspace(t *testing.T, name, company string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := store.InitializeWorkspace(root, nil, []string{"SWE"}, store.SearchArea{}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "jobs", "SWE", "role", "meta.yml"), meta(company, "Lead"))
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	return root
}

func startSwitchEnv(t *testing.T, root string, host screens.Host) *switchEnv {
	t.Helper()
	home := t.TempDir()
	cfgPath := config.Path(home)
	if err := config.Ensure(cfgPath); err != nil {
		t.Fatal(err)
	}
	body := "# switch test config\nworkspace = " + strconv.Quote(root) + "\nfollow_up_days = 14\nnotes = \"keep me\"\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := []screens.Option{
		screens.WithClock(func() time.Time { return listNow }),
		screens.WithWatchWindow(10 * time.Millisecond),
		screens.WithMachine(screens.Machine{
			Path: cfgPath,
			Read: func() (config.Config, error) { return config.Load(home, "") },
		}),
	}
	if host != nil {
		opts = append(opts, screens.WithHost(host))
	}
	r := startIn(t, root, opts...)
	s := signed{r, r.signIn()}
	fh, _ := host.(*fakeHost)
	return &switchEnv{
		signed:     s,
		root:       root,
		home:       home,
		configPath: cfgPath,
		host:       fh,
	}
}

func (e *switchEnv) configText() string {
	e.t.Helper()
	b, err := os.ReadFile(e.configPath)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *switchEnv) postSwitch(target string) (*http.Response, string) {
	e.t.Helper()
	if !strings.HasPrefix(target, e.base) {
		target = e.base + target
	}
	return e.post(target, "application/x-www-form-urlencoded", nil)
}

func TestSettingsSwitchWorkspaceVisibleOnlyWithHost(t *testing.T) {
	t.Parallel()
	wsA := newNamedWorkspace(t, "ws-a", "Alpha Corp")

	// Browser mode (no host): the Workspace folder stays read-only, Switch Workspace… is hidden,
	// and POST /settings/workspace/switch returns 404.
	browser := startSwitchEnv(t, wsA, nil)
	browserPage := browser.get("/settings?page=folders-and-editor", "")
	if strings.Contains(browserPage, "Switch Workspace") || strings.Contains(browserPage, "/settings/workspace/switch") {
		t.Errorf("browser mode drew Switch Workspace…:\n%s", browserPage)
	}
	says(t, settingRow(t, browserPage, "workspace"), wsA, "To open another, start Rolecall with --dir")
	if res, _ := browser.postSwitch("/settings/workspace/switch"); res.StatusCode != http.StatusNotFound {
		t.Errorf("POST /settings/workspace/switch without host: status %d, want 404", res.StatusCode)
	}

	// Native host mode: Settings › Folders and editor shows Switch Workspace… posting to
	// /settings/workspace/switch with no inline scripts or styles.
	native := startSwitchEnv(t, wsA, &fakeHost{})
	nativePage := native.get("/settings?page=folders-and-editor", "")
	row := settingRow(t, nativePage, "workspace")
	if !strings.Contains(row, wsA) {
		t.Errorf("Workspace row missing current root %q:\n%s", wsA, row)
	}
	if !strings.Contains(row, "Switch Workspace…") {
		t.Errorf("Workspace row missing Switch Workspace… button:\n%s", row)
	}
	if !strings.Contains(row, "data-leaves") {
		t.Errorf("Switch Workspace… does not ask about typed text first:\n%s", row)
	}
	if strings.Contains(row, "--dir") {
		t.Errorf("Workspace row still says how to switch without a host:\n%s", row)
	}
	if got := address(t, row, "hx-post", "/settings/workspace/switch"); got != native.base+"/settings/workspace/switch" {
		t.Errorf("hx-post = %q, want %q", got, native.base+"/settings/workspace/switch")
	}
	assertNoInlineMarkup(t, "Settings Workspace row", row)
	if strings.Contains(nativePage, "<style") || strings.Contains(nativePage, "style=") {
		t.Error("Settings Folders and editor page contains inline styles")
	}
	for _, scriptTag := range strings.Split(nativePage, "<script")[1:] {
		openTag, _, _ := strings.Cut(scriptTag, ">")
		if !strings.Contains(openTag, `src="`) {
			t.Errorf("Settings Folders and editor page contains inline script: <script%s>", openTag)
		}
	}
}

func TestSettingsSwitchWorkspaceValidWritesConfigRebindsAndReleasesWatcherAndLock(t *testing.T) {
	t.Parallel()
	wsA := newNamedWorkspace(t, "ws-a", "Alpha Corp")
	wsB := newNamedWorkspace(t, "ws-b", "Beta Labs")

	home := t.TempDir()
	cfgPath := config.Path(home)
	if err := config.Ensure(cfgPath); err != nil {
		t.Fatal(err)
	}
	initialCfg := "# switch live config\nworkspace = " + strconv.Quote(wsA) + "\nfollow_up_days = 14\nnotes = \"keep me\"\n"
	if err := os.WriteFile(cfgPath, []byte(initialCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	storeA, err := store.OpenWorkspace(wsA)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storeA.Close() })
	h := &fakeHost{picks: []folderPick{{path: wsB, ok: true}}}
	server, err := screens.Listen(storeA,
		screens.WithWatchWindow(20*time.Millisecond),
		screens.WithKeepAlive(20*time.Millisecond),
		screens.WithHost(h),
		screens.WithMachine(screens.Machine{
			Path: cfgPath,
			Read: func() (config.Config, error) { return config.Load(home, "") },
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx) }()
	stop := sync.OnceValue(func() error {
		cancel()
		return <-served
	})
	t.Cleanup(func() { _ = stop() })

	link := parse(t, server.URL())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	signRes, err := client.Get(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	signRes.Body.Close()
	if signRes.StatusCode != http.StatusOK {
		t.Fatalf("sign in: status %d, want 200", signRes.StatusCode)
	}
	origin := "http://" + link.Host
	basePath := strings.TrimSuffix(link.Path, "/")
	l := &live{t: t, root: wsA, server: server, origin: origin, base: origin + basePath, client: client, stop: stop}

	// Before switch: /leads shows Alpha Corp only, and an /events stream is open on wsA.
	leadsBefore := body(t, l.get("/leads"))
	if !strings.Contains(leadsBefore, "Alpha Corp") || strings.Contains(leadsBefore, "Beta Labs") {
		t.Fatalf("before switch /leads did not show Alpha Corp only")
	}
	m := pageToken.FindStringSubmatch(leadsBefore)
	if len(m) < 2 {
		t.Fatal("missing POST token on /leads")
	}
	token := m[1]

	oldStream := l.stream()
	oldStream.waitFor("initial refresh on wsA", func(e sseEvent) bool { return e.name == "refresh" })

	// Switch Workspace to wsB via Settings › Folders and editor.
	switchRes := l.post("/settings/workspace/switch", token)
	switchBody := body(t, switchRes)
	if switchRes.StatusCode != http.StatusNoContent || switchBody != "" {
		t.Fatalf("POST /settings/workspace/switch = %d %q, want 204 empty", switchRes.StatusCode, switchBody)
	}
	if got := switchRes.Header.Get("HX-Redirect"); got != basePath+"/" {
		t.Errorf("HX-Redirect = %q, want %q", got, basePath+"/")
	}
	if h.reloads != 1 {
		t.Errorf("host.Reload calls = %d, want 1", h.reloads)
	}
	if len(h.pickCalls) != 1 || h.pickCalls[0].title != "Switch Workspace" || h.pickCalls[0].initial != wsA {
		t.Errorf("pickCalls = %#v, want [{Switch Workspace %q}]", h.pickCalls, wsA)
	}

	// config.toml was updated to wsB while preserving comments and other keys.
	cfgBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfgText := string(cfgBytes)
	for _, want := range []string{"# switch live config", "workspace = " + strconv.Quote(wsB), "follow_up_days = 14", `notes = "keep me"`} {
		if !strings.Contains(cfgText, want) {
			t.Errorf("config.toml missing %q:\n%s", want, cfgText)
		}
	}
	loadedCfg, err := config.Load(home, "")
	if err != nil || loadedCfg.Workspace != wsB {
		t.Fatalf("config.Load = (%+v, %v), want workspace %q", loadedCfg, err, wsB)
	}

	// Server rebound live: WorkspaceRoot, /leads, and Settings all reflect wsB.
	if got := server.WorkspaceRoot(); got != wsB {
		t.Errorf("server.WorkspaceRoot() = %q, want %q", got, wsB)
	}
	leadsAfter := body(t, l.get("/leads"))
	if !strings.Contains(leadsAfter, "Beta Labs") || strings.Contains(leadsAfter, "Alpha Corp") {
		t.Fatalf("after switch /leads did not show Beta Labs only")
	}
	settingsAfter := body(t, l.get("/settings?page=folders-and-editor"))
	if !strings.Contains(settingsAfter, wsB) || strings.Contains(settingsAfter, wsA) {
		t.Errorf("Settings › Folders and editor did not update to wsB:\n%s", settingsAfter)
	}

	// Old hub stopped: the /events stream opened before the switch ends cleanly.
	closed := false
	deadline := time.After(3 * time.Second)
	for !closed {
		select {
		case _, ok := <-oldStream.events:
			if !ok {
				closed = true
			}
		case <-deadline:
			t.Fatal("old /events stream did not close after SwitchWorkspace")
		}
	}

	// Old watcher stopped and new watcher active: editing wsA emits nothing on a new
	// /events stream, while editing wsB emits a changed event for wsB's application.
	newStream := l.stream()
	newStream.waitFor("initial refresh on wsB", func(e sseEvent) bool { return e.name == "refresh" })

	write(t, filepath.Join(wsA, "jobs", "SWE", "role", "notes.md"), "touched old workspace")
	write(t, filepath.Join(wsB, "jobs", "SWE", "role", "notes.md"), "touched new workspace")
	ev := newStream.waitFor("changed event for wsB", func(e sseEvent) bool { return e.name == "changed" })
	if !strings.Contains(ev.data, `"SWE/role"`) {
		t.Errorf("new stream changed data = %q, want SWE/role", ev.data)
	}

	// Old Workspace lock is not held: another Store can acquire Exclusively immediately.
	otherA, err := store.OpenWorkspace(wsA)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = otherA.Close() }()
	lockCtx, lockCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer lockCancel()
	if err := otherA.Exclusively(lockCtx, func(*store.Store) error { return nil }); err != nil {
		t.Errorf("old Workspace lock still held after switch: %v", err)
	}
}

func TestSettingsSwitchWorkspaceRefusesInvalidFoldersAndPickerError(t *testing.T) {
	t.Parallel()
	wsA := newNamedWorkspace(t, "ws-a", "Alpha Corp")
	notWS := t.TempDir()
	if err := os.WriteFile(filepath.Join(notWS, "readme.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	plainFile := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(plainFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")

	h := &fakeHost{picks: []folderPick{
		{path: notWS, ok: true},
		{path: plainFile, ok: true},
		{path: missingDir, ok: true},
		{path: "", ok: true},
		{err: errors.New("portal unavailable")},
	}}
	env := startSwitchEnv(t, wsA, h)
	beforeCfg := env.configText()

	cases := []struct {
		name string
		want string
	}{
		{"non-Workspace folder", "not a Rolecall Workspace"},
		{"regular file", "not a folder"},
		{"missing path", "does not exist"},
		{"empty path", "No folder was chosen"},
		{"picker error", "Could not open folder picker: portal unavailable"},
	}
	for _, tc := range cases {
		res, out := env.postSwitch("/settings/workspace/switch")
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", tc.name, res.StatusCode)
		}
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s: feedback = %q, want substring %q", tc.name, out, tc.want)
		}
		assertNoInlineMarkup(t, tc.name+" feedback", out)
	}

	if got := env.configText(); got != beforeCfg {
		t.Errorf("config.toml changed after refused picks:\ngot:  %s\nwant: %s", got, beforeCfg)
	}
	if got := env.server.WorkspaceRoot(); got != wsA {
		t.Errorf("WorkspaceRoot = %q, want %q", got, wsA)
	}
	if leads := env.get("/leads", ""); !strings.Contains(leads, "Alpha Corp") {
		t.Errorf("active Workspace changed after refused picks")
	}
	if h.reloads != 0 {
		t.Errorf("host.Reload calls = %d, want 0", h.reloads)
	}
}

func TestSettingsSwitchWorkspaceCancelledChangesNothing(t *testing.T) {
	t.Parallel()
	wsA := newNamedWorkspace(t, "ws-a", "Alpha Corp")
	h := &fakeHost{picks: []folderPick{{ok: false}}}
	env := startSwitchEnv(t, wsA, h)
	beforeCfg := env.configText()

	res, out := env.postSwitch("/settings/workspace/switch")
	if res.StatusCode != http.StatusNoContent || out != "" {
		t.Fatalf("cancelled switch = %d %q, want 204 empty", res.StatusCode, out)
	}
	if got := res.Header.Get("HX-Redirect"); got != "" {
		t.Errorf("cancelled switch set HX-Redirect = %q, want empty", got)
	}
	if got := env.configText(); got != beforeCfg {
		t.Errorf("cancelled switch modified config.toml")
	}
	if got := env.server.WorkspaceRoot(); got != wsA {
		t.Errorf("cancelled switch changed WorkspaceRoot to %q", got)
	}
	if h.reloads != 0 {
		t.Errorf("cancelled switch called Reload %d times, want 0", h.reloads)
	}
}

// mutatingHost runs a hook during PickFolder, to exercise config.toml breaking while the
// native folder picker dialog is open.
type mutatingHost struct {
	*fakeHost
	onPick func()
}

func (m *mutatingHost) PickFolder(ctx context.Context, title, initial string) (string, bool, error) {
	if m.onPick != nil {
		m.onPick()
	}
	return m.fakeHost.PickFolder(ctx, title, initial)
}

func TestSettingsSwitchWorkspaceBrokenConfigNeverOverwritten(t *testing.T) {
	t.Parallel()
	wsA := newNamedWorkspace(t, "ws-a", "Alpha Corp")
	wsB := newNamedWorkspace(t, "ws-b", "Beta Labs")
	const brokenTOML = "workspace = \"keep-me\"\neditor = [\n"

	// 1. config.toml already broken before switching.
	h1 := &fakeHost{picks: []folderPick{{path: wsB, ok: true}}}
	env1 := startSwitchEnv(t, wsA, h1)
	if err := os.WriteFile(env1.configPath, []byte(brokenTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	res, out := env1.postSwitch("/settings/workspace/switch")
	if res.StatusCode != http.StatusOK || !strings.Contains(out, "config.toml") || !strings.Contains(out, "line 2") {
		t.Fatalf("broken config before switch = %d %q, want config.toml error with line", res.StatusCode, out)
	}
	if got := env1.configText(); got != brokenTOML {
		t.Fatalf("broken config.toml was overwritten!\ngot:  %q\nwant: %q", got, brokenTOML)
	}
	if got := env1.server.WorkspaceRoot(); got != wsA {
		t.Errorf("WorkspaceRoot = %q, want %q", got, wsA)
	}
	if h1.reloads != 0 {
		t.Errorf("Reload called %d times on broken config, want 0", h1.reloads)
	}

	// 2. config.toml becomes broken while the folder picker is open.
	var env2 *switchEnv
	h2 := &mutatingHost{
		fakeHost: &fakeHost{picks: []folderPick{{path: wsB, ok: true}}},
		onPick: func() {
			if err := os.WriteFile(env2.configPath, []byte(brokenTOML), 0o600); err != nil {
				t.Errorf("corrupt config during pick: %v", err)
			}
		},
	}
	env2 = startSwitchEnv(t, wsA, h2)
	res, out = env2.postSwitch("/settings/workspace/switch")
	if res.StatusCode != http.StatusOK || !strings.Contains(out, "config.toml") {
		t.Fatalf("broken config mid-pick = %d %q, want config.toml error", res.StatusCode, out)
	}
	if got := env2.configText(); got != brokenTOML {
		t.Fatalf("mid-pick broken config.toml was overwritten!\ngot:  %q\nwant: %q", got, brokenTOML)
	}
	if got := env2.server.WorkspaceRoot(); got != wsA {
		t.Errorf("WorkspaceRoot = %q, want %q", got, wsA)
	}
	if h2.reloads != 0 {
		t.Errorf("Reload called %d times on mid-pick broken config, want 0", h2.reloads)
	}
}

func TestGitWorkspaceNeedsConfirmation(t *testing.T) {
	t.Parallel()
	current := newNamedWorkspace(t, "current", "Alpha")
	target := newNamedWorkspace(t, "target", "Beta")
	if err := os.WriteFile(filepath.Join(filepath.Dir(target), ".git"), []byte("gitdir: elsewhere"), 0600); err != nil {
		t.Fatal(err)
	}
	pick := folderPick{path: target, ok: true}
	host := &fakeHost{picks: []folderPick{pick, {}, pick, pick}}
	env := startSwitchEnv(t, current, host)
	env.postSwitch("/settings/workspace/switch")
	if env.server.WorkspaceRoot() != current || len(host.pickCalls) != 2 || !strings.Contains(host.pickCalls[1].title, "Git") {
		t.Fatal("expected a Git warning and no switch after cancellation")
	}
	env.postSwitch("/settings/workspace/switch")
	if env.server.WorkspaceRoot() != target {
		t.Fatal("confirmed switch failed")
	}
}
