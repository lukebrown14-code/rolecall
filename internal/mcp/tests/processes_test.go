package mcp_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The full scanner fixture includes deliberately malformed Applications.
// Give command processes a private, complete legacy Workspace to migrate.
func commandWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, path := range []string{"profile", "jobs/SWE/lead-contract"} {
		if err := os.CopyFS(filepath.Join(root, path), os.DirFS(filepath.Join(fixtures, path))); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	return root
}

// twoServers are two MCP servers, each a process of its own, on one copy of the fixture
// Workspace, and the binary they run.
func twoServers(t *testing.T) (servers []*sdk.ClientSession, root, bin string) {
	t.Helper()
	root, bin = commandWorkspace(t), binary(t)
	owner, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, owner)
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		session, end := stdioSession(t, bin, root)
		t.Cleanup(end)
		servers = append(servers, session)
	}
	return servers, root, bin
}

// tryTool is callTool for a goroutine, which may not end the test.
func tryTool(t *testing.T, session *sdk.ClientSession, tool string, args map[string]any) *sdk.CallToolResult {
	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Error(err)
		return &sdk.CallToolResult{}
	}
	return result
}

// Each server changes its own key of one Application over and over: no call fails, and neither
// server ever finds its last value gone.
func TestTwoServersPatchingOneFileLoseNothing(t *testing.T) {
	testenv.SkipOnWindows(t, "two servers take turns by the Workspace lock, which Windows lacks (#503)")
	t.Parallel()
	servers, _, _ := twoServers(t)
	const rounds = 60
	var wg sync.WaitGroup
	for i, key := range []string{"title", "source"} {
		wg.Go(func() {
			last := ""
			for n := range rounds {
				if last != "" {
					result := tryTool(t, servers[i], "get_application", map[string]any{"id": "SWE/lead-contract"})
					if result.IsError || !strings.Contains(fmt.Sprint(result.StructuredContent), last) {
						t.Errorf("before round %d %s is lost", n, last)
						return
					}
				}
				value := fmt.Sprintf("%s-%d", key, n)
				if got := tryTool(t, servers[i], "update_application", map[string]any{"id": "SWE/lead-contract", "fields": map[string]any{key: value}}); got.IsError {
					t.Errorf("round %d: %s", n, errorText(t, got))
					return
				}
				last = value
			}
		})
	}
	wg.Wait()
	record := decode[struct {
		Meta map[string]any `json:"meta"`
	}](t, callTool(t, servers[0], "get_application", map[string]any{"id": "SWE/lead-contract"}))
	for _, key := range []string{"title", "source"} {
		if want := fmt.Sprintf("%s-%d", key, rounds-1); record.Meta[key] != want {
			t.Errorf("lost %s: %v", want, record.Meta)
		}
	}
}

// Moving an Application from another process while two servers write the same Application
// without a break: each move works, and its Status entry stays.
func TestAMoveBesideABusyServerKeepsItsEntry(t *testing.T) {
	testenv.SkipOnWindows(t, "three servers take turns by the Workspace lock, which Windows lacks (#503)")
	t.Parallel()
	servers, root, bin := twoServers(t)
	mover, endMover := stdioSession(t, bin, root)
	t.Cleanup(endMover)
	done := make(chan struct{})
	var busy sync.WaitGroup
	for i, server := range servers {
		busy.Go(func() {
			for n := 0; ; n++ {
				select {
				case <-done:
					return
				default:
				}
				args := map[string]any{"id": "SWE/lead-contract", "fields": map[string]any{"title": fmt.Sprintf("Place %d %d", i, n)}}
				if got := tryTool(t, server, "update_application", args); got.IsError {
					t.Error(errorText(t, got))
					return
				}
			}
		})
	}
	statuses := []string{"Draft", "Lead", "Draft", "Lead", "Draft", "Applied"}
	for _, status := range statuses {
		args := map[string]any{"id": "SWE/lead-contract", "status": status, "force": true}
		if got := tryTool(t, mover, "move_application", args); got.IsError {
			t.Errorf("move to %s: %s", status, errorText(t, got))
		}
	}
	close(done)
	busy.Wait()
	record := decode[getOut](t, callTool(t, servers[0], "get_application", map[string]any{"id": "SWE/lead-contract"}))
	var got []string
	for _, entry := range record.StatusLog {
		got = append(got, entry.Status)
	}
	if len(got) < len(statuses) || strings.Join(got[len(got)-len(statuses):], " ") != strings.Join(statuses, " ") {
		t.Errorf("status_log = %v, want it to end %v", got, statuses)
	}
}

// One ad captured through two servers at the same moment is one Lead, and the other call
// is told why.
func TestTwoServersCapturingOneAdSaveItOnce(t *testing.T) {
	testenv.SkipOnWindows(t, "two servers take turns by the Workspace lock, which Windows lacks (#503)")
	t.Parallel()
	servers, root, _ := twoServers(t)
	for n := range 15 {
		ad := newLead(map[string]any{"title": fmt.Sprintf("Engineer %d", n), "company": fmt.Sprintf("Birch %d", n), "url": fmt.Sprintf("https://example.test/birch/%d", n)})
		results := make([]*sdk.CallToolResult, len(servers))
		var ready, wg sync.WaitGroup
		ready.Add(len(servers))
		for i, server := range servers {
			wg.Go(func() {
				ready.Done()
				ready.Wait()
				results[i] = tryTool(t, server, "capture_lead", ad)
			})
		}
		wg.Wait()
		refused := 0
		for _, result := range results {
			if result.IsError {
				refused++
				if said := errorText(t, result); !strings.Contains(said, "likely the same role") {
					t.Errorf("ad %d: refused with %s", n, said)
				}
			}
		}
		saved, err := filepath.Glob(inJobs(root, "SWE", fmt.Sprintf("*birch-%d-*", n)))
		if err != nil || len(saved) != 1 || refused != 1 {
			t.Fatalf("ad %d: saved as %v, %d refused, %v", n, saved, refused, err)
		}
	}
}

// Migration creates a lock. Reads do not change it or expose it as a finding.
func TestReadingPreservesTheMigrationLock(t *testing.T) {
	t.Parallel()
	servers, root, bin := twoServers(t)
	before, err := os.Stat(filepath.Join(root, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]map[string]any{
		"list_applications":     {},
		"get_application":       {"id": "SWE/lead-contract"},
		"read_application_file": {"id": "SWE/lead-contract", "file": "jd"},
		"find_duplicates":       {"url": "https://example.test/shared"},
		"check_workspace":       {},
		"check_rules":           {},
	} {
		callOK(t, servers[0], tool, args)
	}
	doctor := exec.CommandContext(t.Context(), bin, "doctor", "--dir", root)
	doctor.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	out, err := doctor.CombinedOutput()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if after, err := os.Stat(filepath.Join(root, lockFile)); err != nil || !os.SameFile(before, after) || after.Size() != 0 {
		t.Errorf("reading changed the lock file: %v", err)
	}

	// Nothing that looks through the Workspace speaks of the lock.
	callOK(t, servers[0], "update_application", map[string]any{"id": "SWE/lead-contract", "fields": map[string]any{"title": "Perth"}})
	if _, err := os.Lstat(filepath.Join(root, lockFile)); err != nil {
		t.Fatal(err)
	}
	doctor = exec.CommandContext(t.Context(), bin, "doctor", "--dir", root)
	doctor.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	again, _ := doctor.CombinedOutput()
	if strings.Contains(string(again), "lock") || len(strings.Split(string(again), "\n")) != len(strings.Split(string(out), "\n")) {
		t.Errorf("doctor now says\n%s\nbefore\n%s", again, out)
	}
	if said := fmt.Sprint(callTool(t, servers[0], "check_workspace", map[string]any{}).StructuredContent); strings.Contains(said, "lock") {
		t.Errorf("check_workspace = %s", said)
	}
}
