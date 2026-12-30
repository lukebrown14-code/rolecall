package mcp_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type followUp struct {
	Due    bool   `json:"due"`
	DueOn  string `json:"due_on"`
	HeldBy string `json:"held_by"`
	From   string `json:"from"`
	Since  string `json:"since"`
}

type followUpRow struct {
	ID       string    `json:"id"`
	FollowUp *followUp `json:"follow_up"`
}

// ago is the date n days before today, and at its noon in the Owner's zone as a
// status_log timestamp.
func ago(n int) string { return time.Now().AddDate(0, 0, -n).Format(time.DateOnly) }

func at(n int) string {
	y, m, d := time.Now().AddDate(0, 0, -n).Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
}

// followUpWorkspace holds one Application for each way a follow-up can stand.
func followUpWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, app := range map[string]struct{ keys, log string }{
		"due":       {"", entry("Applied", 20)},
		"today":     {"", entry("Applied", 14)},
		"tomorrow":  {"", entry("Applied", 13)},
		"interview": {"", entry("Applied", 40) + entry("Interviewing", 30)},
		"nudged":    {"followed_up: " + ago(3) + "\n", entry("Applied", 20)},
		"held":      {"next_step: {at: " + ago(-1) + ", what: \"Phone screen\"}\n", entry("Applied", 20)},
		"past-step": {"next_step: {at: " + ago(1) + "}\n", entry("Applied", 20)},
		"lead":      {"", entry("Lead", 40)},
		"offer":     {"", entry("Offer", 40)},
		"broken":    {"", entry("Applied", 20)},
	} {
		writeFile(t, filepath.Join(root, "jobs", "SWE", name, "meta.yml"),
			"schema: 1\ntitle: Engineer\ncompany: "+name+"\ntrack: SWE\n"+app.keys+"status_log:\n"+app.log)
	}
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	breakRecord(t, root, "SWE/broken")
	return root
}

func entry(status string, daysAgo int) string {
	return fmt.Sprintf("  - {status: %s, at: %s}\n", status, at(daysAgo))
}

func followUpSession(t *testing.T, root string, days int) *sdk.ClientSession {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return connect(t, mcp.Tools(s, func() int { return days }))
}

func listFollowUps(t *testing.T, session *sdk.ClientSession, args map[string]any) map[string]*followUp {
	t.Helper()
	out := decode[struct {
		Applications []followUpRow `json:"applications"`
	}](t, callTool(t, session, "list_applications", args))
	rows := map[string]*followUp{}
	for _, row := range out.Applications {
		rows[row.ID] = row.FollowUp
	}
	return rows
}

func dueIDs(rows map[string]*followUp) []string {
	var ids []string
	for id := range rows {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func TestListAndGetSayWhatIsFollowUpDue(t *testing.T) {
	t.Parallel()
	session := followUpSession(t, followUpWorkspace(t), 14)
	want := map[string]*followUp{
		"SWE/due":       {Due: true, DueOn: ago(6), From: ago(20), Since: "last change"},
		"SWE/today":     {Due: true, DueOn: ago(0), From: ago(14), Since: "last change"},
		"SWE/tomorrow":  {DueOn: ago(-1), From: ago(13), Since: "last change"},
		"SWE/interview": {Due: true, DueOn: ago(16), From: ago(30), Since: "last change"},
		"SWE/nudged":    {DueOn: ago(-11), From: ago(3), Since: "followed_up"},
		"SWE/held":      {HeldBy: ago(-1), From: ago(20), Since: "last change"},
		"SWE/past-step": {Due: true, DueOn: ago(6), From: ago(20), Since: "last change"},
		"SWE/lead":      nil,
		"SWE/offer":     nil,
		"SWE/broken":    nil,
	}
	rows := listFollowUps(t, session, map[string]any{})
	if len(rows) != len(want) {
		t.Fatalf("rows = %v", dueIDs(rows))
	}
	for id, w := range want {
		if show(rows[id]) != show(w) {
			t.Errorf("list %s = %s, want %s", id, show(rows[id]), show(w))
		}
		got := decode[followUpRow](t, callTool(t, session, "get_application", map[string]any{"id": id}))
		if show(got.FollowUp) != show(w) {
			t.Errorf("get %s = %s, want %s", id, show(got.FollowUp), show(w))
		}
	}

	due := []string{"SWE/due", "SWE/interview", "SWE/past-step", "SWE/today"}
	if got := dueIDs(listFollowUps(t, session, map[string]any{"follow_up_due": true})); !slices.Equal(got, due) {
		t.Errorf("follow_up_due = %v, want %v", got, due)
	}
	got := dueIDs(listFollowUps(t, session, map[string]any{"follow_up_due": true, "status": "Interviewing"}))
	if !slices.Equal(got, []string{"SWE/interview"}) {
		t.Errorf("follow_up_due at Interviewing = %v", got)
	}

	// The Owner's follow_up_days moves the day.
	longer := dueIDs(listFollowUps(t, followUpSession(t, followUpWorkspace(t), 30), map[string]any{"follow_up_due": true}))
	if !slices.Equal(longer, []string{"SWE/interview"}) {
		t.Errorf("due after 30 days = %v", longer)
	}
}

func show(f *followUp) string {
	if f == nil {
		return "none"
	}
	return fmt.Sprintf("%+v", *f)
}

// `rolecall mcp` reads follow_up_days from config.toml as the Desktop app does: again on
// each call, and keeping what it had while the file does not parse.
func TestMCPCommandReadsFollowUpDaysFromConfig(t *testing.T) {
	t.Parallel()
	bin := binary(t)
	root := followUpWorkspace(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := command(ctx, t, bin, "follow_up_days = 30\n", "--dir", root)
	var config string
	for _, v := range cmd.Env {
		if len(v) > 5 && v[:5] == "HOME=" {
			config = filepath.Join(v[5:], ".config", "rolecall", "config.toml")
		}
	}
	cmd.Env = append(cmd.Env, "XDG_CONFIG_HOME=")
	session, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	for _, step := range []struct {
		config string
		want   []string
	}{
		{"", []string{"SWE/interview"}},
		{"follow_up_days = 20\n", []string{"SWE/due", "SWE/interview", "SWE/past-step"}},
		{"follow_up_days = \n", []string{"SWE/due", "SWE/interview", "SWE/past-step"}},
		{"ascii = true\n", []string{"SWE/due", "SWE/interview", "SWE/past-step", "SWE/today"}},
	} {
		if step.config != "" {
			if err := os.WriteFile(config, []byte(step.config), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := dueIDs(listFollowUps(t, session, map[string]any{"follow_up_due": true})); !slices.Equal(got, step.want) {
			t.Errorf("with config %q: due = %v, want %v", step.config, got, step.want)
		}
	}
}
