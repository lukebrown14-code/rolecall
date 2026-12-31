package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// mcpCommand is `rolecall mcp [--dir PATH]`: an MCP server over stdio (docs/reference/mcp.md), which
// an MCP client starts as a child process. It runs until the client closes stdin or a signal
// stops it, which cancels the calls under way. stdout carries only protocol messages, so
// everything else goes to stderr.
func mcpCommand(args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(flags.Output(), "usage: rolecall mcp [--dir PATH]\n\nServes the Workspace to an MCP client over stdio. The client starts it.\nSettings, Connect your AI client, has the command that adds it to your client.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return errors.New("mcp takes no arguments")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	s, cfg, err := openWorkspaceConfig(home, *dir)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	lease, err := store.HoldWorkspaceUpdateUse(s.Root(), false)
	if errors.Is(err, store.ErrUpdateInUse) {
		return errors.New("Rolecall is handing an update to the installer. Try connecting again after it finishes")
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Could not check whether Rolecall is updating. The AI client can still connect.")
	} else {
		defer func() { _ = lease.Close() }()
	}
	// The writing rules come from the Plugin, located as config.Load does; the store
	// serves every read of the Workspace.
	server := mcp.NewServer(version, mcp.Tools(s, followUpDays(home, s.Root(), cfg.FollowUpDays), mcp.WithVersion(version), mcp.WithDownloads(downloadsFolder(home, s.Root()))), s.NewPrivacyNotes()...)
	mcp.RecordConnection(server, s)
	mcp.AddResources(server, mcp.Resources(s, cfg.Plugin))
	// The build tools also need the Plugin's Templates.
	mcp.AddTools(server, mcp.BuildTools(s, cfg.Plugin))
	// run_sweep needs the Plugin's gazetteer for the Search area.
	mcp.AddTools(server, mcp.SweepTools(s, cfg.Plugin))
	ctx, stop := untilStopped()
	defer stop()
	return mcp.Serve(ctx, server, &sdk.StdioTransport{})
}

// downloadsFolder reads the Downloads folder as the Desktop app does, from config.toml on
// each use.
func downloadsFolder(home, workspace string) func() (string, error) {
	return func() (string, error) {
		c, err := config.Load(home, workspace)
		if err != nil {
			return "", err
		}
		return c.Downloads, nil
	}
}

// followUpDays reads follow_up_days as the Desktop app does: from config.toml, again on each use so
// a change the Owner makes counts at once, and while that file cannot be read the value in
// use stays, at first loaded.
func followUpDays(home, workspace string, loaded int) func() int {
	var mu sync.Mutex
	days := loaded
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		if c, err := config.Load(home, workspace); err == nil {
			days = c.FollowUpDays
		}
		return days
	}
}
