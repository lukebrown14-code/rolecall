package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The client passes every error on to its model provider, and an absolute path names the
// Owner's account and folders. Errors name files relative to the Workspace, as results do,
// and anything else under $HOME from ~.
func TestErrorsNameNoAbsolutePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "Documents", "job-search")
	if err := testenv.PrepareSQLiteFixture(root, fixtures); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(home, "elsewhere.md"), "# CV\n")
	if err := os.MkdirAll(filepath.Join(root, "cv"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A Workspace that holds a symlink cannot be imported, so they are made after it.
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	link(t, filepath.Join(home, "elsewhere.md"), filepath.Join(root, "cv", "linked.md"))
	link(t, filepath.Join(home, "elsewhere.md"), filepath.Join(root, "jobs", "sweep-candidates.md"))
	session := connect(t, append(mcp.Tools(s, defaultDays), mcp.SweepTools(s, "")...))
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(nil)))

	for _, c := range []struct {
		tool  string
		args  map[string]any
		names string // the Workspace-relative path the message gives, or ""
	}{
		{"read_cv", map[string]any{"name": "linked"}, "cv/linked.md"},
		{"read_application_file", map[string]any{"id": "SWE/no-such-role", "file": "jd"}, "jobs/SWE/no-such-role"},
		{"get_application", map[string]any{"id": "SWE/no-such-role"}, "jobs/SWE/no-such-role"},
		{"capture_lead", newLead(nil), "jobs/" + first.ID},
		{"read_sweep_report", map[string]any{}, "jobs/sweep-candidates.md"},
	} {
		got := failureOf(t, callTool(t, session, c.tool, c.args))
		for _, private := range []string{home, root} {
			if strings.Contains(got.Message, private) {
				t.Errorf("%s: %q names an absolute path", c.tool, got.Message)
			}
		}
		if c.names != "" && !strings.HasPrefix(got.Message, c.names) && !strings.Contains(got.Message, " "+c.names) {
			t.Errorf("%s: %q does not name %s", c.tool, got.Message, c.names)
		}
	}
}

// Resources fail the same way: broken settings are named from the Workspace, and a
// Plugin under $HOME without its writing rules from ~.
func TestResourceErrorsNameNoAbsolutePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "Documents", "job-search")
	if err := testenv.PrepareSQLiteFixture(root, fixtures); err != nil {
		t.Fatal(err)
	}
	// The import refuses a bad rule, so it is put in the database as damage would.
	sqlExec(t, root, `UPDATE setting_items SET value='"not a number"' WHERE preference='search_rules' AND name='max_posting_age_days'`)
	plugin := filepath.Join(home, "plugin")
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	session := newSession(t, s, plugin)
	for uri, names := range map[string]string{
		"rolecall://settings":      "rolecall.sqlite",
		"rolecall://writing-rules": "~/plugin/writing-rules.md",
	} {
		_, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
		if err == nil {
			t.Fatalf("%s: no error", uri)
		}
		for _, private := range []string{home, root} {
			if strings.Contains(err.Error(), private) {
				t.Errorf("%s: %q names an absolute path", uri, err)
			}
		}
		if !strings.Contains(err.Error(), ": "+names+":") {
			t.Errorf("%s: %q does not name %s", uri, err, names)
		}
	}
}
