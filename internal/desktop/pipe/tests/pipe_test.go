package pipe_test

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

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
	if got, err := p.read.ReadString('\n'); err != nil || got != want+"\n" {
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

func (p *peer) reload() chan error {
	done := make(chan error, 1)
	go func() { done <- p.pipe.Reload() }()
	return done
}

func TestReloadMatchesTheReplyToItsRequest(t *testing.T) {
	p := connect(t)
	first := p.reload()
	p.hears(`{"type":"request","id":1,"action":"reload"}`)
	second := p.reload()
	p.hears(`{"type":"request","id":2,"action":"reload"}`)
	p.says(`{"type":"reply","id":9}`) // answers nothing, and harms nothing
	p.says(`{"type":"reply","id":2,"error":"there is no window"}`)
	if err := result(t, second); err == nil || !strings.Contains(err.Error(), "there is no window") {
		t.Errorf("second reload = %v, want the parent's error", err)
	}
	p.says(`{"type":"reply","id":1}`)
	if err := result(t, first); err != nil {
		t.Errorf("first reload = %v, want nil", err)
	}
}

func TestClosingThePipeEndsAWaitingAction(t *testing.T) {
	p := connect(t)
	waiting := p.reload()
	p.hears(`{"type":"request","id":1,"action":"reload"}`)
	_ = p.send.Close()
	if err := result(t, waiting); !errors.Is(err, pipe.ErrClosed) {
		t.Errorf("reload = %v, want ErrClosed", err)
	}
	if err := p.pipe.Reload(); !errors.Is(err, pipe.ErrClosed) {
		t.Errorf("reload after closing = %v, want ErrClosed", err)
	}
	if err := p.pipe.Err(); err != nil {
		t.Errorf("Err = %v; the parent closing the pipe is not a fault", err)
	}
}

// Nobody reads, so the request is still being written when the parent's end breaks.
func TestABrokenWriteEndsTheWaitingAction(t *testing.T) {
	p := connect(t)
	waiting := p.reload()
	if _, err := p.out.Read(make([]byte, 1)); err != nil { // the write has begun
		t.Fatal(err)
	}
	_ = p.out.Close()
	if err := result(t, waiting); !errors.Is(err, pipe.ErrClosed) {
		t.Errorf("reload = %v, want ErrClosed", err)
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
