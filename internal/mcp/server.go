// Package mcp is the MCP server of `rolecall mcp` (ADR-0011, docs/mcp.md): a thin adapter
// from typed tools to internal/store. It holds no state between calls and opens no port.
package mcp

import (
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// serverName is how the server names itself to a client.
const serverName = "rolecall"

// NewServer serves tools, usually the table from Tools. The caller connects it to a
// transport; for `rolecall mcp` that is stdio only (ADR-0005).
func NewServer(version string, tools []Tool) *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{Name: serverName, Version: version}, &sdk.ServerOptions{
		// The table is fixed while the server runs. Naming the capability advertises tools
		// even when the table is empty, and leaves out the SDK's default logging capability.
		Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
	})
	server.AddReceivingMiddleware(codedErrors)
	for _, t := range tools {
		t.add(server)
	}
	return server
}
