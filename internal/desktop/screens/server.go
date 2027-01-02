// Package screens is the Desktop app: server-rendered pages behind one http.Handler, served
// on this machine only (ADR-0012). It reads and writes the Workspace through
// internal/store, never directly.
package screens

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

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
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
	// arrivalTimeout is how long the server answers as usual once it is told to stop, so a
	// request that is already here but not yet read is answered and not cut off. It is a
	// chance and not a promise: one still unread when it ends can be dropped.
	arrivalTimeout = 250 * time.Millisecond
)

// stoppingMessage answers a request that arrives once stopping has begun. Nothing was done for it.
const stoppingMessage = "Rolecall is closing, so nothing was changed. Open Rolecall again and retry."

// Server is one run of the Desktop app. Its port, path, token and session last for that run,
// even when the active Workspace is bound or switched live (recovery, Settings).
type Server struct {
	// editorQuestion allows one Editor question at a time and guards editorRefusals, which
	// lasts through recovery, reloads and Workspace switches.
	editorQuestion sync.Mutex
	editorRefusals int
	// heldReminders names, by claim file, each reminder that waits for a question to close.
	heldReminders sync.Map

	listener net.Listener
	gate     *gate
	handler  http.Handler
	cfg      config

	mu      sync.RWMutex
	active  http.Handler
	app     *app
	watcher *watch.Watcher
	closed  bool
	// changes counts the POSTs being answered: one may write several times, and to
	// config.toml too. A write that any other request makes is counted by the Store. One is
	// added only under mu while active is set, so none starts once stop has cleared it.
	changes sync.WaitGroup

	stopping      sync.Once
	close         sync.Once
	updates       *updateChecks
	updateContext context.Context
	cancelUpdates context.CancelFunc
}

// Option tunes a Server before it serves. Production uses the defaults; tests use it to
// shorten the watcher window and the keep-alive interval.
type Option func(*config)

type config struct {
	watchWindow  time.Duration
	writeTimeout time.Duration
	// startWatch starts live refresh's watcher: watch.Start, unless a test fails it.
	startWatch   func(jobs string, window time.Duration) (*watch.Watcher, error)
	keepAlive    time.Duration
	followUpDays int
	now          func() time.Time
	setup        doctor.Setup
	lookup       doctor.LookupPath
	machine      *Machine
	external     *External
	host         Host
	hostReload   bool
	fetcher      sweep.Fetcher
	updates      *updateChecks

	updateInstaller *UpdateInstaller
}

// WithWatchWindow sets how long a burst of file events is grouped before it becomes one
// batch.
func WithWatchWindow(d time.Duration) Option { return func(c *config) { c.watchWindow = d } }

// WithWriteTimeout sets the HTTP write deadline used by the Desktop server.
func WithWriteTimeout(d time.Duration) Option { return func(c *config) { c.writeTimeout = d } }

// WithKeepAlive sets how often an idle /events stream is kept open with a comment.
func WithKeepAlive(d time.Duration) Option { return func(c *config) { c.keepAlive = d } }

// WithFetcher sets how adding a Lead from its link and checking a Source reach the web.
// Production leaves the zero sweep.Fetcher; a test serves recorded pages through it.
func WithFetcher(f sweep.Fetcher) Option { return func(c *config) { c.fetcher = f } }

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

func newServer(options ...Option) (*Server, error) {
	listener, err := net.Listen("tcp4", loopback)
	if err != nil {
		return nil, fmt.Errorf("listen on 127.0.0.1: %w", err)
	}
	cfg := config{watchWindow: watchWindow, writeTimeout: writeTimeout, keepAlive: keepAliveInterval, startWatch: watch.Start}
	for _, option := range options {
		option(&cfg)
	}
	g := newGate(listener.Addr().String())
	g.native = cfg.host != nil
	s := &Server{listener: listener, gate: g, cfg: cfg, updates: cfg.updates}
	s.updateContext, s.cancelUpdates = context.WithCancel(context.Background())
	s.restoreUpdateOffer()
	s.handler = g.protect(http.HandlerFunc(s.serveActive))
	return s, nil
}

// Listen binds a random port on 127.0.0.1 for the Workspace, starts one watcher for live
// refresh, and serves it. On success the Server owns the Store. Serve starts answering.
func Listen(workspace *store.Store, options ...Option) (*Server, error) {
	s, err := newServer(options...)
	if err != nil {
		return nil, err
	}
	if err := s.SwitchWorkspace(workspace); err != nil {
		_ = s.listener.Close()
		return nil, err
	}
	return s, nil
}

// ListenRecovery binds a random port on 127.0.0.1 and serves the in-window recovery view
// behind the same security gate as Listen. Once the Owner picks or creates a valid
// Workspace (or SwitchWorkspace is called), the server rebinds live without restarting.
func ListenRecovery(rec Recovery, options ...Option) (*Server, error) {
	s, err := newServer(options...)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.active = s.recoveryHandler(rec)
	s.mu.Unlock()
	return s, nil
}

// SwitchWorkspace binds workspace as the active Workspace for this running Server,
// replacing any previous Workspace (or recovery view) and closing the previous watcher
// and live-refresh hub. The previous Workspace closes once the saves made to it have ended,
// which may be after this returns. On success the Server owns the Store and keeps the port, path, token and session cookie.
func (s *Server) SwitchWorkspace(workspace *store.Store) error {
	if workspace == nil {
		return errors.New("Workspace is required")
	}
	jobs := filepath.Join(workspace.Root(), "jobs")
	// Live refresh is best-effort: if the watcher cannot start, pages still load and
	// Rescan still reloads them, and the activity log says why. One watcher feeds every
	// page through the hub.
	watcher, err := s.cfg.startWatch(jobs, s.cfg.watchWindow)
	if err != nil {
		workspace.RecordActivity(store.Activity{Event: "background", Source: "live_refresh", Outcome: "failed", Error: err.Error()})
		watcher = nil
	}
	h := newHub(watcher, workspace)
	if err := workspace.WatchCommits(h.done, s.cfg.watchWindow, func() { h.broadcast(fullRefresh) }); err != nil {
		h.stop()
		watcher.Close()
		return fmt.Errorf("watch Workspace commits: %w", err)
	}

	setup := s.cfg.setup
	setup.Workspace = workspace.Root()
	followUpDays := s.cfg.followUpDays
	if s.cfg.machine != nil {
		if setup.ConfigPath == "" {
			setup.ConfigPath = s.cfg.machine.Path
		}
		if s.cfg.machine.Read != nil {
			if loaded, err := s.cfg.machine.Read(); err == nil || errors.Is(err, configfile.ErrNoWorkspace) {
				if followUpDays == 0 {
					followUpDays = loaded.FollowUpDays
				}
				if setup.Plugin == "" {
					setup.Plugin = loaded.Plugin
				}
				if setup.Editor == "" {
					setup.Editor = loaded.Editor
					setup.EditorIsFallback = loaded.EditorSource == configfile.SourceDefault
				}
			}
		}
	}

	a := &app{
		workspace:    workspace,
		jobsPrefix:   filepath.Join(workspace.Root(), "jobs") + string(filepath.Separator),
		base:         s.gate.base,
		postToken:    s.gate.postToken,
		hub:          h,
		keepAlive:    s.cfg.keepAlive,
		followUpDays: followUpDays,
		now:          s.cfg.now,
		machine:      s.cfg.machine,
		setup:        setup,
		lookup:       s.cfg.lookup,
		external:     s.cfg.external,
		host:         s.cfg.host,
		fetcher:      s.cfg.fetcher,
		server:       s,
	}
	a.handoffs = newHandoffs(os.Getenv("ROLECALL_HANDOFF_ADAPTER"))
	a.undoLog = newUndoHolder(a.path)
	a.session = tracker.NewSession(workspace, s.cfg.now)
	a.reveals = newTokenStore[[]string](revealMaxEntries)
	a.batches = newTokenStore[*downloadBatch](batchMaxEntries)
	nextHandler := a.routes()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		a.handoffs.cancel()
		h.stop()
		watcher.Close()
		return errors.New("server is closed")
	}
	prev := s.app
	prevWatcher := s.watcher
	replaced := prev != nil && prev.workspace != workspace
	if replaced {
		s.changes.Add(1) // so Close waits for the previous Workspace to close
	}
	s.active = nextHandler
	s.app = a
	s.watcher = watcher
	s.mu.Unlock()

	if prev != nil {
		prev.handoffs.cancel()
		prev.hub.stop()
		prevWatcher.Close()
	}
	if replaced {
		// In the background, as a save may wait for another writer and the switch must not.
		go func() {
			defer s.changes.Done()
			prev.saves.Wait()
			_ = prev.workspace.Close()
		}()
	}
	return nil
}

// saveInProgress reports whether a save to the active Workspace is still being answered.
func (s *Server) saveInProgress() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.app != nil && s.app.saving.Load() > 0
}

// WorkspaceRoot returns the currently bound Workspace root, or "" while in recovery mode.
func (s *Server) WorkspaceRoot() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.app == nil {
		return ""
	}
	return s.app.workspace.Root()
}

func (s *Server) serveActive(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	h, a := s.active, s.app
	if h != nil && r.Method == http.MethodPost {
		s.changes.Add(1)
		defer s.changes.Done()
		if a != nil && r.URL.Path != a.path(settingsWorkspaceSwitchPath) {
			a.saves.Add(1)
			a.saving.Add(1)
			defer func() {
				a.saving.Add(-1)
				a.saves.Done()
			}()
		}
	}
	s.mu.RUnlock()
	if h == nil {
		http.Error(w, stoppingMessage, http.StatusServiceUnavailable)
		return
	}
	h.ServeHTTP(w, r)
}

// stop takes no more requests, and ends live refresh, so the watcher stops and every open
// /events stream returns. It invalidates single-use sign-in tokens and removes the page
// BrowserFile wrote. The Workspace stays open for the requests in progress.
func (s *Server) stop() {
	s.stopping.Do(func() {
		if s.cancelUpdates != nil {
			s.cancelUpdates()
		}
		s.gate.dropLinks()
		s.mu.Lock()
		s.closed = true
		a, watcher := s.app, s.watcher
		s.active = nil
		s.mu.Unlock()
		if a != nil {
			a.workspace.Ending()
			a.handoffs.cancel()
			a.hub.stop()
			watcher.Close()
		}
	})
}

// Close ends the run: it takes no more requests, waits for every write in progress to
// finish, then closes the Workspace. Serve calls it when the run ends. It is safe to call
// more than once.
func (s *Server) Close() {
	s.stop()
	s.close.Do(func() {
		s.changes.Wait()
		s.mu.Lock()
		a := s.app
		s.app, s.watcher = nil, nil
		s.mu.Unlock()
		if a != nil {
			_ = a.workspace.Close()
		}
	})
}

// Handler is the whole Desktop app, with every check in security.go in front of it.
func (s *Server) Handler() http.Handler { return s.handler }

// URL mints a sign-in link to print. It works once, because the terminal's scrollback or
// a captured log may keep it: until then it is a secret that opens the Workspace. Calling
// URL again replaces any previous unused one, and Close invalidates it.
func (s *Server) URL() string { return s.gate.printedLink() }

// BrowserFile writes a page that signs the browser in, and returns its path to pass to the
// program that opens the browser. Other users of the machine can read a program's
// arguments but not this file, and its link works once. The file is removed when the link
// is used, when Close is called, and when asking for another one replaces it.
func (s *Server) BrowserFile() (string, error) {
	path, exposed, err := s.gate.browserFile()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app != nil {
		s.app.noteTemporary(exposed)
	}
	return path, err
}

// WindowURL mints a single-use sign-in link in memory for the native desktop window,
// without writing a handoff file to disk. Calling WindowURL again replaces any previous
// unused token, and Close invalidates it.
func (s *Server) WindowURL() string { return s.gate.windowLink() }

// httpServer sets the limits. MaxHeaderBytes keeps Go's default of 1 MB: any server on
// 127.0.0.1 can give the browser cookies that it then sends here, and a limit below all
// the cookies a browser keeps for one host would let it lock the Owner out.
func (s *Server) httpServer() *http.Server {
	return &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      s.cfg.writeTimeout,
		IdleTimeout:       idleTimeout,
	}
}

// Serve answers requests until ctx ends, and for arrivalTimeout after, because Shutdown
// closes a connection it thinks is idle even when a whole request waits there. Then it gives
// requests in progress a short time to finish, and as long again while any of them is writing
// to the Workspace, so a save is answered. It closes the connections left: a half-sent form, a page that stopped reading.
// Stopping always ends: a write waits for the Workspace lock for a limited time, and one that
// already holds the lock is waited for until it is done, however long, such as a backup.
func (s *Server) Serve(ctx context.Context) error {
	stopUpdates := context.AfterFunc(ctx, s.cancelUpdates)
	defer stopUpdates()
	if s.updates != nil && ctx.Err() == nil && s.reserveUpdateCheck() {
		checkCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		go s.checkOnOpen(checkCtx)
	}
	server := s.httpServer()
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(s.listener) }()
	select {
	case err := <-failed:
		s.Close()
		return fmt.Errorf("serve the Desktop app: %w", err)
	case <-ctx.Done():
	}
	time.Sleep(arrivalTimeout)
	// End the live-refresh streams before shutting down, so Shutdown does not wait on
	// them; then ctx has already ended, so the grace period needs a context of its own.
	s.stop()
	defer s.Close()
	for {
		grace, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		err := server.Shutdown(grace)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if !s.writing() {
			// A browser often holds a spare connection open; that is not a failure to stop.
			return server.Close()
		}
	}
}

// writing reports whether a request wrote to the Workspace since stop, or since last asked.
func (s *Server) writing() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.app != nil && s.app.workspace.Writing()
}
