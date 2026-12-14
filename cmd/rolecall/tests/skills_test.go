package main_test

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// scriptName is a Python file a document names; <script>.py, a placeholder, is not one.
var scriptName = regexp.MustCompile(`[A-Za-z0-9_-]+\.py\b`)

// toolName is a snake_case word that starts as a tool's name does. meta.yml keys and the
// tools' arguments do not start with these verbs.
var toolName = regexp.MustCompile(`\b(?:list|get|read|find|check|run|capture|update|set|write|build|move|apply|profile|fetch|save|create|dismiss|delete|mark|record)_[a-z_]+\b`)

// The Plugin's prose sends a Harness to scripts and `rolecall mcp` tools by name, so each
// name has to exist: the script in plugin/scripts, the tool on the server as it runs.
func TestSkillsNameOnlyScriptsAndToolsThatExist(t *testing.T) {
	plugin, err := filepath.Abs(filepath.Join("..", "..", "..", "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(t.TempDir(), "ws")
	if err := os.CopyFS(workspace, os.DirFS(filepath.Join("..", "..", "..", "fixtures", "workspace"))); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(buildRolecall(t), "mcp", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "ROLECALL_PLUGIN="+plugin)
	ctx := context.Background()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "skills-test", Version: "0"}, nil).
		Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]bool{}
	for _, tool := range listed.Tools {
		tools[tool.Name] = true
	}

	named := 0
	err = filepath.WalkDir(plugin, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, script := range scriptName.FindAllString(string(text), -1) {
			if _, err := os.Stat(filepath.Join(plugin, "scripts", script)); err != nil {
				t.Errorf("%s names the script %s, which is not in plugin/scripts", path, script)
			}
		}
		// Tools are checked where a Harness is told to call them; the README also names files.
		if !strings.HasPrefix(path, filepath.Join(plugin, "skills")) {
			return nil
		}
		for _, tool := range toolName.FindAllString(string(text), -1) {
			named++
			if !tools[tool] {
				t.Errorf("%s names the tool %s, which `rolecall mcp` does not serve", path, tool)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if named == 0 {
		t.Fatal("no document names a tool, so the check read nothing")
	}
}
