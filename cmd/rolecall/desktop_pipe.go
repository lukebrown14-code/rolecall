package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"syscall"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/pipe"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

var _ screens.Host = (*pipe.Pipe)(nil)

var errNoPipe = errors.New("`rolecall desktop-pipe` is started by the Desktop app, not by hand. Run `rolecall` instead")

// desktopPipeCommand is `rolecall desktop-pipe [--dir PATH]`, hidden: the Desktop app for the
// program that started it and shows the window (ADR-0025). They speak over stdin and stdout,
// as docs/reference/desktop-pipe.md sets out. It runs until the pipe closes.
func desktopPipeCommand(args []string, stdin, stdout *os.File) error {
	flags := flag.NewFlagSet("desktop-pipe", flag.ContinueOnError)
	dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	// The link opens the Workspace, so it never goes to a terminal or a file.
	if flags.NArg() > 0 || !isPipe(stdin) || !isPipe(stdout) {
		return errNoPipe
	}
	// The Desktop app started this run as it should. What the run starts, such as the Owner's
	// Editor and its terminal, may open Rolecall afresh.
	if err := os.Unsetenv(openingApp); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	// Go ends a program that writes to a closed stdout or stderr, unless it asks for the
	// signal. Here that would cut a write short when the parent crashes.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)

	shell := pipe.New(stdin, stdout)
	if err := shell.Handshake(version); errors.Is(err, pipe.ErrClosed) {
		return nil // the parent refused this version, and says why itself
	} else if err != nil {
		return err
	}

	ctx, stop := untilStopped()
	defer stop()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-shell.Done():
			cancel()
		case <-runCtx.Done():
		}
	}()
	// Starting can wait for a file or a lock. Until it writes, the parent going ends the run.
	start := &startup{gone: runCtx.Done()}
	var server *screens.Server
	started := make(chan struct{})
	go func() {
		defer close(started)
		server, err = startDesktopServerFrom(start, home, *dir, screens.WithHost(shell), screens.WithHostReload())
		start.over()
	}()
	select {
	case <-started:
	case <-runCtx.Done():
		if start.mayEnd() {
			return shell.Err() // returning ends the program, and the start with it
		}
		<-started
	}
	if err != nil {
		return err
	}
	// Set the saved theme before the parent creates the main window. Until this
	// request is answered, Electron and its starting notice follow the system.
	if cfg, loadErr := config.Load(home, ""); loadErr == nil {
		if err := shell.SetAppearance(cfg.Theme); err != nil {
			server.Close()
			return err
		}
	}
	if err := shell.Ready(server.WindowURL); err != nil {
		server.Close()
		return shell.Err()
	}
	go runReminders(runCtx, server)
	return errors.Join(server.Serve(runCtx), shell.Err())
}

// isPipe reports whether f joins this program to another. Node gives a child sockets.
func isPipe(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&(os.ModeNamedPipe|os.ModeSocket) != 0
}
