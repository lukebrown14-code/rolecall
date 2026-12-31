package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

var _ screens.Host = (*window.Window)(nil)

// listenDesktop opens the Workspace and binds the loopback Desktop app server.
func listenDesktop(dir string) (*screens.Server, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	workspace, cfg, err := openWorkspaceConfig(home, dir)
	if err != nil {
		return nil, err
	}

	return listenWorkspace(workspace, configOptions(home, workspace.Root(), workspace.Root(), cfg)...)
}

// configOptions are what the screens take from config.toml, for the Workspace at root. dir is
// the --dir each later read of the file is given: the native window gives none, so
// what it reads again leaves out a --dir it was started with.
func configOptions(home, dir, root string, cfg config.Config) []screens.Option {
	return []screens.Option{
		// config.toml is read afresh on each page, so Follow-up days and the Appearance rows
		// follow a change in Settings at once; the value read here is only the first one.
		screens.WithFollowUpDays(cfg.FollowUpDays),
		screens.WithUpdates(version, ""),
		screens.WithMachine(screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
			return config.Load(home, dir)
		}}),
		// What the first-run summary checks, when the Workspace holds no Applications.
		screens.WithSetup(doctor.Setup{
			Workspace: root, Plugin: cfg.Plugin,
			Editor: cfg.Editor, EditorIsFallback: cfg.EditorSource == config.SourceDefault,
			ConfigPath: config.Path(home),
		}, nil),
	}
}

// startup is how far a start that a parent program waits for has got. Until it first writes
// to a Workspace, the run can end at once when the parent goes, whatever the start is stuck
// on: a file that never opens, or another program's lock. A nil startup is a run with no
// such parent.
type startup struct {
	gone  <-chan struct{} // closed when the parent goes
	mu    sync.Mutex
	wrote bool
}

// writing comes just before the first write, once any wait for a lock is over. It does not
// return when the parent has gone by then, so the write never begins.
func (s *startup) writing() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.wrote {
		select {
		case <-s.gone:
			s.mu.Unlock()
			select {}
		default:
		}
	}
	s.wrote = true
	s.mu.Unlock()
}

// over ends the start. What comes later, such as a retry on the recovery screen, is a
// request that the run finishes as any other.
func (s *startup) over() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wrote = true
}

// mayEnd reports, once the parent has gone, that ending now cuts no write short.
func (s *startup) mayEnd() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.wrote
}

// resolveDesktopLaunch decides whether the native Desktop app opens a Workspace directly
// (auto-creating ~/.rolecall/workspace on first run when config.toml has no workspace) or opens the
// in-window recovery view instead of failing to start.
func resolveDesktopLaunch(home, dir string, start *startup) (*store.Store, config.Config, *screens.Recovery) {
	cfg, err := config.Load(home, dir)
	var fe *config.FileError
	switch {
	case errors.As(err, &fe):
		if dir != "" {
			ws, valErr := screens.OpenWorkspaceFolderReporting(cfg.Workspace, importProgress(os.Stderr, importQuiet, time.Now), start.writing)
			if valErr == nil {
				return ws, cfg, nil
			}
			return nil, cfg, &screens.Recovery{
				Kind:         screens.RecoveryMissingWorkspace,
				Home:         home,
				Path:         cfg.Workspace,
				Detail:       valErr.Error(),
				ConfigBroken: true,
			}
		}
		return nil, cfg, &screens.Recovery{
			Kind:         screens.RecoveryBrokenConfig,
			Home:         home,
			Path:         fe.Path,
			Detail:       fe.Reason,
			Line:         fe.Line,
			Column:       fe.Column,
			ConfigBroken: true,
		}
	case errors.Is(err, config.ErrNoWorkspace):
		starter := config.DefaultWorkspace(home)
		// Recover the old default if the Owner lost their settings.
		legacy := filepath.Join(home, "rolecall")
		if _, statErr := os.Lstat(starter); os.IsNotExist(statErr) && tracker.IsWorkspace(legacy) {
			starter = legacy
		}
		open := func() (*store.Store, *screens.Recovery) {
			ws, err := store.OpenWorkspaceReporting(starter, importProgress(os.Stderr, importQuiet, time.Now), start.writing)
			if err != nil {
				return nil, &screens.Recovery{
					Kind:   screens.RecoveryMissingWorkspace,
					Home:   home,
					Path:   starter,
					Detail: err.Error(),
				}
			}
			return ws, nil
		}
		// A Workspace already there is opened before config.toml names it, so nothing at all
		// has changed while that waits for another program's lock.
		var ws *store.Store
		exists := tracker.IsWorkspace(starter)
		if exists {
			var rec *screens.Recovery
			if ws, rec = open(); rec != nil {
				return nil, cfg, rec
			}
		} else {
			start.writing() // a new folder, whose lock no one else holds
		}
		res, createErr := tracker.CreateWorkspace(home, starter, tracker.CreateWorkspaceOptions{Switch: exists})
		if createErr != nil {
			if ws != nil {
				_ = ws.Close()
			}
			return nil, cfg, &screens.Recovery{
				Kind:   screens.RecoveryDefaultConflict,
				Home:   home,
				Path:   starter,
				Detail: createErr.Error(),
			}
		}
		loaded, loadErr := config.Load(home, "")
		if loadErr == nil {
			cfg = loaded
		} else {
			cfg.Workspace = res.Root
		}
		if ws == nil {
			var rec *screens.Recovery
			if ws, rec = open(); rec != nil {
				return nil, cfg, rec
			}
		}
		return ws, cfg, nil
	case err != nil:
		return nil, cfg, &screens.Recovery{
			Kind:         screens.RecoveryBrokenConfig,
			Home:         home,
			Path:         config.Path(home),
			Detail:       err.Error(),
			ConfigBroken: true,
		}
	}

	ws, valErr := screens.OpenWorkspaceFolderReporting(cfg.Workspace, importProgress(os.Stderr, importQuiet, time.Now), start.writing)
	if valErr != nil {
		return nil, cfg, &screens.Recovery{
			Kind:   screens.RecoveryMissingWorkspace,
			Home:   home,
			Path:   cfg.Workspace,
			Detail: valErr.Error(),
		}
	}
	return ws, cfg, nil
}

// startDesktopServer resolves first-run creation or recovery and binds the loopback server.
func startDesktopServer(home, dir string, options ...screens.Option) (*screens.Server, error) {
	return startDesktopServerFrom(nil, home, dir, options...)
}

// startDesktopServerFrom is startDesktopServer telling start before it first writes.
func startDesktopServerFrom(start *startup, home, dir string, options ...screens.Option) (*screens.Server, error) {
	ws, cfg, rec := resolveDesktopLaunch(home, dir, start)
	if ws != nil {
		keepSettingsPrivate(home, ws)
	}
	allOpts := append(configOptions(home, "", cfg.Workspace, cfg), options...)
	if rec != nil {
		var retry func() (*store.Store, *screens.Recovery, error)
		retry = func() (*store.Store, *screens.Recovery, error) {
			nextWS, _, nextRec := resolveDesktopLaunch(home, dir, start)
			if nextRec != nil {
				nextRec.Retry = retry
				return nil, nextRec, nil
			}
			keepSettingsPrivate(home, nextWS)
			return nextWS, nil, nil
		}
		rec.Retry = retry
		return screens.ListenRecovery(*rec, allOpts...)
	}
	return listenWorkspace(ws, allOpts...)
}

// A successful Listen transfers ownership of the Store to the server.
func listenWorkspace(ws *store.Store, options ...screens.Option) (*screens.Server, error) {
	server, err := screens.Listen(ws, options...)
	if err != nil {
		_ = ws.Close()
	}
	return server, err
}

// desktopCommand is `rolecall [--dir PATH]`: the Desktop app in a native window over the
// in-process loopback server, signed in with a single-use in-memory token (ADR-0014).
// An installed Rolecall opens the Electron app instead (ADR-0025), until the cutover removes
// the native window.
func desktopCommand(dir string) error {
	app, expected, err := findDesktopApp()
	if err != nil {
		return err
	}
	if app != "" {
		return openDesktopApp(app, dir)
	}
	if !window.BuiltWithGUI() {
		return fmt.Errorf("%w (none at %s)", window.ErrNoGUI, expected)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	win := window.New()
	// The window opens in the configured appearance. A config.toml that cannot be read
	// leaves it following the system, as Load's defaults do.
	if cfg, _ := config.Load(home, ""); cfg.Theme != "" {
		_ = win.SetAppearance(cfg.Theme)
	}
	server, err := startDesktopServer(home, dir, screens.WithHost(win))
	if err != nil {
		return err
	}
	ctx, stop := untilStopped()
	defer stop()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stopReminders := startReminders(runCtx, server, runReminders)
	defer stopReminders()
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(runCtx)
		cancel()
	}()

	winErr := win.Run(runCtx, window.Options{
		URL:   server.WindowURL(),
		Title: window.DefaultTitle,
	})
	cancel()
	err = <-serveErr
	if winErr != nil {
		return winErr
	}
	return err
}

// browserCommand is `rolecall --browser [--dir PATH] [--no-open]`: the Desktop app in
// the browser as a hidden fallback (ADR-0014). It runs until Ctrl+C. The printed link signs
// in once; each line read from stdin (Enter) prints a new one.
func browserCommand(dir string, noOpen bool, stdin io.Reader, stdout, stderr io.Writer) error {
	server, err := listenDesktop(dir)
	if err != nil {
		return err
	}
	ctx, stop := untilStopped()
	defer stop()
	stopReminders := startReminders(ctx, server, runReminders)
	defer stopReminders()
	if _, err := fmt.Fprintf(stdout, "Rolecall is at %s\nThe link signs in once. Press Enter for a new one, or Ctrl+C to stop.\n",
		server.URL()); err != nil {
		server.Close()
		return err
	}
	go printNewLinks(stdin, stdout, server)
	if !noOpen {
		// Written before Serve, which removes it when the run ends.
		page, err := server.BrowserFile()
		if err != nil {
			cannotOpen(stderr, err)
			return server.Serve(ctx)
		}
		// A browser in a sandbox cannot read the page, and no error says so.
		if _, err := fmt.Fprintln(stdout, "If your browser shows nothing or an error, open the link above yourself."); err != nil {
			server.Close()
			return err
		}
		// In the background: some openers run for as long as the browser does.
		go func() {
			if err := openBrowser(page); err != nil {
				cannotOpen(stderr, err)
			}
		}()
	}
	return server.Serve(ctx)
}

// printNewLinks prints a new sign-in link for each line read from stdin, until it ends.
func printNewLinks(stdin io.Reader, stdout io.Writer, server *screens.Server) {
	lines := bufio.NewScanner(stdin)
	for lines.Scan() {
		if _, err := fmt.Fprintf(stdout, "New sign-in link: %s\n", server.URL()); err != nil {
			return
		}
	}
}

// untilStopped is a context that ends when a signal asks the command to stop, so that it
// can clear up first.
func untilStopped() (context.Context, context.CancelFunc) {
	stopSignals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup ignores it, to keep running
		stopSignals = append(stopSignals, syscall.SIGHUP) // closing the terminal
	}
	ctx, stop := signal.NotifyContext(context.Background(), stopSignals...)
	// Once stopping has begun, a second Ctrl+C ends the process at once.
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

func cannotOpen(stderr io.Writer, err error) {
	_, _ = fmt.Fprintf(stderr, "Could not open a browser (%v). Open the link above yourself.\n", err)
}

// openBrowser opens a page on disk in the default browser. It takes a file and not a
// link, because every user of the machine can read a program's arguments.
func openBrowser(page string) error {
	open := tracker.Open(page, false)
	status, err := process.Run(open.Name, open.Args...)
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("%s exited with status %d", open.Name, status)
	}
	return nil
}
