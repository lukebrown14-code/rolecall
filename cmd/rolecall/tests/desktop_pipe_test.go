package main_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// pipeWait bounds every wait for the child, so a broken contract fails and does not hang.
const pipeWait = 20 * time.Second

// parent plays the program that starts Rolecall, as Electron does: it holds the other end of
// the child's stdin and stdout, and speaks docs/reference/desktop-pipe.md.
type parent struct {
	t       *testing.T
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	lines   chan string
	stderr  strings.Builder
	exited  chan struct{}
	exitErr error
	client  *http.Client
	origin  string
	base    string
}

func startParent(t *testing.T, home string, args ...string) *parent {
	t.Helper()
	return startChild(t, home, append([]string{"desktop-pipe"}, args...)...)
}

// startChild runs rolecall with args and reads the lines it prints.
func startChild(t *testing.T, home string, args ...string) *parent {
	t.Helper()
	p := &parent{t: t, lines: make(chan string, 16), exited: make(chan struct{})}
	p.cmd = exec.Command(buildNoGUIRolecall(t), args...)
	p.cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME=")
	p.cmd.Stderr = &p.stderr
	var err error
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if p.stdout, err = p.cmd.StdoutPipe(); err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		scanner := bufio.NewScanner(p.stdout)
		for scanner.Scan() {
			p.lines <- scanner.Text()
		}
		close(p.lines)
		p.exitErr = p.cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.exited
	})
	return p
}

// next is the child's next message, which must be one JSON object on one line.
func (p *parent) next() map[string]any {
	p.t.Helper()
	select {
	case line, ok := <-p.lines:
		if !ok {
			<-p.exited
			p.t.Fatalf("the child closed the pipe: %v; stderr: %s", p.exitErr, p.stderr.String())
		}
		var message map[string]any
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			p.t.Fatalf("the child wrote %q, which is not a message: %v", line, err)
		}
		return message
	case <-time.After(pipeWait):
		p.t.Fatal("no message from the child")
	}
	return nil
}

func (p *parent) send(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.stdin, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

func (p *parent) waitForExit() error {
	p.t.Helper()
	select {
	case <-p.exited:
		return p.exitErr
	case <-time.After(pipeWait):
		p.t.Fatalf("the child did not exit; its stderr and goroutines: %s", p.goroutines())
	}
	return nil
}

// goroutines ends a child that is stuck, and returns its stderr with what each goroutine was
// doing, which Go prints for SIGQUIT.
func (p *parent) goroutines() string {
	if runtime.GOOS != "windows" {
		_ = exec.Command("kill", "-QUIT", fmt.Sprint(p.cmd.Process.Pid)).Run()
		select {
		case <-p.exited:
			return p.stderr.String()
		case <-time.After(5 * time.Second):
		}
	}
	_ = p.cmd.Process.Kill()
	<-p.exited
	return "(it did not answer SIGQUIT) " + p.stderr.String()
}

// open goes through the start of the contract and signs in with the link.
func (p *parent) open() {
	p.t.Helper()
	if hello := p.next(); hello["type"] != "hello" || hello["version"] != "dev" {
		p.t.Fatalf("first message = %v, want hello with the version", hello)
	}
	p.send(`{"type":"start"}`)
	ready := p.next()
	if ready["action"] == "set_appearance" {
		if ready["type"] != "request" || ready["mode"] != "system" && ready["mode"] != "light" && ready["mode"] != "dark" {
			p.t.Fatalf("message before ready = %v, want a valid set_appearance request", ready)
		}
		id := ready["id"]
		p.send(fmt.Sprintf(`{"type":"reply","id":%.0f}`, id))
		ready = p.next()
	}
	link, _ := ready["url"].(string)
	if ready["type"] != "ready" || link == "" {
		p.t.Fatalf("message after start = %v, want ready with a link", ready)
	}
	p.signIn(link)
}

func TestDesktopPipeAppliesSavedThemeBeforeReady(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, workspace := t.TempDir(), legacyWorkspace(t)
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf("workspace = %q\ntheme = \"dark\"\n", workspace)), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := config.Load(home, ""); err != nil || cfg.Theme != config.ThemeDark {
		t.Fatalf("saved theme load = %q, %v; want dark", cfg.Theme, err)
	}
	p := startParent(t, home, "--dir", workspace)
	if hello := p.next(); hello["type"] != "hello" {
		t.Fatalf("first message = %v, want hello", hello)
	}
	p.send(`{"type":"start"}`)
	request := p.next()
	if request["type"] != "request" || request["action"] != "set_appearance" || request["mode"] != "dark" {
		t.Fatalf("message before ready = %v, want dark appearance", request)
	}
	p.send(fmt.Sprintf(`{"type":"reply","id":%.0f}`, request["id"]))
	ready := p.next()
	if ready["type"] != "ready" {
		t.Fatalf("message after appearance = %v, want ready", ready)
	}
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Fatalf("exit after pipe closed: %v; stderr: %s", err, p.stderr.String())
	}
}

func TestDesktopPipeOpensWhenAppearanceIsRejected(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, workspace := t.TempDir(), legacyWorkspace(t)
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("theme = \"dark\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startParent(t, home, "--dir", workspace)
	if hello := p.next(); hello["type"] != "hello" {
		t.Fatalf("first message = %v, want hello", hello)
	}
	p.send(`{"type":"start"}`)
	request := p.next()
	if request["type"] != "request" || request["action"] != "set_appearance" || request["mode"] != "dark" {
		t.Fatalf("message before ready = %v, want dark appearance", request)
	}
	p.send(fmt.Sprintf(`{"type":"reply","id":%.0f,"error":"appearance unavailable"}`, request["id"]))
	ready := p.next()
	if ready["type"] != "ready" {
		t.Fatalf("message after rejected appearance = %v, want ready", ready)
	}
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Fatalf("exit after pipe closed: %v; stderr: %s", err, p.stderr.String())
	}
}

// signIn uses the single-use link.
func (p *parent) signIn(link string) {
	p.t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		p.t.Fatal(err)
	}
	p.origin, p.base = "http://"+u.Host, strings.TrimSuffix(u.Path, "/")
	jar, err := cookiejar.New(nil)
	if err != nil {
		p.t.Fatal(err)
	}
	p.client = &http.Client{Jar: jar, Timeout: pipeWait}
	if status, _ := p.get(link); status != http.StatusOK {
		p.t.Fatalf("sign-in: status %d, want 200", status)
	}
	if res, err := http.Get(link); err != nil {
		p.t.Fatal(err)
	} else if res.Body.Close(); res.StatusCode != http.StatusUnauthorized {
		p.t.Errorf("the link used again: status %d, want 401", res.StatusCode)
	}
}

func (p *parent) get(target string) (int, string) {
	p.t.Helper()
	res, err := p.client.Get(target)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return res.StatusCode, string(text)
}

// post is a change as a signed-in page sends it.
func (p *parent) post(path, token string, form url.Values) *http.Request {
	p.t.Helper()
	req, err := http.NewRequest(http.MethodPost, p.origin+p.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", p.origin)
	req.Header.Set("X-Rolecall-Token", token)
	return req
}

func (p *parent) pageToken() string {
	p.t.Helper()
	status, page := p.get(p.origin + p.base + "/")
	match := pageToken.FindStringSubmatch(page)
	if status != http.StatusOK || match == nil {
		p.t.Fatalf("the page after sign-in: status %d, token found %v", status, match != nil)
	}
	return match[1]
}

// awaitLock returns once the child has the Workspace lock file open, as it does while it
// waits for the lock. Only Linux shows another program's open files, so elsewhere it gives
// the child time to get there.
func (p *parent) awaitLock(workspace string) {
	p.t.Helper()
	if runtime.GOOS != "linux" {
		time.Sleep(2 * time.Second)
		return
	}
	lock, err := filepath.EvalSymlinks(filepath.Join(workspace, ".rolecall-lock"))
	if err != nil {
		p.t.Fatal(err)
	}
	files := fmt.Sprintf("/proc/%d/fd", p.cmd.Process.Pid)
	for deadline := time.Now().Add(pipeWait / 2); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		entries, _ := os.ReadDir(files)
		for _, entry := range entries {
			if target, _ := os.Readlink(filepath.Join(files, entry.Name())); target == lock {
				return
			}
		}
	}
	p.t.Fatal("the change never waited for the Workspace lock")
}

// A program that starts Rolecall opens the Desktop app over the pipe, and nothing touches
// the Workspace until it has accepted the version.
func TestDesktopPipeOpensAndClosesWithThePipe(t *testing.T) {
	workspace, temp := legacyWorkspace(t), t.TempDir()
	buildNoGUIRolecall(t) // before TMPDIR moves, so the shared build does not land there
	t.Setenv("TMPDIR", temp)
	p := startParent(t, t.TempDir(), "--dir", workspace)
	database := filepath.Join(workspace, "rolecall.sqlite")
	hello := <-p.lines
	if hello != `{"type":"hello","version":"dev"}` {
		t.Fatalf("first message = %s", hello)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(database); !os.IsNotExist(err) {
		t.Fatalf("the Workspace was opened before the parent accepted the version: %v", err)
	}
	p.lines <- hello // open reads it again
	p.open()
	p.pageToken()
	if _, err := os.Stat(database); err != nil {
		t.Fatalf("the Workspace was not opened: %v", err)
	}
	if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
		t.Errorf("the link may be in a file: TMPDIR holds %v (%v)", left, err)
	}
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Errorf("exit after the pipe closed: %v; stderr: %s", err, p.stderr.String())
	}
}

// A parent that does not accept the version closes the pipe, and the Workspace is untouched.
func TestDesktopPipeRefusedVersionTouchesNothing(t *testing.T) {
	home := t.TempDir()
	p := startParent(t, home)
	p.next()
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
	}
	if left, err := os.ReadDir(home); err != nil || len(left) != 0 {
		t.Errorf("the home folder holds %v (%v), want nothing", left, err)
	}
}

// Recovering a Workspace reloads the window: the request goes to the parent, and the page is
// answered once the parent has replied.
func TestDesktopPipeReload(t *testing.T) {
	home, workspace := t.TempDir(), legacyWorkspace(t)
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("workspace = \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startParent(t, home)
	p.open()
	token := p.pageToken()
	if err := os.WriteFile(configPath, fmt.Appendf(nil, "workspace = %q\n", workspace), 0o600); err != nil {
		t.Fatal(err)
	}
	status := make(chan int, 1)
	go func() {
		res, err := p.client.Do(p.post("/recovery/retry", token, nil))
		if err != nil {
			status <- 0
			return
		}
		res.Body.Close()
		status <- res.StatusCode
	}()
	request := p.next()
	if request["type"] != "request" || request["action"] != "reload" || request["id"] == nil {
		t.Fatalf("message = %v, want a reload request", request)
	}
	select {
	case got := <-status:
		t.Fatalf("the page was answered (status %d) before the parent replied", got)
	case <-time.After(100 * time.Millisecond):
	}
	link, ok := request["url"].(string)
	if !ok {
		t.Fatal("reload request did not carry a sign-in link")
	}
	p.send(fmt.Sprintf(`{"type":"reply","id":%v}`, request["id"]))
	if got := <-status; got != http.StatusNoContent {
		t.Errorf("recovery: status %d, want 204", got)
	}
	p.signIn(link)
	if _, page := p.get(p.origin + p.base + "/today"); !strings.Contains(page, "Today") {
		t.Error("the recovered Workspace does not show Today")
	}
}

// holdLock takes the Workspace lock as another program does, until release is called. The
// Store it returns is the other program's.
func holdLock(t *testing.T, workspace string) (other *store.Store, release func()) {
	t.Helper()
	other, err := store.OpenWorkspace(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	held, let, released := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		released <- other.Exclusively(context.Background(), func(*store.Store) error {
			close(held)
			<-let
			return nil
		})
	}()
	<-held
	release = sync.OnceFunc(func() {
		close(let)
		if err := <-released; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	return other, release
}

// staysOpen fails the test if the child exits within the time a page is given to finish.
func (p *parent) staysOpen() {
	p.t.Helper()
	select {
	case <-p.exited:
		p.t.Errorf("the child exited with a write still waiting: %v; stderr: %s", p.exitErr, p.stderr.String())
	case <-time.After(4 * time.Second):
	}
}

// sendChange posts form and returns once the child is handling it: the client asks before it
// sends the body, and the child answers that only when the handler reads it. awaitLock cannot
// say this, because the child also takes the lock by itself, to record edited Documents.
func (p *parent) sendChange(path, token string, form url.Values) {
	p.t.Helper()
	reading := make(chan struct{})
	req := p.post(path, token, form)
	req.Header.Set("Expect", "100-continue")
	req = req.WithContext(httptrace.WithClientTrace(p.t.Context(), &httptrace.ClientTrace{
		Got100Continue: func() { close(reading) },
	}))
	client := &http.Client{Jar: p.client.Jar, Transport: &http.Transport{ExpectContinueTimeout: pipeWait}}
	go func() {
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-reading:
	case <-time.After(pipeWait):
		p.t.Fatal("the child never read the change")
	}
}

// The parent crashes, which breaks both ends of the pipe, while a change waits for another
// writer for longer than a page is given to finish. The change is still made, and only then
// does the child exit.
func TestDesktopPipeClosingFinishesAWrite(t *testing.T) {
	workspace := legacyWorkspace(t)
	p := startParent(t, t.TempDir(), "--dir", workspace)
	p.open()
	token := p.pageToken()

	other, release := holdLock(t, workspace)
	p.sendChange("/settings/track/add", token, url.Values{"name": {"Robotics"}})
	_ = p.stdout.Close()
	_ = p.stdin.Close()
	p.staysOpen()
	release()
	if err := p.waitForExit(); err != nil {
		t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
	}
	settings, err := other.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fmt.Sprint(settings), "Robotics") {
		t.Errorf("the change was lost: Settings are %v", settings)
	}
}

// signal sends the child a signal by name, which the syscall package lacks on Windows.
func (p *parent) signal(name string) {
	p.t.Helper()
	if out, err := exec.Command("kill", "-"+name, fmt.Sprint(p.cmd.Process.Pid)).CombinedOutput(); err != nil {
		p.t.Fatalf("kill -%s: %v: %s", name, err, out)
	}
}

// Changes have reached the child on connections it thinks are idle, but it has not read them
// when it is told to stop. A paused child stands for a busy computer. Each is still
// made. Each is a note on its own Application, so none can refuse another.
func TestStoppingAnswersWhatHasArrived(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot pause a program with a signal")
	}
	const example = "../../../examples/workspace"
	folders, err := filepath.Glob(filepath.Join(example, "jobs", "*", "*"))
	// A page that has not seen the notes already there would be refused.
	folders = slices.DeleteFunc(folders, func(folder string) bool {
		_, err := os.Stat(filepath.Join(folder, "notes.md"))
		return err == nil
	})
	if err != nil || len(folders) < 10 {
		t.Fatalf("%d example Applications without notes (%v), want 10 or more", len(folders), err)
	}
	for _, tc := range []struct {
		mode string
		open func(t *testing.T, workspace string) *parent
		stop func(p *parent)
	}{
		{"pipe", openPipe, func(p *parent) { _ = p.stdin.Close() }},
		{"browser", openBrowser, func(p *parent) { _ = p.cmd.Process.Signal(os.Interrupt) }},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			workspace := filepath.Join(t.TempDir(), "ws")
			if err := os.CopyFS(workspace, os.DirFS(example)); err != nil {
				t.Fatal(err)
			}
			p := tc.open(t, workspace)
			token := p.pageToken()
			// Each connection has answered a page, so the child counts it as idle.
			conns := make([]*http.Client, len(folders))
			for i := range conns {
				conns[i] = &http.Client{Jar: p.client.Jar, Transport: &http.Transport{}}
				res, err := conns[i].Get(p.origin + p.base + "/static/shell.js")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, res.Body)
				res.Body.Close()
			}
			time.Sleep(100 * time.Millisecond)

			p.signal("STOP")
			var sent, answered sync.WaitGroup
			for i, client := range conns {
				sent.Add(1)
				id := filepath.Base(filepath.Dir(folders[i])) + "/" + filepath.Base(folders[i])
				req := p.post("/record/note?app="+url.QueryEscape(id), token, url.Values{"note": {"Sent while closing"}})
				req = req.WithContext(httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
					GotConn: func(c httptrace.GotConnInfo) {
						if !c.Reused {
							t.Error("the change was not sent on an idle connection")
						}
					},
					WroteRequest: func(httptrace.WroteRequestInfo) { sent.Done() },
				}))
				answered.Go(func() {
					res, err := client.Do(req)
					if err != nil {
						t.Errorf("a change was cut off: %v", err)
						return
					}
					res.Body.Close()
					if res.StatusCode != http.StatusOK {
						t.Errorf("a change was answered with status %d", res.StatusCode)
					}
				})
			}
			sent.Wait()
			if tc.mode == "browser" && runtime.GOOS == "darwin" {
				// macOS sometimes never delivers a Ctrl+C sent to a paused
				// program: Go was still waiting for it 12 seconds after the
				// program carried on. Sent just after, it always arrived.
				p.signal("CONT")
				tc.stop(p)
			} else {
				tc.stop(p)
				p.signal("CONT")
			}
			if err := p.waitForExit(); err != nil {
				t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
			}
			answered.Wait()
			for _, folder := range folders {
				rel, err := filepath.Rel(example, folder)
				if err != nil {
					t.Fatal(err)
				}
				notes, err := os.ReadFile(filepath.Join(workspace, rel, "notes.md"))
				if !strings.Contains(string(notes), "Sent while closing") {
					t.Errorf("%s: the change was lost (%v)", rel, err)
				}
			}
		})
	}
}

// Pages that keep asking, on old connections and new ones, do not hold up the end. Only a write
// in progress does. What is allowed is the grace periods in Serve and room for a slow computer.
func TestStoppingIsNotHeldUpByNewRequests(t *testing.T) {
	const allowed = 10 * time.Second
	for _, tc := range []struct {
		mode string
		open func(t *testing.T, workspace string) *parent
		stop func(p *parent)
	}{
		{"pipe", openPipe, func(p *parent) { _ = p.stdin.Close() }},
		{"browser", openBrowser, func(p *parent) { _ = p.cmd.Process.Signal(os.Interrupt) }},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.mode == "browser" {
				t.Skip("Windows cannot send another program Ctrl+C")
			}
			p := tc.open(t, legacyWorkspace(t))
			token := p.pageToken()
			var asking sync.WaitGroup
			defer asking.Wait()
			for i := range 8 {
				client := &http.Client{Jar: p.client.Jar, Timeout: pipeWait, Transport: &http.Transport{DisableKeepAlives: i%2 == 0}}
				asking.Go(func() {
					for n := 0; ; n++ {
						select {
						case <-p.exited:
							return
						default:
						}
						req := p.post("/settings/track/add", token, url.Values{"name": {fmt.Sprintf("Track %d %d", i, n)}})
						if i%4 > 1 {
							req.Method, req.Body, req.ContentLength = http.MethodGet, nil, 0
							req.URL.Path = p.base + "/today"
						}
						if res, err := client.Do(req); err == nil {
							_, _ = io.Copy(io.Discard, res.Body)
							res.Body.Close()
						} else {
							time.Sleep(time.Millisecond)
						}
					}
				})
			}
			time.Sleep(500 * time.Millisecond)
			asked := time.Now()
			tc.stop(p)
			if err := p.waitForExit(); err != nil {
				t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
			}
			if took := time.Since(asked); took > allowed {
				t.Errorf("stopping took %v, want under %v", took, allowed)
			} else {
				t.Logf("stopping took %v", took)
			}
		})
	}
}

func openPipe(t *testing.T, workspace string) *parent {
	t.Helper()
	p := startParent(t, t.TempDir(), "--dir", workspace)
	p.open()
	return p
}

func openBrowser(t *testing.T, workspace string) *parent {
	t.Helper()
	p := startChild(t, t.TempDir(), "--browser", "--no-open", "--dir", workspace)
	link, ok := strings.CutPrefix(<-p.lines, "Rolecall is at ")
	if !ok {
		t.Fatal("browser mode printed no link")
	}
	p.signIn(link)
	return p
}

func workspaceWithDueInterview(t *testing.T) (string, string) {
	t.Helper()
	workspace := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(workspace, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	ws, err := store.OpenWorkspace(workspace)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(10 * time.Minute).Format(store.NextStepDateTimeLayout)
	if _, err := ws.SaveApplicationEvent("SWE/fern", 0, 0, store.EventDetails{Kind: "interview", Title: "Synthetic interview", At: at}); err != nil {
		_ = ws.Close()
		t.Fatal(err)
	}
	if err := ws.Close(); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("interview_alert = \"15\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return workspace, home
}

// The Electron app's Go program sends reminders, also when --dir names the Workspace and config.toml
// does not.
func TestDesktopPipeRunsDueRemindersThroughTheSystemCommand(t *testing.T) {
	testenv.SkipOnWindows(t, "the stand-in is a Unix shell script; reminders_windows_test.go covers the Windows script")
	workspace, home := workspaceWithDueInterview(t)
	commands := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "args")
	command := "notify-send"
	if runtime.GOOS == "darwin" {
		command = "osascript"
	}
	// The arguments are several lines, so the file is moved into place once it is whole.
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$ROLECALL_NOTIFY_ARGS.tmp\" && mv \"$ROLECALL_NOTIFY_ARGS.tmp\" \"$ROLECALL_NOTIFY_ARGS\"\n"
	if err := os.WriteFile(filepath.Join(commands, command), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", commands+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ROLECALL_NOTIFY_ARGS", logPath)
	p := startParent(t, home, "--dir", workspace)
	p.open()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if data, err := os.ReadFile(logPath); err == nil && len(data) > 0 {
			if !strings.Contains(string(data), "Interview reminder. Open Rolecall for details.") {
				t.Fatalf("%s arguments = %q", command, data)
			}
			break
		}
		if time.Now().After(deadline) {
			status, reminderPage := p.get(p.origin + p.base + "/reminders")
			t.Fatalf("desktop-pipe did not call the system notification stand-in; reminders status %d page %q; stderr: %s", status, reminderPage, p.stderr.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Fatalf("desktop-pipe exit = %v; stderr: %s", err, p.stderr.String())
	}
}

// Opening a Document's history records an edit made outside Rolecall, so a GET writes too.
// Stopping while it waits for the lock still records the edit, however the app is run.
func TestStoppingFinishesAWriteAPageMakes(t *testing.T) {
	const application = "SWE/fern"
	for _, tc := range []struct {
		mode string
		open func(t *testing.T, workspace string) *parent
		stop func(p *parent)
	}{
		{"pipe", openPipe, func(p *parent) { _ = p.stdin.Close() }},
		{"browser", openBrowser, func(p *parent) { _ = p.cmd.Process.Signal(os.Interrupt) }},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if tc.mode == "browser" {
				testenv.SkipOnWindows(t, "Windows cannot send another program Ctrl+C")
			}
			workspace := legacyWorkspace(t)
			folder := filepath.Join(workspace, "jobs", filepath.FromSlash(application))
			ws, err := store.OpenWorkspace(workspace)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(ws.WriteDocument(folder, "resume.md", []byte("built")), ws.Close()); err != nil {
				t.Fatal(err)
			}
			// Edited while Rolecall is closed, so only opening the history records it.
			if err := os.WriteFile(filepath.Join(folder, "resume.md"), []byte("edited elsewhere"), 0o600); err != nil {
				t.Fatal(err)
			}
			p := tc.open(t, workspace)
			_, release := holdLock(t, workspace)
			sent := make(chan struct{})
			req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
				WroteRequest: func(httptrace.WroteRequestInfo) { close(sent) },
			}), http.MethodGet, p.origin+p.base+"/files/history?app="+url.QueryEscape(application)+"&name=resume.md", nil)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				if res, err := p.client.Do(req); err == nil {
					res.Body.Close()
				}
			}()
			<-sent
			p.awaitLock(workspace)
			if n := resumeVersions(t, workspace); n != 1 {
				t.Fatalf("%d versions before the write, want 1", n)
			}
			tc.stop(p)
			p.staysOpen()
			release()
			if err := p.waitForExit(); err != nil {
				t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
			}
			if n := resumeVersions(t, workspace); n != 2 {
				t.Errorf("%d versions after stopping, want 2: the edit is not in the history", n)
			}
		})
	}
}

// resumeVersions counts the saved versions of resume.md. It reads the database itself,
// because the Store would record the edit when asked.
func resumeVersions(t *testing.T, workspace string) (n int) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(workspace, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT count(*) FROM document_versions WHERE name='resume.md' AND pending=0").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The parent stops reading before the child asks for a reload, so that write breaks. The
// system signals a program that writes to a closed stdout, which must not end this one
// before it has finished opening the Workspace.
func TestDesktopPipeBrokenWriteEndsTheRunCleanly(t *testing.T) {
	home, workspace := t.TempDir(), legacyWorkspace(t)
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("workspace = \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startParent(t, home)
	p.open()
	token := p.pageToken()
	if err := os.WriteFile(configPath, fmt.Appendf(nil, "workspace = %q\n", workspace), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.stdout.Close(); err != nil {
		t.Fatal(err)
	}
	res, err := p.client.Do(p.post("/recovery/retry", token, nil))
	if err != nil {
		t.Fatalf("the child ended before it answered: %v", err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), "Reopen Rolecall") {
		t.Errorf("recovery: status %d, body %q, read error %v; want reload recovery instructions", res.StatusCode, body, err)
	}
	if err := p.waitForExit(); err != nil {
		t.Errorf("exit = %v, want 0 with stdin still open; stderr: %s", err, p.stderr.String())
	}
}

// One bad message ends the run with status 1, because what follows it cannot be trusted.
func TestDesktopPipeBadMessageEndsTheRun(t *testing.T) {
	p := startParent(t, t.TempDir(), "--dir", legacyWorkspace(t))
	p.open()
	p.send("not a message")
	if err := p.waitForExit(); err == nil || p.cmd.ProcessState.ExitCode() != 1 {
		t.Errorf("exit = %v, want status 1", err)
	}
	if !strings.Contains(p.stderr.String(), "desktop pipe") {
		t.Errorf("stderr = %q, want what went wrong", p.stderr.String())
	}
}

// Without a parent's pipe the link would reach a terminal or a file, so the command refuses.
func TestDesktopPipeNeedsAPipe(t *testing.T) {
	home := t.TempDir()
	output := filepath.Join(t.TempDir(), "out")
	file, err := os.Create(output)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cmd := exec.Command(buildNoGUIRolecall(t), "desktop-pipe")
	cmd.Env = append(withoutDisplay(os.Environ()), "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME=")
	cmd.Stdout = file
	if err := cmd.Run(); err == nil {
		t.Error("the command ran without a pipe")
	}
	if text, err := os.ReadFile(output); err != nil || len(text) != 0 {
		t.Errorf("the file holds %q (%v), want nothing", text, err)
	}
	help, _ := exec.Command(buildNoGUIRolecall(t), "--help").CombinedOutput()
	if strings.Contains(string(help), "desktop-pipe") {
		t.Error("--help names the hidden command")
	}
}

// The parent goes while the child is still starting and has written nothing, such as while
// it waits for a config file that never opens. The child ends rather than staying behind.
func TestDesktopPipeClosingEndsAStuckStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no named pipe file to stand for a config file that never opens")
	}
	home := t.TempDir()
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mkfifo", configPath).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v: %s", err, out)
	}
	p := startParent(t, home)
	p.next()
	p.send(`{"type":"start"}`)
	select {
	case line := <-p.lines:
		t.Fatalf("the child did not wait for config.toml: %q", line)
	case <-time.After(500 * time.Millisecond):
	}
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.waitForExit(); err != nil {
		t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
	}
}

// While starting waits for another program's lock, it has changed nothing, so the parent going
// ends it at once. It must not import the Workspace later, with no one there.
func TestDesktopPipeClosingEndsAStartThatWaitsForTheLock(t *testing.T) {
	workspace := legacyWorkspace(t)
	release := testenv.HoldUnopened(t, workspace)
	p := startParent(t, t.TempDir(), "--dir", workspace)
	p.next()
	p.send(`{"type":"start"}`)
	p.awaitLock(workspace) // nothing else in the child takes it before the Workspace is open
	p.endsWhileLocked(workspace, release)
}

// Once starting has begun to write, the parent going does not cut it short.
func TestDesktopPipeClosingFinishesStartingAWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot pause a program with a signal")
	}
	// A slow computer can miss the whole import, which is short, so it has more than one try.
	var p *parent
	var workspace, database string
	for range 5 {
		workspace = legacyWorkspace(t)
		database = filepath.Join(workspace, "rolecall.sqlite")
		if p = pausedInImport(t, workspace, database); p != nil {
			break
		}
	}
	if p == nil {
		t.Fatal("every import ended before it could be paused")
	}
	if err := p.stdin.Close(); err != nil {
		t.Fatal(err)
	}
	p.signal("CONT")
	if err := p.waitForExit(); err != nil {
		t.Errorf("exit = %v, want 0; stderr: %s", err, p.stderr.String())
	}
	if _, err := os.Stat(database); err != nil {
		t.Errorf("the import was cut short: %v", err)
	}
	if stages, _ := filepath.Glob(filepath.Join(workspace, ".rolecall-import-*")); len(stages) > 0 {
		t.Errorf("the import left %v behind", stages)
	}
}

// pausedInImport starts Rolecall on workspace and pauses it while it imports, or is nil when the
// import ended first.
func pausedInImport(t *testing.T, workspace, database string) *parent {
	t.Helper()
	home := t.TempDir()
	configPath := filepath.Join(home, ".config", "rolecall", "config.toml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf("workspace = %q\ntheme = \"dark\"\n", workspace)), 0o600); err != nil {
		t.Fatal(err)
	}
	p := startParent(t, home, "--dir", workspace)
	p.next()
	p.send(`{"type":"start"}`)
	// The import works in a folder of this name, so it has begun once there is one.
	for deadline := time.Now().Add(pipeWait); ; {
		if stages, _ := filepath.Glob(filepath.Join(workspace, ".rolecall-import-*")); len(stages) > 0 {
			break
		}
		if _, err := os.Stat(database); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			t.Fatal("the import never began")
		}
	}
	p.signal("STOP")
	if _, err := os.Stat(database); !errors.Is(err, os.ErrNotExist) {
		p.signal("CONT")
		return nil
	}
	return p
}

// The same with no config.toml, where starting finds a Workspace in the default folder, or the
// one that was the default before.
func TestDesktopPipeClosingEndsAFirstStartThatWaitsForTheLock(t *testing.T) {
	for _, folder := range []string{"rolecall", filepath.Join(".rolecall", "workspace")} {
		t.Run(folder, func(t *testing.T) {
			home := t.TempDir()
			workspace := filepath.Join(home, folder)
			if err := os.CopyFS(workspace, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
				t.Fatal(err)
			}
			release := testenv.HoldUnopened(t, workspace)
			p := startParent(t, home)
			p.next()
			p.send(`{"type":"start"}`)
			p.awaitLock(workspace)
			p.endsWhileLocked(workspace, release)
			if _, err := os.Stat(filepath.Join(home, ".config", "rolecall", "config.toml")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("config.toml was written, though the Workspace was not opened: %v", err)
			}
		})
	}
}

// endsWhileLocked closes the pipe while the child waits for the lock to import workspace. The
// child must end then, and the import must never happen.
func (p *parent) endsWhileLocked(workspace string, release func()) {
	p.t.Helper()
	if err := p.stdin.Close(); err != nil {
		p.t.Fatal(err)
	}
	select {
	case <-p.exited:
		if p.exitErr != nil {
			p.t.Errorf("exit = %v, want 0; stderr: %s", p.exitErr, p.stderr.String())
		}
	case <-time.After(3 * time.Second):
		p.t.Error("the child stayed behind, waiting for the lock")
	}
	release()
	_ = p.waitForExit()
	if _, err := os.Stat(filepath.Join(workspace, "rolecall.sqlite")); !errors.Is(err, os.ErrNotExist) {
		p.t.Errorf("the Workspace was imported after the parent went: %v", err)
	}
}
