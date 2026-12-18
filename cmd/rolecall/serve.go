package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

// listenDesktop opens the Workspace and binds the loopback Desktop app server.
func listenDesktop(dir string) (*web.Server, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	workspace, cfg, err := openWorkspaceConfig(home, dir)
	if err != nil {
		return nil, err
	}
	// config.toml is read afresh on each page, so Follow-up days and the Appearance rows
	// follow a change in Settings at once; the value read here is only the first one.
	return web.Listen(workspace,
		web.WithFollowUpDays(cfg.FollowUpDays),
		web.WithMachine(web.Machine{Path: config.Path(home), Read: func() (config.Config, error) {
			return config.Load(home, workspace.Root())
		}}),
		// What the first-run summary checks, when the Workspace holds no Applications.
		web.WithSetup(doctor.Setup{
			Workspace: workspace.Root(), Plugin: cfg.Plugin,
			Editor: cfg.Editor, EditorIsFallback: cfg.EditorSource == config.SourceDefault,
			ConfigPath: config.Path(home),
		}, nil))
}

// desktopCommand is `rolecall [--dir PATH]`: the Desktop app in a native window over the
// in-process loopback server, signed in with a single-use in-memory token (ADR-0014).
func desktopCommand(dir string) error {
	if !desktop.BuiltWithGUI() {
		return desktop.ErrNoGUI
	}
	server, err := listenDesktop(dir)
	if err != nil {
		return err
	}
	ctx, stop := untilStopped()
	defer stop()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(runCtx)
		cancel()
	}()

	winErr := desktop.Run(runCtx, desktop.Options{
		URL:   server.WindowURL(),
		Title: desktop.DefaultTitle,
	})
	cancel()
	err = <-serveErr
	if winErr != nil {
		return winErr
	}
	return err
}

// serveCommand is `rolecall serve [--dir PATH] [--no-open]`: the Desktop app, in the
// browser (ADR-0012). It runs until Ctrl+C.
func serveCommand(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
	noOpen := flags.Bool("no-open", false, "print the link without opening a browser")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(flags.Output(), "usage: rolecall serve [--dir PATH] [--no-open]\n\n"+
			"Opens the Workspace in your browser and runs until Ctrl+C. Only this machine can\n"+
			"reach it. The link it prints holds a secret that works until it stops: do not share it.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		flags.Usage()
		return errors.New("serve takes no arguments")
	}
	server, err := listenDesktop(*dir)
	if err != nil {
		return err
	}
	ctx, stop := untilStopped()
	defer stop()
	if _, err := fmt.Fprintf(stdout, "Rolecall is at %s\nPress Ctrl+C to stop.\n", server.URL()); err != nil {
		return err
	}
	if !*noOpen {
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
	opener := "xdg-open"
	switch {
	case runtime.GOOS == "darwin":
		opener = "open"
	case process.IsWSL() && process.OnPath("wslview"):
		opener = "wslview"
	}
	status, err := process.Run(opener, page)
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("%s exited with status %d", opener, status)
	}
	return nil
}
