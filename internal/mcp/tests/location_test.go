package mcp_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// capture_lead may write where the role is and how it is worked (SCHEMA.md → MCP server),
// as the ad states them, and get_application returns them.
func TestCaptureLeadWritesLocationAndWorkArrangement(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
		"location": " Melbourne, VIC ", "work_arrangement": "hybrid",
	})))
	meta := read(t, inJobs(root, out.ID, "meta.yml"))
	if !strings.Contains(meta, "location: \"Melbourne, VIC\"\nwork_arrangement: \"hybrid\"\n") {
		t.Errorf("meta.yml = %s", meta)
	}
	got := decode[struct {
		Meta struct {
			Location        string `json:"location"`
			WorkArrangement string `json:"work_arrangement"`
		} `json:"meta"`
	}](t, callTool(t, session, "get_application", map[string]any{"id": out.ID}))
	if got.Meta.Location != "Melbourne, VIC" || got.Meta.WorkArrangement != "hybrid" {
		t.Errorf("get_application meta = %+v", got.Meta)
	}
}

func TestCaptureLeadRefusesAWorkArrangementThatIsNotOneOfTheThree(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	for _, v := range []string{"onsite", "Remote", "wfh"} {
		got := refuses(t, session, root, "capture_lead", newLead(map[string]any{"work_arrangement": v}), mcp.Invalid)
		if !strings.Contains(got.Message, "work_arrangement must be one of on-site, hybrid, remote") {
			t.Errorf("%v: %q", v, got.Message)
		}
	}
	long := strings.Repeat("a", 2000)
	if got := refuses(t, session, root, "capture_lead", newLead(map[string]any{"location": long}), mcp.Invalid); !strings.Contains(got.Message, "location must be at most") {
		t.Errorf("a long location: %q", got.Message)
	}
}

// The ad's facts are written when a Lead is captured; update_application, like the other
// ad facts, does not take them. The Owner edits them in the desktop app.
func TestUpdateApplicationDoesNotTakeLocationOrWorkArrangement(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	id := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(nil))).ID
	for _, field := range []map[string]any{{"location": "Perth, WA"}, {"work_arrangement": "remote"}} {
		refuses(t, session, root, "update_application", map[string]any{"id": id, "fields": field}, mcp.Refused)
	}
}

// A hand edit that leaves a bad work_arrangement makes the file malformed. The server names
// the file and the line (never the value), and the line is the key's.
func TestABadWorkArrangementOnDiskIsReportedAsMalformedWithPathAndKey(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	id := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"work_arrangement": "remote"}))).ID
	path := inJobs(root, id, "meta.yml")
	write(t, path, strings.Replace(read(t, path), `work_arrangement: "remote"`, "work_arrangement: onsite", 1))
	text := read(t, path)
	line := 1 + strings.Count(text[:strings.Index(text, "work_arrangement:")], "\n")
	got := failureOf(t, callTool(t, session, "update_application", map[string]any{"id": id, "fields": map[string]any{"title": "Other"}}))
	if got.Code != mcp.Malformed || !strings.HasPrefix(got.Message, "jobs/"+id+"/meta.yml:") || !strings.Contains(got.Message, fmt.Sprintf("line %d cannot be read", line)) || strings.Contains(got.Message, "onsite") {
		t.Errorf("failure = %+v, want %s line %d", got, path, line)
	}
}
