package mcp_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// activityFile is the Workspace's activity log (SCHEMA.md → Managed files).
const activityFile = ".rolecall-activity.log"

// activity is the records in root's activity log, oldest first.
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
		var r map[string]string
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			t.Fatalf("activity line %q: %v", lines.Text(), err)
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
	if info.Mode().Perm() != 0o600 {
		t.Errorf("activity log mode = %v, want 0600", info.Mode().Perm())
	}
}

// fetch_ad's record goes to the activity log unless a test takes it: the host the model
// named, never the path or query string that could carry what it was talked into sending.
func TestFetchAdRecordsItsHostInTheActivityLog(t *testing.T) {
	web := serveWeb(map[string]webPage{"https://jobs.example.test/1?ref=hidden": htmlPage("<p>" + longAd + "</p>")})
	_, root := workspaceCopy(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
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
