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

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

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
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	workspace, err := openWorkspace(home, *dir)
	if err != nil {
		return err
	}
	server, err := web.Listen(workspace)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Once stopping has begun, a second Ctrl+C ends the process at once.
	context.AfterFunc(ctx, stop)
	if _, err := fmt.Fprintf(stdout, "Rolecall is at %s\nPress Ctrl+C to stop.\n", server.URL()); err != nil {
		return err
	}
	if !*noOpen {
		// In the background: some openers run for as long as the browser does.
		go func() {
			if err := openBrowser(server.BrowserURL()); err != nil {
				_, _ = fmt.Fprintf(stderr, "Could not open a browser (%v). Open the link above yourself.\n", err)
			}
		}()
	}
	return server.Serve(ctx)
}

// openBrowser opens url in the default browser. Its errors never include the url, which
// holds a token.
func openBrowser(url string) error {
	opener := "xdg-open"
	switch {
	case runtime.GOOS == "darwin":
		opener = "open"
	case process.IsWSL() && process.OnPath("wslview"):
		opener = "wslview"
	}
	_, _, status, err := process.Output(opener, url)
	if err != nil {
		return err
	}
	if status != 0 {
		return fmt.Errorf("%s exited with status %d", opener, status)
	}
	return nil
}
