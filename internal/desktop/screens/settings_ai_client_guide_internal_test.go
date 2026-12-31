package screens

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// readGuide returns docs/harnesses.md.
func readGuide(t *testing.T) string {
	t.Helper()
	guide, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "harnesses.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(guide)
}

// guideFallback is the section of docs/harnesses.md for a path that cannot go in a command.
func guideFallback(t *testing.T) string {
	t.Helper()
	guide := readGuide(t)
	const start = "\n## When a path cannot go in a command\n"
	_, rest, ok := strings.Cut(guide, start)
	if !ok {
		t.Fatalf("docs/harnesses.md has no %q section", start)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

// guideBlock returns the one fenced block under a "### name" heading of section, and its language.
func guideBlock(t *testing.T, section, name string) (lang, body string) {
	t.Helper()
	_, rest, ok := strings.Cut(section, "\n### "+name+"\n")
	if !ok {
		t.Fatalf("the fallback section has no %q heading", name)
	}
	rest, _, _ = strings.Cut(rest, "\n### ")
	_, fence, ok := strings.Cut(rest, "```")
	if !ok {
		t.Fatalf("%s has no code block", name)
	}
	lang, fence, ok = strings.Cut(fence, "\n")
	if !ok {
		t.Fatalf("%s has a code block with no body", name)
	}
	body, _, ok = strings.Cut(fence, "```")
	if !ok {
		t.Fatalf("%s has an unclosed code block", name)
	}
	return lang, body
}

// The entries the guide asks Owners to write parse with each format's own parser, name the
// rolecall server, and hold the Workspace path D:\ in the format's escaping.
func TestGuideFallbackEntriesParseAndHoldTheWorkspace(t *testing.T) {
	section := guideFallback(t)
	const workspace = `D:\`
	args := []string{"mcp", "--dir", workspace}
	for _, file := range []string{"~/.claude.json", "~/.codex/config.toml", "~/.gemini/settings.json", "~/.config/opencode/opencode.json"} {
		if !strings.Contains(section, file) {
			t.Errorf("the fallback section does not name %s", file)
		}
	}

	t.Run("Claude Code", func(t *testing.T) {
		lang, body := guideBlock(t, section, "Claude Code")
		if lang != "json" {
			t.Fatalf("language %q, want json", lang)
		}
		var file struct {
			MCPServers map[string]struct {
				Type    string   `json:"type"`
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(body), &file); err != nil {
			t.Fatalf("does not parse: %v", err)
		}
		got, ok := file.MCPServers["rolecall"]
		if !ok || got.Type != "stdio" || got.Command != "rolecall" || !slices.Equal(got.Args, args) {
			t.Errorf("mcpServers.rolecall = %+v, want stdio rolecall %q", got, args)
		}
	})

	t.Run("Codex", func(t *testing.T) {
		lang, body := guideBlock(t, section, "Codex")
		if lang != "toml" {
			t.Fatalf("language %q, want toml", lang)
		}
		var file struct {
			MCPServers map[string]struct {
				Command string   `toml:"command"`
				Args    []string `toml:"args"`
			} `toml:"mcp_servers"`
		}
		if err := toml.Unmarshal([]byte(body), &file); err != nil {
			t.Fatalf("does not parse: %v", err)
		}
		got, ok := file.MCPServers["rolecall"]
		if !ok || got.Command != "rolecall" || !slices.Equal(got.Args, args) {
			t.Errorf("mcp_servers.rolecall = %+v, want rolecall %q", got, args)
		}
	})

	t.Run("Gemini CLI", func(t *testing.T) {
		lang, body := guideBlock(t, section, "Gemini CLI")
		if lang != "json" {
			t.Fatalf("language %q, want json", lang)
		}
		var file struct {
			MCPServers map[string]struct {
				Command string   `json:"command"`
				Args    []string `json:"args"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(body), &file); err != nil {
			t.Fatalf("does not parse: %v", err)
		}
		got, ok := file.MCPServers["rolecall"]
		if !ok || got.Command != "rolecall" || !slices.Equal(got.Args, args) {
			t.Errorf("mcpServers.rolecall = %+v, want rolecall %q", got, args)
		}
	})

	t.Run("opencode 2", func(t *testing.T) {
		lang, body := guideBlock(t, section, "opencode 2")
		if lang != "json" {
			t.Fatalf("language %q, want json", lang)
		}
		var file struct {
			MCP struct {
				Servers map[string]struct {
					Type    string   `json:"type"`
					Command []string `json:"command"`
				} `json:"servers"`
			} `json:"mcp"`
		}
		if err := json.Unmarshal([]byte(body), &file); err != nil {
			t.Fatalf("does not parse: %v", err)
		}
		got, ok := file.MCP.Servers["rolecall"]
		if want := append([]string{"rolecall"}, args...); !ok || got.Type != "local" || !slices.Equal(got.Command, want) {
			t.Errorf("mcp.servers.rolecall = %+v, want local %q", got, want)
		}
	})
}

// Settings links to the section that the guide heading creates, so the anchor must match.
func TestSettingsFallbackLinkPointsAtTheGuideSection(t *testing.T) {
	const anchor = "#when-a-path-cannot-go-in-a-command"
	if !strings.HasSuffix(fallbackGuideURL, anchor) {
		t.Fatalf("fallbackGuideURL = %q, want the %s anchor", fallbackGuideURL, anchor)
	}
	if !strings.Contains(readGuide(t), "\n## When a path cannot go in a command\n") {
		t.Fatal("docs/harnesses.md has no heading for that anchor")
	}
}
