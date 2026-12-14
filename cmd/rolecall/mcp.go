package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// mcpCommand is `rolecall mcp [--dir PATH]`: an MCP server over stdio (docs/mcp.md), which
// an MCP client starts as a child process. It runs until the client closes stdin. stdout
// carries only protocol messages, so everything else goes to stderr.
func mcpCommand(args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "", "Workspace path (default: workspace in config.toml)")
	flags.Usage = func() {
		_, _ = fmt.Fprintln(flags.Output(), "usage: rolecall mcp [--dir PATH]\n\nServes the Workspace to an MCP client over stdio. The client starts it, for example:\n  claude mcp add rolecall -- rolecall mcp")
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
	// The writing rules come from the Plugin, located as config.Load does; the store
	// serves every read of the Workspace.
	server := mcp.NewServer(version, mcp.Tools(s))
	mcp.AddResources(server, mcp.Resources(s, cfg.Plugin))
	// The build tools also need the Plugin's Templates.
	mcp.AddTools(server, mcp.BuildTools(s, cfg.Plugin))
	// run_sweep needs the Plugin's gazetteer for the Search area.
	mcp.AddTools(server, mcp.SweepTools(s, cfg.Plugin))
	return server.Run(context.Background(), &sdk.StdioTransport{})
}
