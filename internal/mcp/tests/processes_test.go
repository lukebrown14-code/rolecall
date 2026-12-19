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

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// twoServers are two MCP servers, each a process of its own, on one copy of the fixture
// Workspace, and the binary they run.
func twoServers(t *testing.T) (servers []*sdk.ClientSession, root, bin string) {
	t.Helper()
	root, bin = t.TempDir(), binary(t)
	if err := os.CopyFS(root, os.DirFS(fixtures)); err != nil {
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

// Each server changes its own key of one meta.yml over and over: no call fails, and neither
// server ever finds its last value gone.
func TestTwoServersPatchingOneFileLoseNothing(t *testing.T) {
	servers, root, _ := twoServers(t)
	const rounds = 60
	var wg sync.WaitGroup
	for i, key := range []string{"title", "source"} {
		wg.Go(func() {
			last := ""
			for n := range rounds {
				if meta, err := os.ReadFile(inJobs(root, "SWE/lead-contract/meta.yml")); err != nil || !strings.Contains(string(meta), last) {
					t.Errorf("before round %d %s is lost: %v", n, last, err)
					return
				}
				value := fmt.Sprintf("%s-%d", key, n)
				if got := tryTool(t, servers[i], "update_application", map[string]any{"id": "SWE/lead-contract", "fields": map[string]any{key: value}}); got.IsError {
					t.Errorf("round %d: %s", n, errorText(t, got))
					return
				}
				last = key + `: "` + value + `"`
			}
		})
	}
	wg.Wait()
	meta := read(t, inJobs(root, "SWE/lead-contract/meta.yml"))
	for _, key := range []string{"title", "source"} {
		if want := fmt.Sprintf("%s: %q", key, fmt.Sprintf("%s-%d", key, rounds-1)); !strings.Contains(meta, want) {
			t.Errorf("lost %s:\n%s", want, meta)
		}
	}
}

// Moving an Application from another process while two servers write the same Application
// without a break: each move works, and its Status entry stays.
func TestAMoveBesideABusyServerKeepsItsEntry(t *testing.T) {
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
	meta := read(t, inJobs(root, "SWE/lead-contract/meta.yml"))
	_, log, _ := strings.Cut(meta, "status_log:")
	var got []string
	for line := range strings.Lines(log) {
		if _, entry, ok := strings.Cut(line, "status: "); ok {
			got = append(got, strings.TrimRight(strings.FieldsFunc(entry, func(r rune) bool { return r == ',' || r == '}' })[0], "\n"))
		}
	}
	if len(got) < len(statuses) || strings.Join(got[len(got)-len(statuses):], " ") != strings.Join(statuses, " ") {
		t.Errorf("status_log = %v, want it to end %v", got, statuses)
	}
}

// One ad captured through two servers at the same moment is one Lead, and the other call
// is told why.
func TestTwoServersCapturingOneAdSaveItOnce(t *testing.T) {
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

// Nothing that only reads makes the lock file, so a read-only Workspace can still be read.
func TestReadingMakesNoLockFile(t *testing.T) {
	servers, root, bin := twoServers(t)
	for tool, args := range map[string]map[string]any{
		"list_applications":     {},
		"get_application":       {"id": "SWE/docs-written"},
		"read_application_file": {"id": "SWE/docs-written", "file": "jd"},
		"find_duplicates":       {"url": "https://example.test/shared"},
		"check_workspace":       {},
		"check_rules":           {},
	} {
		callOK(t, servers[0], tool, args)
	}
	doctor := exec.CommandContext(t.Context(), bin, "doctor", "--dir", root)
	doctor.Env = append(os.Environ(), "HOME="+t.TempDir())
	out, err := doctor.CombinedOutput()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, lockFile)); !os.IsNotExist(err) {
		t.Errorf("reading made the lock file: %v", err)
	}

	// Once a write has made it, nothing that looks through the Workspace speaks of it.
	callOK(t, servers[0], "update_application", map[string]any{"id": "SWE/lead-contract", "fields": map[string]any{"title": "Perth"}})
	if _, err := os.Lstat(filepath.Join(root, lockFile)); err != nil {
		t.Fatal(err)
	}
	doctor = exec.CommandContext(t.Context(), bin, "doctor", "--dir", root)
	doctor.Env = append(os.Environ(), "HOME="+t.TempDir())
	again, _ := doctor.CombinedOutput()
	if strings.Contains(string(again), "lock") || len(strings.Split(string(again), "\n")) != len(strings.Split(string(out), "\n")) {
		t.Errorf("doctor now says\n%s\nbefore\n%s", again, out)
	}
	if said := fmt.Sprint(callTool(t, servers[0], "check_workspace", map[string]any{}).StructuredContent); strings.Contains(said, "lock") {
		t.Errorf("check_workspace = %s", said)
	}
}
