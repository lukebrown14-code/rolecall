package screens_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// folderPick is one scripted outcome for fakeHost.PickFolder.
type folderPick struct {
	path string
	ok   bool
	err  error
}

// pickCall records the arguments passed to fakeHost.PickFolder.
type pickCall struct {
	title   string
	initial string
}

// fakeHost is a reusable test stand-in for screens.Host. It records every native action and
// returns scripted folder picks in FIFO order; once the script is spent, PickFolder
// behaves as cancelled.
type fakeHost struct {
	mu sync.Mutex

	picks       []folderPick
	pickCalls   []pickCall
	reveals     [][]string
	opened      []string
	appearances []string
	reloads     int
	// asked is each Editor command shown, and allowEditor the Owner's answer. onAsk runs
	// while the question is open.
	asked       []string
	allowEditor bool
	onAsk       func()

	revealErr     error
	openErr       error
	appearanceErr error
	reloadErr     error
}

var _ screens.Host = (*fakeHost)(nil)

func (h *fakeHost) PickFolder(_ context.Context, title, initial string) (string, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pickCalls = append(h.pickCalls, pickCall{title: title, initial: initial})
	if len(h.picks) == 0 {
		return "", false, nil
	}
	next := h.picks[0]
	h.picks = h.picks[1:]
	return next.path, next.ok, next.err
}

// ConfirmEditor answers as the window does: a page that has gone gets no approval.
func (h *fakeHost) ConfirmEditor(ctx context.Context, command string) (bool, error) {
	h.mu.Lock()
	h.asked = append(h.asked, command)
	allow, onAsk := h.allowEditor, h.onAsk
	h.mu.Unlock()
	if onAsk != nil {
		onAsk()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return allow, nil
}

func (h *fakeHost) Reveal(paths ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reveals = append(h.reveals, slices.Clone(paths))
	return h.revealErr
}

func (h *fakeHost) OpenExternal(rawURL string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.opened = append(h.opened, rawURL)
	return h.openErr
}

func (h *fakeHost) SetAppearance(mode string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.appearances = append(h.appearances, mode)
	return h.appearanceErr
}

func (h *fakeHost) Reload() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reloads++
	return h.reloadErr
}

func TestFakeHostRecordsCallsAndScriptedPicks(t *testing.T) {
	t.Parallel()
	pickErr := errors.New("picker unavailable")
	h := &fakeHost{
		picks: []folderPick{
			{path: "/tmp/chosen-workspace", ok: true},
			{ok: false},
			{err: pickErr},
		},
	}

	ctx := context.Background()
	gotPath, ok, err := h.PickFolder(ctx, "Choose Workspace", "/tmp")
	if err != nil || !ok || gotPath != "/tmp/chosen-workspace" {
		t.Fatalf("first PickFolder = (%q, %v, %v), want (/tmp/chosen-workspace, true, nil)", gotPath, ok, err)
	}
	gotPath, ok, err = h.PickFolder(ctx, "Choose Downloads", "")
	if err != nil || ok || gotPath != "" {
		t.Fatalf("second PickFolder = (%q, %v, %v), want (\"\", false, nil)", gotPath, ok, err)
	}
	gotPath, ok, err = h.PickFolder(ctx, "Choose Folder", "/tmp/other")
	if !errors.Is(err, pickErr) || ok || gotPath != "" {
		t.Fatalf("third PickFolder = (%q, %v, %v), want (\"\", false, %v)", gotPath, ok, err, pickErr)
	}
	// Once scripted picks are exhausted, PickFolder acts as cancelled.
	gotPath, ok, err = h.PickFolder(ctx, "After Script", "")
	if err != nil || ok || gotPath != "" {
		t.Fatalf("exhausted PickFolder = (%q, %v, %v), want (\"\", false, nil)", gotPath, ok, err)
	}

	wantCalls := []pickCall{
		{title: "Choose Workspace", initial: "/tmp"},
		{title: "Choose Downloads", initial: ""},
		{title: "Choose Folder", initial: "/tmp/other"},
		{title: "After Script", initial: ""},
	}
	if !slices.Equal(h.pickCalls, wantCalls) {
		t.Errorf("pickCalls = %#v, want %#v", h.pickCalls, wantCalls)
	}

	// Reveal records single and multi-file calls defensively.
	batch := []string{"/tmp/downloads/resume.pdf", "/tmp/downloads/cover.pdf"}
	if err := h.Reveal("/tmp/downloads/only.pdf"); err != nil {
		t.Fatalf("Reveal single: %v", err)
	}
	if err := h.Reveal(batch...); err != nil {
		t.Fatalf("Reveal batch: %v", err)
	}
	batch[0] = "/tmp/mutated"
	if len(h.reveals) != 2 ||
		!slices.Equal(h.reveals[0], []string{"/tmp/downloads/only.pdf"}) ||
		!slices.Equal(h.reveals[1], []string{"/tmp/downloads/resume.pdf", "/tmp/downloads/cover.pdf"}) {
		t.Errorf("reveals = %#v", h.reveals)
	}

	if err := h.OpenExternal("https://example.com/roles/1"); err != nil {
		t.Fatalf("OpenExternal: %v", err)
	}
	if !slices.Equal(h.opened, []string{"https://example.com/roles/1"}) {
		t.Errorf("opened = %#v", h.opened)
	}

	if err := h.SetAppearance("dark"); err != nil {
		t.Fatalf("SetAppearance: %v", err)
	}
	if !slices.Equal(h.appearances, []string{"dark"}) {
		t.Errorf("appearances = %#v", h.appearances)
	}

	if err := h.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if h.reloads != 1 {
		t.Errorf("reloads = %d, want 1", h.reloads)
	}

	// Error injection for every action.
	h.revealErr = errors.New("reveal failed")
	h.openErr = errors.New("open failed")
	h.appearanceErr = errors.New("appearance failed")
	h.reloadErr = errors.New("reload failed")
	if !errors.Is(h.Reveal("/tmp/a.pdf"), h.revealErr) {
		t.Error("Reveal did not return revealErr")
	}
	if !errors.Is(h.OpenExternal("https://example.com"), h.openErr) {
		t.Error("OpenExternal did not return openErr")
	}
	if !errors.Is(h.SetAppearance("light"), h.appearanceErr) {
		t.Error("SetAppearance did not return appearanceErr")
	}
	if !errors.Is(h.Reload(), h.reloadErr) {
		t.Error("Reload did not return reloadErr")
	}
}

// The native window goes without Cross-Origin-Opener-Policy, which costs it a second web
// process, and keeps every other header. A browser gets them all (TestSecurityHeaders).
func TestNativeWindowDropsOnlyTheOpenerPolicy(t *testing.T) {
	t.Parallel()
	browser, native := startIn(t, testenv.ImportedFixture(t, fixture)), startIn(t, testenv.ImportedFixture(t, fixture), screens.WithHost(&fakeHost{}))
	headers := func(r *run) http.Header {
		cookie := r.signIn()
		h := r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }).Header
		for _, varies := range []string{"Date", "Content-Length", "Rolecall-Version"} {
			h.Del(varies)
		}
		return h
	}
	want, got := headers(browser), headers(native)
	if want.Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Error("a browser's page lacks Cross-Origin-Opener-Policy")
	}
	want.Del("Cross-Origin-Opener-Policy")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("native headers = %v, want %v", got, want)
	}
}

// No screen uses the Desktop host yet: wiring WithHost leaves every page unchanged and
// triggers no host actions.
func TestWithHostLeavesExistingPagesUnchanged(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, time.January, 15, 9, 0, 0, 0, time.UTC)
	clock := screens.WithClock(func() time.Time { return fixed })
	h := &fakeHost{}

	// Both read one Workspace, so the pages name the same folder.
	root := testenv.SQLiteFixture(t, fixture)
	without := startIn(t, root, clock)
	with := startIn(t, root, clock, screens.WithHost(h))

	normalize := func(r *run, html string) string {
		html = strings.ReplaceAll(html, r.base, "/BASE")
		html = pageVersion.ReplaceAllString(html, `data-version="VERSION"`)
		return pageToken.ReplaceAllString(html, `"X-Rolecall-Token":"TOKEN"`)
	}

	for _, s := range screenRoutes {
		gotWithout := normalize(without, without.page(s.path))
		gotWith := normalize(with, with.page(s.path))
		if gotWith != gotWithout {
			t.Errorf("%s rendered differently with WithHost", s.name)
		}
	}

	if len(h.pickCalls) != 0 || len(h.reveals) != 0 || len(h.opened) != 0 || len(h.appearances) != 0 || h.reloads != 0 {
		t.Errorf("rendering pages unexpectedly called host: picks=%d reveals=%d opened=%d appearances=%d reloads=%d",
			len(h.pickCalls), len(h.reveals), len(h.opened), len(h.appearances), h.reloads)
	}
}
