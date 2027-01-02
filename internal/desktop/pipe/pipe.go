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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	typeHello   = "hello"
	typeStart   = "start"
	typeReady   = "ready"
	typeRequest = "request"
	typeCancel  = "cancel"
	typeReply   = "reply"

	actionReload        = "reload"
	actionConfirmEditor = "confirm_editor"
	actionPickFolder    = "pick_folder"
	actionOpenExternal  = "open_external"
	actionAppearance    = "set_appearance"

	// replyTimeout bounds the wait for an action no person answers, so a parent that stops
	// replying cannot hold a page, or the end of the run, for ever.
	replyTimeout = 10 * time.Second

	initialLineBytes = 4 << 10
	maxLineBytes     = 1 << 20
)

var (
	// ErrClosed reports that the parent closed the pipe, which is how it ends the run.
	ErrClosed = errors.New("the desktop pipe is closed")
)

// outgoing is a message to the parent. Each type uses the fields the contract gives it.
type outgoing struct {
	Type      string `json:"type"`
	Version   string `json:"version,omitempty"`
	URL       string `json:"url,omitempty"`
	ID        uint64 `json:"id,omitempty"`
	Action    string `json:"action,omitempty"`
	Command   string `json:"command,omitempty"`
	Title     string `json:"title,omitempty"`
	Initial   string `json:"initial,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

// reply is the result of one native action.
type reply struct {
	approved bool
	path     string
	err      string
}

type pending struct {
	action string
	result chan reply
}

// Pipe is the Desktop app's end. It is the screens.Host of a window the parent shows.
type Pipe struct {
	out     chan []byte
	started chan struct{}
	done    chan struct{}

	mu           sync.Mutex
	begun        bool // the parent sent start
	closed       bool
	err          error
	lastID       uint64
	waiting      map[uint64]pending
	windowURL    func() string
	reloadMu     sync.Mutex
	replyTimeout time.Duration
}

// New starts reading messages from in. It writes messages to out.
func New(in io.Reader, out io.Writer) *Pipe {
	p := &Pipe{
		out:          make(chan []byte),
		started:      make(chan struct{}),
		done:         make(chan struct{}),
		waiting:      map[uint64]pending{},
		replyTimeout: replyTimeout,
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
func (p *Pipe) Ready(windowURL func() string) error {
	p.mu.Lock()
	p.windowURL = windowURL
	p.mu.Unlock()
	return p.send(context.Background(), outgoing{Type: typeReady, URL: windowURL()})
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
	var fields map[string]json.RawMessage
	var kind string
	if !utf8.Valid(line) || json.Unmarshal(line, &fields) != nil || json.Unmarshal(fields["type"], &kind) != nil {
		return errors.New("the parent sent a line that is not a message")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch kind {
	case typeStart:
		if len(fields) != 1 || p.begun {
			return errors.New("the parent sent an invalid start message")
		}
		p.begun = true
		close(p.started)
	case typeReply:
		return p.receiveReply(fields)
	default:
		return errors.New("the parent sent a message of an unknown type")
	}
	return nil
}

// receiveReply runs with mu held. Replies can race cancellation or a timeout.
func (p *Pipe) receiveReply(fields map[string]json.RawMessage) error {
	badReply := errors.New("the parent sent an invalid reply")
	var id uint64
	if json.Unmarshal(fields["id"], &id) != nil || id == 0 || len(fields) > 3 {
		return badReply
	}
	var result reply
	for key, value := range fields {
		switch key {
		case "type", "id":
		case "error":
			if json.Unmarshal(value, &result.err) != nil || !textValue(result.err) {
				return badReply
			}
		case "approved":
			if string(value) != "true" {
				return badReply
			}
			result.approved = true
		case "path":
			if json.Unmarshal(value, &result.path) != nil || !folderPath(result.path) {
				return badReply
			}
		default:
			return badReply
		}
	}
	if waiting, ok := p.waiting[id]; ok {
		if (result.approved && waiting.action != actionConfirmEditor) || (result.path != "" && waiting.action != actionPickFolder) {
			return badReply
		}
		delete(p.waiting, id)
		waiting.result <- result
	}
	return nil
}

func textValue(value string) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func folderPath(value string) bool { return textValue(value) && filepath.IsAbs(value) }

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
	if len(line) >= maxLineBytes {
		return errors.New("the desktop pipe message is too large")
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
func (p *Pipe) request(ctx context.Context, m outgoing) (reply, error) {
	a, err := p.ask(ctx, m)
	if err != nil {
		return reply{}, err
	}
	defer a.forget()
	return a.wait(ctx)
}

// An asked action has been sent to the parent, which has not replied yet.
type asked struct {
	pipe   *Pipe
	id     uint64
	action string
	result chan reply
}

// ask sends the request. Unless it fails, the caller must forget the action in the end.
func (p *Pipe) ask(ctx context.Context, m outgoing) (*asked, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a := &asked{pipe: p, action: m.Action, result: make(chan reply, 1)}
	p.mu.Lock()
	p.lastID++
	a.id = p.lastID
	p.waiting[a.id] = pending{action: a.action, result: a.result}
	p.mu.Unlock()
	m.Type, m.ID = typeRequest, a.id
	if err := p.send(ctx, m); err != nil {
		a.forget()
		return nil, fmt.Errorf("%s: %w", a.action, err)
	}
	return a, nil
}

// forget makes the pipe ignore a reply that comes later.
func (a *asked) forget() {
	a.pipe.mu.Lock()
	defer a.pipe.mu.Unlock()
	delete(a.pipe.waiting, a.id)
}

// wait returns the reply, or an error once ctx ends or the pipe closes.
func (a *asked) wait(ctx context.Context) (reply, error) {
	select {
	case r := <-a.result:
		if r.err != "" {
			return reply{}, fmt.Errorf("%s: %s", a.action, r.err)
		}
		return r, nil
	case <-a.pipe.done:
		return reply{}, fmt.Errorf("%s: %w", a.action, a.pipe.closedError())
	case <-ctx.Done():
		return reply{}, fmt.Errorf("%s: %w", a.action, ctx.Err())
	}
}

func (p *Pipe) shortRequest(m outgoing) error {
	ctx, cancel := context.WithTimeout(context.Background(), p.replyTimeout)
	defer cancel()
	_, err := p.request(ctx, m)
	return err
}

// Reload gives the parent a fresh single-use sign-in link for the current server.
func (p *Pipe) Reload() error { return p.ReloadForRequest("") }

// ReloadForRequest associates the reload with the HTTP request that changed the Workspace.
func (p *Pipe) ReloadForRequest(requestID string) error {
	// Mint and enqueue links in the same order. A fresh token replaces the last one.
	p.reloadMu.Lock()
	defer p.reloadMu.Unlock()
	p.mu.Lock()
	windowURL := p.windowURL
	p.mu.Unlock()
	if windowURL == nil {
		return errors.New("the desktop server is not ready")
	}
	return p.shortRequest(outgoing{Action: actionReload, URL: windowURL(), RequestID: requestID})
}

// ConfirmEditor waits for the Owner. A reply without explicit approval cancels. When ctx ends, it
// asks the parent to close the question and returns once the parent replies that it has, so the
// caller knows that nothing is left on the screen. An approval that comes then is ignored. That
// second wait ends at once if the pipe closes, and after replyTimeout if the parent never answers.
func (p *Pipe) ConfirmEditor(ctx context.Context, command, requestID string) (bool, error) {
	question, err := p.ask(ctx, outgoing{Action: actionConfirmEditor, Command: command, RequestID: requestID})
	if err != nil {
		return false, err
	}
	defer question.forget()
	r, err := question.wait(ctx)
	if ctx.Err() == nil {
		return r.approved, err
	}
	if err != nil {
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.replyTimeout)
		defer cancel()
		if p.send(closing, outgoing{Type: typeCancel, ID: question.id}) == nil {
			_, _ = question.wait(closing)
		}
	}
	return false, fmt.Errorf("%s: %w", actionConfirmEditor, ctx.Err())
}

// PickFolder waits for the Owner, or until the page or pipe closes.
func (p *Pipe) PickFolder(ctx context.Context, title, initial string) (string, bool, error) {
	return p.PickFolderForRequest(ctx, title, initial, "")
}

// PickFolderForRequest associates the dialog with the HTTP request waiting for it.
func (p *Pipe) PickFolderForRequest(ctx context.Context, title, initial, requestID string) (string, bool, error) {
	if !textValue(title) || (initial != "" && !folderPath(initial)) {
		return "", false, errors.New("invalid folder picker options")
	}
	r, err := p.request(ctx, outgoing{Action: actionPickFolder, Title: title, Initial: initial, RequestID: requestID})
	return r.path, r.path != "", err
}

// OpenExternal asks the parent to open an HTTPS link in the usual browser.
func (p *Pipe) OpenExternal(rawURL string) error {
	target, err := url.Parse(rawURL)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil ||
		!textValue(rawURL) || strings.ContainsAny(rawURL, "\\ \t\r\n") {
		return errors.New("only HTTPS links without credentials can be opened")
	}
	if port := target.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return errors.New("invalid HTTPS link port")
		}
	}
	return p.shortRequest(outgoing{Action: actionOpenExternal, URL: rawURL})
}

// SetAppearance updates the parent's window appearance.
func (p *Pipe) SetAppearance(mode string) error {
	if mode != "system" && mode != "light" && mode != "dark" {
		return errors.New("invalid appearance mode")
	}
	return p.shortRequest(outgoing{Action: actionAppearance, Mode: mode})
}

func validateRevealPaths(paths []string) error {
	if len(paths) == 0 {
		return errors.New("no paths to reveal")
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) || path == "" || strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return errors.New("invalid reveal path")
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("reveal path is not a file")
		}
	}
	return nil
}
