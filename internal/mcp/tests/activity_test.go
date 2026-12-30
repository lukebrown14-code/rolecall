package mcp_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// activityFile is the Workspace's activity log (SCHEMA.md → Managed files).
const activityFile = ".rolecall-activity.log"

// activity is the records in root's activity log, oldest first, each field as text (a
// list of hosts is joined with spaces).
func activity(t *testing.T, root string) []map[string]string {
	t.Helper()
	file, err := os.Open(filepath.Join(root, activityFile))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	var records []map[string]string
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var raw map[string]any
		if err := json.Unmarshal(lines.Bytes(), &raw); err != nil {
			t.Fatalf("activity line %q: %v", lines.Text(), err)
		}
		r := map[string]string{}
		for k, v := range raw {
			switch v := v.(type) {
			case string:
				r[k] = v
			case []any:
				var parts []string
				for _, p := range v {
					parts = append(parts, fmt.Sprint(p))
				}
				r[k] = strings.Join(parts, " ")
			case float64:
				r[k] = fmt.Sprint(v)
			default:
				t.Fatalf("activity field %s = %v (%T)", k, v, v)
			}
		}
		records = append(records, r)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

// Each MCP call that writes or reaches the web leaves one record the Owner can review: the
// tool, the Application, how it ended and why. Reads leave none, and no record holds what
// the client sent or what the Workspace holds.
func TestWriteToolsLeaveAnActivityRecord(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	secret := "Fictional secret ad text 4821"
	before := time.Now().UTC().Add(-time.Second)

	callTool(t, session, "list_applications", map[string]any{})
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"jd_markdown": "# Role\n\n" + secret})))
	refuses(t, session, root, "update_jd", map[string]any{"id": "SWE/no-such-folder", "jd_markdown": secret, "jd_completeness": "full"}, mcp.NotFound)

	records := activity(t, root)
	if len(records) != 2 {
		t.Fatalf("activity = %+v, want one record for each of the two writes", records)
	}
	first, second := records[0], records[1]
	if first["event"] != "mcp_tool" || first["source"] != "capture_lead" || first["application"] != out.ID || first["outcome"] != "ok" || first["error"] != "" {
		t.Errorf("capture_lead record = %+v, want mcp_tool capture_lead %s ok", first, out.ID)
	}
	if second["source"] != "update_jd" || second["application"] != "SWE/no-such-folder" || second["outcome"] != string(mcp.NotFound) || second["error"] == "" {
		t.Errorf("update_jd record = %+v, want not_found with its reason", second)
	}
	for _, r := range records {
		at, err := time.Parse(time.RFC3339Nano, r["at"])
		if err != nil || at.Before(before) || at.After(time.Now().UTC()) {
			t.Errorf("record at %q, want a time during the test", r["at"])
		}
	}
	text := read(t, filepath.Join(root, activityFile))
	if strings.Contains(text, secret) || strings.Contains(text, "Backend Engineer") || strings.Contains(text, "Acme") {
		t.Errorf("the activity log holds what the client sent:\n%s", text)
	}
	info, err := os.Stat(filepath.Join(root, activityFile))
	if err != nil {
		t.Fatal(err)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if info.Mode().Perm() != 0o600 {
			t.Errorf("activity log mode = %v, want 0600", info.Mode().Perm())
		}
	})
}

// fetch_ad's record goes to the activity log unless a test takes it: the host the model
// named, never the path or query string that could carry what it was talked into sending.
func TestFetchAdRecordsItsHostInTheActivityLog(t *testing.T) {
	t.Parallel()
	web := serveWeb(map[string]webPage{"https://jobs.example.test/1?ref=hidden": htmlPage("<p>" + longAd + "</p>")})
	_, root := workspaceCopy(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	session := connect(t, mcp.SweepTools(s, "", web))
	callTool(t, session, "fetch_ad", map[string]any{"url": "https://jobs.example.test/1?ref=hidden"})
	refuses(t, session, root, "fetch_ad", map[string]any{"url": "https://example.test/missing-hidden"}, mcp.NotFound)

	records := activity(t, root)
	if len(records) != 2 {
		t.Fatalf("activity = %+v, want one record for each fetch", records)
	}
	for i, want := range []map[string]string{
		{"event": "fetch", "source": "fetch_ad", "host": "jobs.example.test", "outcome": "ok"},
		{"event": "fetch", "source": "fetch_ad", "host": "example.test", "outcome": "not_found"},
	} {
		for k, v := range want {
			if records[i][k] != v {
				t.Errorf("record %d %s = %q, want %q (%+v)", i, k, records[i][k], v, records[i])
			}
		}
	}
	if text := read(t, filepath.Join(root, activityFile)); strings.Contains(text, "hidden") {
		t.Errorf("the activity log holds a path or query string:\n%s", text)
	}
}

// toolRecord is the one mcp_tool record of tool in root's activity log.
func toolRecord(t *testing.T, root, tool string) map[string]string {
	t.Helper()
	var found []map[string]string
	for _, r := range activity(t, root) {
		if r["event"] == "mcp_tool" && r["source"] == tool {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s records = %+v, want one", tool, found)
	}
	return found[0]
}

// The tools that reach the web without the model naming an address (check_listings,
// run_sweep, build_documents) name every host they contacted in their record, so the Owner
// can see where a saved Lead's address sent them. Paths and query strings stay out.
func TestWebToolsRecordTheHostsTheyContacted(t *testing.T) {
	t.Run("check_listings", func(t *testing.T) {
		web := serveWeb(map[string]webPage{adOf("lead") + "?ref=hidden": htmlPage("<p>" + longAd + "</p>")})
		root := listingWorkspace(t)
		putApplication(t, root, "lead", address(adOf("lead")+"?ref=hidden"), "Lead")
		putApplication(t, root, "other", address("https://other.example.test/hidden"), "Lead")
		callTool(t, listingSession(t, root, web), "check_listings", nil)
		if got := toolRecord(t, root, "check_listings")["hosts"]; got != "lead.example.test other.example.test" {
			t.Errorf("hosts = %q, want both Leads' hosts, sorted", got)
		}
		if text := read(t, filepath.Join(root, activityFile)); strings.Contains(text, "hidden") {
			t.Errorf("the activity log holds a path or query string:\n%s", text)
		}
	})
	t.Run("run_sweep", func(t *testing.T) {
		root := sweepWorkspace(t)
		runSweep(t, sweepSession(t, root, pluginDir(t), serveRecorded(t, recordings(t), nil)), nil)
		hosts := toolRecord(t, root, "run_sweep")["hosts"]
		if !strings.Contains(hosts, "boards-api.greenhouse.io") || strings.Contains(hosts, "/") {
			t.Errorf("hosts = %q, want the Sources' hosts only", hosts)
		}
	})
	t.Run("build_documents", func(t *testing.T) {
		const own = "http://127.0.0.1:9/me"
		session, root, _ := buildSessionWith(t, nil, map[string]string{"profile/projects.md": own + "\n"})
		writeFile(t, filepath.Join(root, "jobs", "SWE", "acme", "resume.md"), buildResume+"\n## Skills\n\n"+own+"\n")
		callTool(t, session, "build_documents", map[string]any{"id": "SWE/acme"})
		if got := toolRecord(t, root, "build_documents")["hosts"]; got != "127.0.0.1" {
			t.Errorf("hosts = %q, want the Profile link's host", got)
		}
	})
}
