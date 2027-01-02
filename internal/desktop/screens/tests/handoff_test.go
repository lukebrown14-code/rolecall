package screens_test

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	rolemcp "github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDesktopHandoffShowsInterventionAndCommittedWork(t *testing.T) {
	s, root := startHandoff(t, "complete")
	target, values := handoffForm(t, s)
	s.form(target, values)
	waitForHandoff(t, s, "needs your answer on")
	page := s.get("/applications", "")
	status := between(t, page, `<div id="handoff-status"`, `</div>`)
	if !strings.Contains(status, "needs your answer on") {
		t.Fatal("intervention was not shown away from the selected Application")
	}
	back := address(t, status, "href", "app=SWE%2Ffern")
	if _, record := s.fetch(back); !strings.Contains(pane(t, record), "Fern Systems") {
		t.Fatal("intervention link did not return to Fern Systems")
	}
	// A task still waiting for the Owner stays in view.
	s.form(s.base+"/handoff/clear", nil)
	if !strings.Contains(s.get("/handoff/status", ""), "needs your answer on") {
		t.Error("Clear put away a task that is not over")
	}
	res, _ := s.post(target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("repeated handoff while waiting: status %d", res.StatusCode)
	}
	writeFile(t, filepath.Join(root, "owner-answered"), "yes")
	waitForHandoff(t, s, "finished")
	if _, record := s.fetch(back); !strings.Contains(pane(t, record), "Updated through MCP") {
		t.Fatal("Desktop did not show the committed MCP result")
	}
	res, _ = s.post(target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("repeated handoff after completion: status %d", res.StatusCode)
	}
	// Clear puts the line away. The form sent before it still cannot start the task twice.
	s.form(s.base+"/handoff/clear", nil)
	if said := s.get("/handoff/status", ""); strings.Contains(said, "finished") || !strings.Contains(said, " hidden") {
		t.Errorf("after Clear the side bar says %s", said)
	}
	if res, _ = s.post(target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode())); res.StatusCode != http.StatusConflict {
		t.Fatalf("repeated handoff after Clear: status %d", res.StatusCode)
	}
}

// connectAI records an AI client, as its first call does. Prompts wait for one.
func connectAI(t *testing.T, root string) {
	t.Helper()
	if err := another(t, root).RecordClientConnection(t.Context(), "Claude Code"); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopHandoffUnavailableKeepsManualPath(t *testing.T) {
	for _, adapter := range []string{"", filepath.Join(t.TempDir(), "missing-adapter")} {
		t.Setenv("ROLECALL_HANDOFF_ADAPTER", adapter)
		s := startLists(t, workspaceWith(t, record{"SWE/fern", draftMeta, nil}))
		connectAI(t, s.root)
		page := s.get("/preparing?app=SWE%2Ffern", "")
		href := address(t, pane(t, page), "href", "/handoff?")
		_, handoff := s.fetch(href)
		if !strings.Contains(handoff, "Rolecall can’t start your AI client") || strings.Contains(handoff, "Send the task") {
			t.Fatal("an AI client that cannot start offered a launch instead of manual instructions")
		}
		back := address(t, handoff, "href", "/preparing?app=SWE%2Ffern")
		if _, record := s.fetch(back); !strings.Contains(pane(t, record), "Fern Systems") {
			t.Fatal("manual path did not return to the Application")
		}
		res, _ := s.post(href, "application/x-www-form-urlencoded", strings.NewReader("version=0&task=assess-fit"))
		if res.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("unavailable handoff POST: status %d", res.StatusCode)
		}
	}
}

func TestApplicationOffersCopyPromptsForHandoffTasks(t *testing.T) {
	t.Setenv("ROLECALL_HANDOFF_ADAPTER", "")
	s := startLists(t, workspaceWith(t, record{"SWE/fern", draftMeta, nil}))
	says(t, pane(t, s.get("/preparing?app=SWE%2Ffern", "")), "Attach each file, or drop it here.")
	silent(t, pane(t, s.get("/preparing?app=SWE%2Ffern", "")), "Use the Rolecall skill", "Ask your AI client")
	connectAI(t, s.root)
	fullPage := s.get("/preparing?app=SWE%2Ffern", "")
	page := pane(t, fullPage)
	for _, prompt := range []string{
		`Use the Rolecall skill to assess my Fit for Application "SWE/fern".`,
		`Use the Rolecall skill to draft Documents for Application "SWE/fern".`,
		`Use the Rolecall skill to prepare for an interview for Application "SWE/fern".`,
		`Use the Rolecall skill to draft a follow-up for Application "SWE/fern".`,
	} {
		if !strings.Contains(page, template.HTMLEscapeString(prompt)) {
			t.Errorf("Application page did not offer prompt %q", prompt)
		}
	}
	if !strings.Contains(fullPage, `role="status"`) || !strings.Contains(page, `data-copy-fallback`) {
		t.Fatal("copy prompts need an announced result and visible fallback text")
	}
	prompts := regexp.MustCompile(`data-copy="([^"]+)" data-copied="[^"]+ prompt copied\."`).FindAllStringSubmatch(page, -1)
	if len(prompts) != 4 {
		t.Fatalf("read the text of %d copy prompts, want 4", len(prompts))
	}
	for _, match := range prompts {
		for _, forbidden := range []string{"Fern Systems", "Platform ownership", "Fictional job description"} {
			if strings.Contains(match[1], forbidden) {
				t.Errorf("copy prompt includes Application content beyond its ID: %q", forbidden)
			}
		}
	}
}

func TestApplicationCopyPromptsKeepConfiguredHandoffAvailable(t *testing.T) {
	s, _ := startHandoff(t, "complete")
	page := pane(t, s.get("/preparing?app=SWE%2Ffern", ""))
	if got := strings.Count(page, ` prompt copied."`); got != 4 {
		t.Fatalf("got %d copy prompts with an adapter configured, want four", got)
	}
	handoff := s.get("/handoff?app=SWE%2Ffern", "")
	if !strings.Contains(handoff, "Send the task") {
		t.Fatal("copy prompts hid or disabled the configured adapter handoff")
	}
}

func TestDesktopHandoffInterruptedLeavesCommittedResultAndNeverRetries(t *testing.T) {
	s, root := startHandoff(t, "interrupt-after-commit")
	target, values := handoffForm(t, s)
	writeFile(t, filepath.Join(root, "owner-answered"), "yes")
	s.form(target, values)
	waitForHandoff(t, s, "stopped during")
	page := s.get("/preparing?app=SWE%2Ffern", "")
	if !strings.Contains(pane(t, page), "Updated through MCP") {
		t.Fatal("interruption hid a committed result")
	}
	res, _ := s.post(target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("repeated interrupted handoff: status %d", res.StatusCode)
	}
	_, fresh := handoffForm(t, s)
	if fresh.Get("version") == values.Get("version") {
		t.Fatal("starting over should require a new form")
	}
}

func startHandoff(t *testing.T, mode string, options ...screens.Option) (signed, string) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ROLECALL_HANDOFF_ADAPTER", bin)
	t.Setenv("ROLECALL_TEST_HANDOFF", mode)
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	r := startIn(t, root, append(options, screens.WithWatchWindow(10*time.Millisecond))...)
	return signed{r, r.signIn()}, root
}

func handoffForm(t *testing.T, s signed) (string, url.Values) {
	t.Helper()
	page := s.get("/preparing?app=SWE%2Ffern", "")
	_, handoff := s.fetch(address(t, pane(t, page), "href", "/handoff?"))
	match := regexp.MustCompile(`name="version" value="([^"]+)"`).FindStringSubmatch(handoff)
	if match == nil {
		t.Fatal("missing handoff form")
	}
	return address(t, handoff, "hx-post", "/handoff?"), url.Values{"version": {match[1]}, "task": {"assess-fit"}}
}

func waitForHandoff(t *testing.T, s signed, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(s.get("/handoff/status", ""), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("handoff status did not show %q", want)
}

// The child acts as a compatible Harness. Its only Application write is through MCP.
func simulateHandoff() error {
	var request struct {
		Workspace, Application, Task string
	}
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil {
		return err
	}
	if request.Application != "SWE/fern" || request.Task != "assess-fit" {
		return fmt.Errorf("wrong Application or task")
	}
	events := json.NewEncoder(os.Stdout)
	if err := events.Encode(map[string]string{"event": "answer"}); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, err := os.Stat(filepath.Join(request.Workspace, "owner-answered")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	workspace, err := store.OpenWorkspace(request.Workspace)
	if err != nil {
		return err
	}
	defer func() { _ = workspace.Close() }()
	if err := testenv.AllowEveryChange(workspace); err != nil {
		return err
	}
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server, err := rolemcp.NewServer("test", rolemcp.Tools(workspace, func() int { return 14 })).Connect(ctx, serverSide, nil)
	if err != nil {
		return err
	}
	defer server.Close()
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test-harness", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		return err
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &sdk.CallToolParams{Name: "update_application", Arguments: map[string]any{
		"id": request.Application, "fields": map[string]any{"title": "Updated through MCP"},
	}})
	if err != nil {
		return err
	}
	if result.IsError {
		return fmt.Errorf("MCP rejected update")
	}
	if os.Getenv("ROLECALL_TEST_HANDOFF") == "interrupt-after-commit" {
		return fmt.Errorf("simulated process interruption after MCP commit")
	}
	return events.Encode(map[string]string{"event": "completed"})
}
