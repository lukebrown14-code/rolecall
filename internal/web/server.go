// Package web is the Desktop app: server-rendered pages behind one http.Handler, served
// on this machine only (ADR-0012). It reads and writes the Workspace through
// internal/store, never directly.
package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// loopback is the only address the Desktop app binds, with a port the system picks.
const loopback = "127.0.0.1:0"

// Limits on one connection, so a stuck or hostile client cannot hold the server. A
// handler that needs longer sets its own deadline with http.ResponseController.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 60 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 3 * time.Second
)

// Server is one run of the Desktop app. Its port, path, token and session last for that run.
type Server struct {
	app      *app
	listener net.Listener
	gate     *gate
	handler  http.Handler
	hub      *hub
	watcher  *watch.Watcher
	handoffs *handoffs
	close    sync.Once
}

// Option tunes a Server before it serves. Production uses the defaults; tests use it to
// shorten the watcher window and the keep-alive interval.
type Option func(*config)

type config struct {
	watchWindow  time.Duration
	keepAlive    time.Duration
	followUpDays int
	now          func() time.Time
	setup        doctor.Setup
	lookup       doctor.LookupPath
	machine      *Machine
	external     *External
}

// WithWatchWindow sets how long a burst of file events is grouped before it becomes one
// batch.
func WithWatchWindow(d time.Duration) Option { return func(c *config) { c.watchWindow = d } }

// WithKeepAlive sets how often an idle /events stream is kept open with a comment.
func WithKeepAlive(d time.Duration) Option { return func(c *config) { c.keepAlive = d } }

// WithFollowUpDays sets the Owner's Follow-up period, which Stats counts Responses
// against (config.toml's follow_up_days). Zero keeps reporting's own default.
func WithFollowUpDays(days int) Option { return func(c *config) { c.followUpDays = days } }

// WithClock fixes the clock a page is drawn for, in the Owner's time zone. Tests use it;
// production leaves it nil for time.Now.
func WithClock(now func() time.Time) Option { return func(c *config) { c.now = now } }

// WithSetup gives the first-run summary what internal/doctor checks: the Workspace's
// Plugin, Harness and Editor settings, and how a command is resolved on PATH. Production
// passes config.toml's values and a nil lookup (the real PATH); a test passes its own.
func WithSetup(setup doctor.Setup, lookup doctor.LookupPath) Option {
	return func(c *config) { c.setup, c.lookup = setup, lookup }
}

// WithMachine names this computer's config.toml and how to read it, so Settings can show
// and change it and the running server picks up follow_up_days as it stands now, without a
// restart. serve passes config.Path(home); tests pass their own config dir.
func WithMachine(m Machine) Option { return func(c *config) { c.machine = &m } }

// Listen binds a random port on 127.0.0.1 for the Workspace, starts one watcher for live
// refresh, and serves it. Serve starts answering.
func Listen(workspace *store.Store, options ...Option) (*Server, error) {
	listener, err := net.Listen("tcp4", loopback)
	if err != nil {
		return nil, fmt.Errorf("listen on 127.0.0.1: %w", err)
	}
	cfg := config{watchWindow: watchWindow, keepAlive: keepAliveInterval}
	for _, option := range options {
		option(&cfg)
	}
	g := newGate(listener.Addr().String())
	jobs := filepath.Join(workspace.Root(), "jobs")
	// Live refresh is best-effort: if the watcher cannot start, pages still load and
	// Rescan still reloads them. One watcher feeds every page through the hub.
	watcher, _ := watch.Start(jobs, cfg.watchWindow)
	a := &app{workspace: workspace, base: g.base, postToken: g.postToken, hub: newHub(watcher, workspace), keepAlive: cfg.keepAlive,
		followUpDays: cfg.followUpDays, now: cfg.now, machine: cfg.machine, setup: cfg.setup, lookup: cfg.lookup, external: cfg.external}
	if err := workspace.WatchCommits(a.hub.done, cfg.watchWindow, func() { a.hub.broadcast(fullRefresh) }); err != nil {
		a.hub.stop()
		watcher.Close()
		_ = listener.Close()
		return nil, fmt.Errorf("watch Workspace commits: %w", err)
	}
	a.handoffs = newHandoffs(os.Getenv("ROLECALL_HANDOFF_ADAPTER"))
	a.undoLog = newUndoHolder(a.path)
	a.session = core.NewSession(workspace, cfg.now)
	return &Server{app: a, listener: listener, gate: g, handler: g.protect(a.routes()), hub: a.hub, watcher: watcher, handoffs: a.handoffs}, nil
}

// Close ends live refresh, so the watcher stops and every open /events stream returns, and
// removes the page BrowserFile wrote. Serve
// calls it when the run ends. It is safe to call more than once.
func (s *Server) Close() {
	s.close.Do(func() {
		s.gate.dropBrowserLink()
		s.handoffs.cancel()
		s.hub.stop()
		s.watcher.Close()
	})
}

// Handler is the whole Desktop app, with every check in security.go in front of it.
func (s *Server) Handler() http.Handler { return s.handler }

// URL is the link to print. It works until the server stops, so it is a secret: anyone
// on this machine who has it can open the Workspace.
func (s *Server) URL() string { return s.gate.link(s.gate.token) }

// BrowserFile writes a page that signs the browser in, and returns its path to pass to the
// program that opens the browser. Other users of the machine can read a program's
// arguments but not this file, and its link works once. The file is removed when the link
// is used, when Close is called, and when asking for another one replaces it.
func (s *Server) BrowserFile() (string, error) { return s.gate.browserFile() }

// httpServer sets the limits. MaxHeaderBytes keeps Go's default of 1 MB: any server on
// 127.0.0.1 can give the browser cookies that it then sends here, and a limit below all
// the cookies a browser keeps for one host would let it lock the Owner out.
func (s *Server) httpServer() *http.Server {
	return &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// Serve answers requests until ctx ends, then lets requests in progress finish for a
// short time and closes every connection.
func (s *Server) Serve(ctx context.Context) error {
	server := s.httpServer()
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(s.listener) }()
	select {
	case err := <-failed:
		s.Close()
		return fmt.Errorf("serve the Desktop app: %w", err)
	case <-ctx.Done():
	}
	// End the live-refresh streams before shutting down, so Shutdown does not wait on
	// them; then ctx has already ended, so the grace period needs a context of its own.
	s.Close()
	grace, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := server.Shutdown(grace)
	if errors.Is(err, context.DeadlineExceeded) {
		// A browser often holds a spare connection open; that is not a failure to stop.
		return server.Close()
	}
	return err
}
