// Package pipe joins the Desktop app to the program that started it and shows its window
// (ADR-0025). It carries the version, the sign-in link and the native actions, one JSON
// message to a line. The contract is docs/reference/desktop-pipe.md.
package pipe

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	typeHello   = "hello"
	typeStart   = "start"
	typeReady   = "ready"
	typeRequest = "request"
	typeReply   = "reply"

	actionReload = "reload"

	// replyTimeout bounds the wait for an action no person answers, so a parent that stops
	// replying cannot hold a page, or the end of the run, for ever.
	replyTimeout = 10 * time.Second

	initialLineBytes = 4 << 10
	maxLineBytes     = 1 << 20
)

var (
	// ErrClosed reports that the parent closed the pipe, which is how it ends the run.
	ErrClosed = errors.New("the desktop pipe is closed")
	// ErrUnsupported reports a native action the pipe does not carry yet.
	ErrUnsupported = errors.New("this window cannot do that yet")
)

// outgoing is a message to the parent. Each type uses the fields the contract gives it.
type outgoing struct {
	Type    string `json:"type"`
	Version string `json:"version,omitempty"`
	URL     string `json:"url,omitempty"`
	ID      uint64 `json:"id,omitempty"`
	Action  string `json:"action,omitempty"`
}

// incoming is a message from the parent.
type incoming struct {
	Type  string `json:"type"`
	ID    uint64 `json:"id"`
	Error string `json:"error"`
}

// Pipe is the Desktop app's end. It is the screens.Host of a window the parent shows.
type Pipe struct {
	out     chan []byte
	started chan struct{}
	done    chan struct{}

	mu      sync.Mutex
	begun   bool // the parent sent start
	closed  bool
	err     error
	lastID  uint64
	waiting map[uint64]chan incoming
}

// New starts reading messages from in. It writes messages to out.
func New(in io.Reader, out io.Writer) *Pipe {
	p := &Pipe{
		out:     make(chan []byte),
		started: make(chan struct{}),
		done:    make(chan struct{}),
		waiting: map[uint64]chan incoming{},
	}
	go p.read(in)
	go p.write(out)
	return p
}

// Handshake sends the version, which is always the first message, and waits for the parent
// to accept it. A parent of another version closes the pipe, and Handshake returns
// ErrClosed. Nothing may open a Workspace before Handshake returns nil.
func (p *Pipe) Handshake(version string) error {
	if err := p.send(context.Background(), outgoing{Type: typeHello, Version: version}); err != nil {
		return err
	}
	select {
	case <-p.started:
		return nil
	case <-p.done:
		return p.closedError()
	}
}

// Ready sends the single-use sign-in link.
func (p *Pipe) Ready(url string) error {
	return p.send(context.Background(), outgoing{Type: typeReady, URL: url})
}

// Done is closed when the pipe is, by either end.
func (p *Pipe) Done() <-chan struct{} { return p.done }

// Err is why the pipe closed: nil while it is open, and nil when the parent closed it.
func (p *Pipe) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *Pipe) closedError() error {
	if err := p.Err(); err != nil {
		return err
	}
	return ErrClosed
}

// close ends the pipe. A nil err is the parent going away.
func (p *Pipe) close(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed, p.err = true, err
	close(p.done)
}

func (p *Pipe) read(in io.Reader) {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, initialLineBytes), maxLineBytes)
	for lines.Scan() {
		if err := p.receive(lines.Bytes()); err != nil {
			p.close(fmt.Errorf("desktop pipe: %w", err))
			return
		}
	}
	if errors.Is(lines.Err(), bufio.ErrTooLong) {
		p.close(fmt.Errorf("desktop pipe: a message is over %d bytes", maxLineBytes))
		return
	}
	p.close(nil) // any other read error is a broken pipe: the parent has gone
}

// receive takes one message. The two programs are always the same version, so a message it
// does not know is a fault, not a newer parent. An error never repeats the message.
func (p *Pipe) receive(line []byte) error {
	var m incoming
	if json.Unmarshal(line, &m) != nil {
		return errors.New("the parent sent a line that is not a message")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch m.Type {
	case typeStart:
		if p.begun {
			return errors.New("the parent sent start twice")
		}
		p.begun = true
		close(p.started)
	case typeReply:
		// A reply nobody waits for came after its request was given up.
		if reply, ok := p.waiting[m.ID]; ok {
			delete(p.waiting, m.ID)
			reply <- m
		}
	default:
		return errors.New("the parent sent a message of an unknown type")
	}
	return nil
}

// write is the only writer, so messages never mix, and a parent that stops reading holds up
// this goroutine and not a page.
func (p *Pipe) write(out io.Writer) {
	for {
		select {
		case line := <-p.out:
			if _, err := out.Write(line); err != nil {
				p.close(nil) // the parent has gone
				return
			}
		case <-p.done:
			return
		}
	}
}

func (p *Pipe) send(ctx context.Context, m outgoing) error {
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	select {
	case p.out <- append(line, '\n'):
		return nil
	case <-p.done:
		return p.closedError()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// request asks the parent for an action and waits for its reply, until ctx ends or the pipe
// closes.
func (p *Pipe) request(ctx context.Context, action string) error {
	reply := make(chan incoming, 1)
	p.mu.Lock()
	p.lastID++
	id := p.lastID
	p.waiting[id] = reply
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.waiting, id)
		p.mu.Unlock()
	}()
	if err := p.send(ctx, outgoing{Type: typeRequest, ID: id, Action: action}); err != nil {
		return fmt.Errorf("%s: %w", action, err)
	}
	select {
	case m := <-reply:
		if m.Error != "" {
			return fmt.Errorf("%s: %s", action, m.Error)
		}
		return nil
	case <-p.done:
		return fmt.Errorf("%s: %w", action, p.closedError())
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", action, ctx.Err())
	}
}

// Reload asks the parent to reload its window.
func (p *Pipe) Reload() error {
	ctx, cancel := context.WithTimeout(context.Background(), replyTimeout)
	defer cancel()
	return p.request(ctx, actionReload)
}

// PickFolder returns ErrUnsupported until the pipe carries pick_folder (#507).
func (p *Pipe) PickFolder(context.Context, string, string) (string, bool, error) {
	return "", false, ErrUnsupported
}

// OpenExternal returns ErrUnsupported until the pipe carries open_external (#507).
func (p *Pipe) OpenExternal(string) error { return ErrUnsupported }

// Reveal returns ErrUnsupported until the pipe carries reveal (#529).
func (p *Pipe) Reveal(...string) error { return ErrUnsupported }

// SetAppearance returns ErrUnsupported until the pipe carries set_appearance (#529).
func (p *Pipe) SetAppearance(string) error { return ErrUnsupported }
