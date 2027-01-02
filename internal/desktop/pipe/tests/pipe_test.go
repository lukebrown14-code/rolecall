package pipe_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/pipe"
)

// peer is the parent's end of a Pipe in this process.
type peer struct {
	t    *testing.T
	pipe *pipe.Pipe
	send *io.PipeWriter
	out  *io.PipeReader
	read *bufio.Reader
}

func connect(t *testing.T) *peer {
	t.Helper()
	in, send := io.Pipe()
	read, out := io.Pipe()
	t.Cleanup(func() { _ = send.Close(); _ = read.Close() })
	return &peer{t: t, pipe: pipe.New(in, out), send: send, out: read, read: bufio.NewReader(read)}
}

func (p *peer) says(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.send, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

func (p *peer) hears(want string) {
	p.t.Helper()
	late := time.AfterFunc(5*time.Second, func() { _ = p.out.CloseWithError(errors.New("no message came")) })
	got, err := p.read.ReadString('\n')
	late.Stop()
	var gotMessage, wantMessage map[string]any
	if err != nil || json.Unmarshal([]byte(got), &gotMessage) != nil ||
		json.Unmarshal([]byte(want), &wantMessage) != nil || !reflect.DeepEqual(gotMessage, wantMessage) {
		p.t.Fatalf("message = %q, %v; want %q", got, err, want)
	}
}

func result(t *testing.T, from chan error) error {
	t.Helper()
	select {
	case err := <-from:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
		return nil
	}
}

const externalURL = "https://example.test/job?source=rolecall#apply"

func (p *peer) openExternal() chan error {
	done := make(chan error, 1)
	go func() { done <- p.pipe.OpenExternal(externalURL) }()
	return done
}

func TestOpenExternalMatchesTheReplyToItsRequest(t *testing.T) {
	p := connect(t)
	first := p.openExternal()
	p.hears(`{"type":"request","id":1,"action":"open_external","url":"https://example.test/job?source=rolecall#apply"}`)
	second := p.openExternal()
	p.hears(`{"type":"request","id":2,"action":"open_external","url":"https://example.test/job?source=rolecall#apply"}`)
	p.says(`{"type":"reply","id":9}`) // answers nothing, and harms nothing
	p.says(`{"type":"reply","id":2,"error":"there is no window"}`)
	if err := result(t, second); err == nil || !strings.Contains(err.Error(), "there is no window") {
		t.Errorf("second open_external = %v, want the parent's error", err)
	}
	p.says(`{"type":"reply","id":1}`)
	if err := result(t, first); err != nil {
		t.Errorf("first open_external = %v, want nil", err)
	}
}

func TestClosingThePipeEndsAWaitingAction(t *testing.T) {
	p := connect(t)
	waiting := p.openExternal()
	p.hears(`{"type":"request","id":1,"action":"open_external","url":"https://example.test/job?source=rolecall#apply"}`)
	_ = p.send.Close()
	if err := result(t, waiting); !errors.Is(err, pipe.ErrClosed) {
		t.Errorf("open_external = %v, want ErrClosed", err)
	}
	if err := p.pipe.OpenExternal(externalURL); !errors.Is(err, pipe.ErrClosed) {
		t.Errorf("open_external after closing = %v, want ErrClosed", err)
	}
	if err := p.pipe.Err(); err != nil {
		t.Errorf("Err = %v; the parent closing the pipe is not a fault", err)
	}
}

// Nobody reads, so the request is still being written when the parent's end breaks.
func TestABrokenWriteEndsTheWaitingAction(t *testing.T) {
	p := connect(t)
	waiting := p.openExternal()
	if _, err := p.out.Read(make([]byte, 1)); err != nil { // the write has begun
		t.Fatal(err)
	}
	_ = p.out.Close()
	if err := result(t, waiting); !errors.Is(err, pipe.ErrClosed) {
		t.Errorf("open_external = %v, want ErrClosed", err)
	}
	select {
	case <-p.pipe.Done():
	case <-time.After(5 * time.Second):
		t.Error("the pipe stayed open")
	}
	if err := p.pipe.Err(); err != nil {
		t.Errorf("Err = %v; the parent going away is not a fault", err)
	}
}

func TestAFaultyMessageClosesThePipe(t *testing.T) {
	for name, line := range map[string]string{
		"not JSON":     "SECRET",
		"unknown type": `{"type":"SECRET"}`,
		"second start": "{\"type\":\"start\"}\n{\"type\":\"start\"}",
		"too long":     strings.Repeat("SECRET", 1<<18),
	} {
		t.Run(name, func(t *testing.T) {
			p := connect(t)
			go func() { _, _ = io.WriteString(p.send, line+"\n") }()
			select {
			case <-p.pipe.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("the pipe stayed open")
			}
			if err := p.pipe.Err(); err == nil || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("Err = %v; want a fault that does not repeat the message", err)
			}
		})
	}
}

type choice struct {
	path string
	ok   bool
	err  error
}

func (p *peer) pick(ctx context.Context, title, initial string) chan choice {
	done := make(chan choice, 1)
	go func() {
		path, ok, err := p.pipe.PickFolder(ctx, title, initial)
		done <- choice{path, ok, err}
	}()
	return done
}

func (p *peer) chosen(done chan choice) choice {
	p.t.Helper()
	select {
	case got := <-done:
		return got
	case <-time.After(5 * time.Second):
		p.t.Fatal("no picker result")
		return choice{}
	}
}

func TestFolderPickerReturnsExactPathOrCancellation(t *testing.T) {
	p := connect(t)
	path := filepath.Join(t.TempDir(), "space café")
	if filepath.Separator == '/' {
		path += " \"quoted\"\n"
	}
	chosen := p.pick(t.Context(), "Choose Workspace", path)
	line, _ := json.Marshal(map[string]any{"type": "request", "id": 1, "action": "pick_folder", "title": "Choose Workspace", "initial": path})
	p.hears(string(line))
	line, _ = json.Marshal(map[string]any{"type": "reply", "id": 1, "path": path})
	p.says(string(line))
	if got := p.chosen(chosen); got != (choice{path, true, nil}) {
		t.Errorf("choice = %+v, want exact path %q", got, path)
	}

	canceled := p.pick(t.Context(), "Choose again", "")
	p.hears(`{"type":"request","id":2,"action":"pick_folder","title":"Choose again"}`)
	p.says(`{"type":"reply","id":2}`)
	if got := p.chosen(canceled); got != (choice{}) {
		t.Errorf("cancelled choice = %+v, want no path or error", got)
	}
}

func TestClosingThePageOrPipeEndsThePicker(t *testing.T) {
	p := connect(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	picking := p.pick(ctx, "Choose Workspace", "")
	p.hears(`{"type":"request","id":1,"action":"pick_folder","title":"Choose Workspace"}`)
	cancel()
	if got := p.chosen(picking); got.ok || !errors.Is(got.err, context.Canceled) {
		t.Errorf("choice = %+v, want context.Canceled", got)
	}
	p.says(`{"type":"reply","id":1}`) // A late dialog result can race cancellation.

	picking = p.pick(t.Context(), "Choose Workspace", "")
	p.hears(`{"type":"request","id":2,"action":"pick_folder","title":"Choose Workspace"}`)
	_ = p.send.Close()
	if got := p.chosen(picking); got.ok || !errors.Is(got.err, pipe.ErrClosed) {
		t.Errorf("choice = %+v, want ErrClosed", got)
	}
}

func TestMalformedPickerReplyFailsThePipe(t *testing.T) {
	for _, fields := range []string{`"path":null`, `"path":23`, `"path":"relative/path"`,
		`"path":"\u0000"`, `"error":null`, `"unexpected":"value"`, `"approved":true`} {
		t.Run(fields, func(t *testing.T) {
			p := connect(t)
			picking := p.pick(t.Context(), "Choose Workspace", "")
			p.hears(`{"type":"request","id":1,"action":"pick_folder","title":"Choose Workspace"}`)
			p.says(`{"type":"reply","id":1,` + fields + `}`)
			if got := p.chosen(picking); got.ok || got.err == nil || p.pipe.Err() == nil {
				t.Errorf("choice = %+v, pipe error = %v, want a protocol fault", got, p.pipe.Err())
			}
		})
	}
}

func TestThePipeRefusesInvalidNativeActionValues(t *testing.T) {
	p := connect(t)
	for _, raw := range []string{"https:example.test", "https:///example.test", "https://:443",
		"https://user@localhost", "https://user:password@localhost", "https://example.test:65536",
		"http://example.test", "file:///a", "javascript:alert(1)", "data:text/plain,no", "custom:open"} {
		if err := p.pipe.OpenExternal(raw); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("OpenExternal(%q) = %v, want immediate refusal", raw, err)
		}
	}
	if _, ok, err := p.pipe.PickFolder(t.Context(), "Choose a folder", "relative"); ok || err == nil {
		t.Errorf("relative initial folder: ok = %v, err = %v, want refusal", ok, err)
	}
}

func TestSetAppearanceSendsTheChosenMode(t *testing.T) {
	p := connect(t)
	done := make(chan error, 1)
	go func() { done <- p.pipe.SetAppearance("dark") }()
	p.hears(`{"type":"request","id":1,"action":"set_appearance","mode":"dark"}`)
	p.says(`{"type":"reply","id":1}`)
	if err := result(t, done); err != nil {
		t.Fatalf("SetAppearance: %v", err)
	}
	for _, mode := range []string{"", "Dark", "blue"} {
		if err := p.pipe.SetAppearance(mode); err == nil {
			t.Errorf("SetAppearance(%q) succeeded, want refusal", mode)
		}
	}
}

func TestEditorRequiresExplicitNativeYes(t *testing.T) {
	// The longest allowed command must arrive whole, including both quotes.
	command := "code " + strings.Repeat("x", 591) + " END"
	if err := config.CheckEditor(command); err != nil {
		t.Fatal(err)
	}
	for _, answer := range []string{"", `,"approved":true`} {
		p := connect(t)
		done := make(chan bool, 1)
		go func() {
			approved, err := p.pipe.ConfirmEditor(context.Background(), config.EditorPrompt(command), "42")
			done <- approved && err == nil
		}()
		p.hears(`{"type":"request","id":1,"action":"confirm_editor","request_id":"42","command":"\"` + command + `\""}`)
		p.says(`{"type":"reply","id":1` + answer + `}`)
		if <-done != (answer != "") {
			t.Fatal("incorrect approval", answer)
		}
	}
}

func TestEditorRejectsMalformedApproval(t *testing.T) {
	p := connect(t)
	done := make(chan error, 1)
	go func() { _, err := p.pipe.ConfirmEditor(t.Context(), "code", ""); done <- err }()
	p.hears(`{"type":"request","id":1,"action":"confirm_editor","command":"code"}`)
	p.says(`{"type":"reply","id":1,"approved":"yes"}`)
	if result(t, done) == nil || p.pipe.Err() == nil {
		t.Fatal("accepted malformed approval")
	}
}

type editorAnswer struct {
	approved bool
	err      error
}

func (p *peer) askEditor(ctx context.Context) chan editorAnswer {
	p.t.Helper()
	done := make(chan editorAnswer, 1)
	go func() {
		approved, err := p.pipe.ConfirmEditor(ctx, "code", "")
		done <- editorAnswer{approved, err}
	}()
	p.hears(`{"type":"request","id":1,"action":"confirm_editor","command":"code"}`)
	return done
}

// The page that asked has gone. The question is closed, and until the parent says that it has,
// the caller waits. What the Owner pressed in the meantime approves nothing.
func TestAnAbandonedEditorQuestionIsClosedFirst(t *testing.T) {
	for _, answer := range []string{"", `,"approved":true`} {
		p := connect(t)
		ctx, abandon := context.WithCancel(t.Context())
		done := p.askEditor(ctx)
		abandon()
		p.hears(`{"type":"cancel","id":1}`)
		select {
		case got := <-done:
			t.Fatalf("answered %+v with the question still open", got)
		case <-time.After(50 * time.Millisecond):
		}
		p.says(`{"type":"reply","id":1` + answer + `}`)
		select {
		case got := <-done:
			if got.approved || !errors.Is(got.err, context.Canceled) {
				t.Errorf("reply %q: %+v, want cancelled", answer, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting after the question closed")
		}
		if err := p.pipe.Err(); err != nil {
			t.Errorf("the pipe failed: %v", err)
		}
	}
}

func TestClosingThePipeEndsTheWaitForAnAbandonedQuestion(t *testing.T) {
	p := connect(t)
	ctx, abandon := context.WithCancel(t.Context())
	done := p.askEditor(ctx)
	abandon()
	p.hears(`{"type":"cancel","id":1}`)
	_ = p.send.Close()
	select {
	case got := <-done:
		if got.approved || got.err == nil {
			t.Errorf("answer = %+v, want an error", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end with the pipe")
	}
}
