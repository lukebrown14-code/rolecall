package screens_test

import (
	"errors"
	"html"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestSettingsConnectsTheOpenWorkspace(t *testing.T) {
	isolateAIClientHome(t)
	plugin := filepath.Join(t.TempDir(), "Rolecall Plugin")
	skill := filepath.Join(plugin, "skills", "rolecall")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("Rolecall test skill"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := testenv.ImportedFixture(t, fixture)
	t.Chdir(filepath.Dir(root))
	s := startIn(t, filepath.Base(root), screens.WithSetup(doctor.Setup{Plugin: plugin}, func(name string) (string, error) {
		if name == "rolecall" {
			return name, nil
		}
		return "", errors.New("not found")
	}))
	says(t, s.page("/settings"), "/settings?page=connect-ai-client")
	for _, test := range []struct{ client, command string }{
		{"claude", "claude mcp add --scope user rolecall -- rolecall mcp --dir"},
		{"codex", "codex mcp add rolecall -- rolecall mcp --dir"},
		{"gemini", "gemini mcp add --scope user rolecall rolecall mcp -- --dir"},
		{"opencode", "opencode mcp add rolecall --global -- rolecall mcp --dir"},
	} {
		page := s.page("/settings?page=connect-ai-client&client=" + test.client)
		command := test.command + " '" + root + "'"
		if runtime.GOOS == "windows" {
			command = "$env:NoDefaultCurrentDirectoryInExePath = 1; cmd /d /v:off /c --% " + test.command + ` "` + root + `"`
		}
		says(t, page, "Connect your AI client", "No client has connected yet", html.EscapeString(command), `<p class="ai-path"><code>`+root+`</code></p>`, skill, "Copy MCP command", "Copy skill command", `role="status"`)
		if runtime.GOOS == "windows" {
			says(t, page, "PowerShell", "Junction")
		}
	}
}

func TestSettingsShowsTheLatestClientAsTextInItsWorkspace(t *testing.T) {
	isolateAIClientHome(t)
	const page = "/settings?page=connect-ai-client"
	s := start(t)
	if err := s.store.RecordClientConnection(t.Context(), "Earlier client"); err != nil {
		t.Fatal(err)
	}
	if err := another(t, s.root).RecordClientConnection(t.Context(), "<script>New client</script>"); err != nil {
		t.Fatal(err)
	}
	status := between(t, s.page(page), "<h3>Last connection</h3>", "</section>")
	says(t, status, "<bdi>&lt;script&gt;New client&lt;/script&gt;</bdi>", "<time datetime=")
	if strings.Contains(status, "Earlier client") || strings.Contains(status, "<script>") {
		t.Fatalf("unexpected connection status %s", status)
	}
	says(t, start(t).page(page), "No client has connected yet")
}

func TestSettingsExplainsMissingAISetup(t *testing.T) {
	isolateAIClientHome(t)
	s := emptyRun(t, t.TempDir(), new(int32))
	page := s.page("/settings?page=connect-ai-client")
	says(t, page, "on the app’s PATH", "Rolecall skill was not found", "ROLECALL_PLUGIN")
	if strings.Contains(page, "Copy skill command") {
		t.Fatal("offered an install command for a missing skill")
	}
}

func isolateAIClientHome(t *testing.T) {
	t.Helper()
	home, config := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	t.Setenv("LOCALAPPDATA", config)
}
