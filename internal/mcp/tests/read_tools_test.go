package mcp_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// newSession serves the read tools and resources to a client over an in-memory transport.
// plugin is the Plugin path the writing-rules resource reads; "" is a missing Plugin.
func newSession(t *testing.T, s *store.Store, plugin string) *sdk.ClientSession {
	t.Helper()
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server := mcp.NewServer("1.2.3", mcp.Tools(s, defaultDays))
	mcp.AddResources(server, mcp.Resources(s, plugin))
	connected, err := server.Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connected.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// fixtureSession serves the fixture Workspace with the repo's own Plugin.
func fixtureSession(t *testing.T) *sdk.ClientSession {
	t.Helper()
	return newSession(t, fixtureStore(t), pluginDir(t))
}

// fixtureStore opens a copy of the fixture as a SQLite Workspace, as `rolecall mcp` opens
// one. legacyFixtureStore reads the legacy files in place.
func fixtureStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(testenv.ImportedFixture(t, fixtures))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return s
}

// legacyFixtureStore opens the fixture in place, before import: for the records only a
// legacy Workspace can hold, such as a malformed meta.yml.
func legacyFixtureStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// pluginDir is the Plugin beside the repo root.
func pluginDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func callTool(t *testing.T, session *sdk.ClientSession, name string, args any) *sdk.CallToolResult {
	t.Helper()
	result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	return result
}

// errorText is a failed tool result's one text block.
func errorText(t *testing.T, result *sdk.CallToolResult) string {
	t.Helper()
	if len(result.Content) != 1 {
		return fmt.Sprintf("%+v", result.Content)
	}
	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		return fmt.Sprintf("%T", result.Content[0])
	}
	return text.Text
}

// decode returns a successful call's structured content as T.
func decode[T any](t *testing.T, result *sdk.CallToolResult) T {
	t.Helper()
	var out T
	if result.IsError {
		t.Fatalf("want a result, got error %s", errorText(t, result))
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content %s: %v", raw, err)
	}
	return out
}

// failureOf parses a failed call's coded body.
func failureOf(t *testing.T, result *sdk.CallToolResult) failure {
	t.Helper()
	if !result.IsError {
		t.Fatalf("want an error, got %+v", result)
	}
	var body failure
	if err := json.Unmarshal([]byte(errorText(t, result)), &body); err != nil {
		t.Fatalf("content %q: %v", errorText(t, result), err)
	}
	return body
}

type row struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Company    string `json:"company"`
	Track      string `json:"track"`
	Status     string `json:"status"`
	Fit        string `json:"fit"`
	Closes     string `json:"closes"`
	ReadySteps string `json:"ready_steps"`
	Malformed  bool   `json:"malformed"`
}

type listOut struct {
	Applications []row `json:"applications"`
}

type statusLog struct {
	Status string `json:"status"`
	At     string `json:"at"`
	Approx bool   `json:"approx"`
}

type documentState struct {
	Written bool `json:"written"`
	Built   bool `json:"built"`
}

type documents struct {
	State       string        `json:"state"`
	Resume      documentState `json:"resume"`
	CoverLetter documentState `json:"cover_letter"`
	Steps       string        `json:"steps"`
}

type inputs struct {
	JD   bool `json:"jd"`
	Gaps bool `json:"gaps"`
}

type meta struct {
	Schema         int      `json:"schema"`
	Title          string   `json:"title"`
	Company        string   `json:"company"`
	Track          string   `json:"track"`
	URL            string   `json:"url"`
	Fit            string   `json:"fit"`
	ResumeOnly     bool     `json:"resume_only"`
	Applicants     *int     `json:"applicants"`
	Recruiter      string   `json:"recruiter"`
	TermMonths     *int     `json:"term_months"`
	PayMin         *float64 `json:"pay_min"`
	JDCompleteness string   `json:"jd_completeness"`
	FilterReason   string   `json:"filter_reason"`
	SalaryBasis    string   `json:"salary_basis"`
	Contacts       []struct {
		Name string `json:"name"`
	} `json:"contacts"`
}

type getOut struct {
	ID        string      `json:"id"`
	Malformed bool        `json:"malformed"`
	Meta      meta        `json:"meta"`
	StatusLog []statusLog `json:"status_log"`
	Documents documents   `json:"documents"`
	Inputs    inputs      `json:"inputs"`
}

type fileOut struct {
	ID   string `json:"id"`
	File string `json:"file"`
	Text string `json:"text"`
}

type duplicateOut struct {
	Duplicates []struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	} `json:"duplicates"`
}

type finding struct {
	Folder  string `json:"folder"`
	Problem string `json:"problem"`
}

type checkOut struct {
	Findings []finding `json:"findings"`
}

func TestReadToolsAreListedReadOnly(t *testing.T) {
	t.Parallel()
	listed, err := fixtureSession(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"list_applications", "get_application", "read_application_file", "find_duplicates", "check_workspace"}
	for _, name := range want {
		i := slices.IndexFunc(listed.Tools, func(tool *sdk.Tool) bool { return tool.Name == name })
		if i < 0 {
			t.Errorf("tool %q is not listed", name)
			continue
		}
		if a := listed.Tools[i].Annotations; a == nil || !a.ReadOnlyHint {
			t.Errorf("%s annotations = %+v, want readOnlyHint", name, listed.Tools[i].Annotations)
		}
	}
}

// Legacy: the fixture's malformed records exist only before import.
func TestListApplicationsReportsEveryApplication(t *testing.T) {
	s := legacyFixtureStore(t)
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	out := decode[listOut](t, callTool(t, newSession(t, s, pluginDir(t)), "list_applications", map[string]any{}))
	if len(out.Applications) != len(apps) {
		t.Fatalf("list_applications = %d rows, store has %d Applications", len(out.Applications), len(apps))
	}
	byID := map[string]row{}
	for _, r := range out.Applications {
		if _, dup := byID[r.ID]; dup {
			t.Errorf("duplicate id %q", r.ID)
		}
		byID[r.ID] = r
	}
	for _, tc := range []struct {
		id, title, company, track, status, steps string
		malformed                                bool
	}{
		{"SWE/docs-ready", "docs-ready", "Fictional Labs", "SWE", "Rejected", "4/4", false},
		{"SWE/docs-resume-only", "docs-resume-only", "Fictional Labs", "SWE", "Withdrawn", "2/2", false},
		{"SWE/docs-partial", "docs-partial", "Fictional Labs", "SWE", "Offer", "2/4", false},
		{"SWE/docs-none", "docs-none", "Fictional Labs", "SWE", "Draft", "0/4", false},
		{"SWE/fern", "Platform Engineer", "Fern Systems", "Platform", "Lead", "0/4", false},
		{"SWE/lead-contract", "Data Engineer", "Quokka Energy via Wattle Talent", "SWE", "Lead", "0/4", false},
		{"SWE/malformed", "Broken", "Example", "SWE", "Lead", "0/4", true},
	} {
		got, ok := byID[tc.id]
		if !ok {
			t.Errorf("%s is missing", tc.id)
			continue
		}
		if got.Title != tc.title || got.Company != tc.company || got.Track != tc.track ||
			got.Status != tc.status || got.ReadySteps != tc.steps || got.Malformed != tc.malformed {
			t.Errorf("%s = %+v, want %+v", tc.id, got, tc)
		}
	}
}

func TestListApplicationsFilters(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	ids := func(in map[string]any) []string {
		t.Helper()
		out := decode[listOut](t, callTool(t, session, "list_applications", in))
		var got []string
		for _, r := range out.Applications {
			got = append(got, r.ID)
		}
		slices.Sort(got)
		return got
	}
	if got, want := ids(map[string]any{"status": "Draft"}), []string{"SWE/docs-none", "SWE/status-draft"}; !slices.Equal(got, want) {
		t.Errorf("status=Draft = %v, want %v", got, want)
	}
	if got, want := ids(map[string]any{"track": "Platform"}), []string{"SWE/fern"}; !slices.Equal(got, want) {
		t.Errorf("track=Platform = %v, want %v", got, want)
	}
	if got := ids(map[string]any{"query": "Orbit"}); !slices.Equal(got, []string{"SWE/orbit"}) {
		t.Errorf("query=Orbit = %v, want [SWE/orbit]", got)
	}
	if got := ids(map[string]any{"fit": "Good"}); slices.Contains(got, "SWE/orbit") || !slices.Contains(got, "SWE/status-draft") {
		t.Errorf("fit=Good = %v, want status-draft and not orbit", got)
	}
	for _, bad := range []map[string]any{{"status": "Nope"}, {"fit": "Great"}} {
		got := failureOf(t, callTool(t, session, "list_applications", bad))
		if got.Code != mcp.Invalid {
			t.Errorf("%v: code = %s, want invalid (%s)", bad, got.Code, got.Message)
		}
	}
}

func TestGetApplicationReportsTheRecord(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	got := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": "SWE/docs-ready"}))
	if got.ID != "SWE/docs-ready" || got.Malformed {
		t.Errorf("id/malformed = %q/%v", got.ID, got.Malformed)
	}
	if got.Meta.Title != "docs-ready" || got.Meta.Company != "Fictional Labs" || got.Meta.Track != "SWE" || got.Meta.Schema != 1 {
		t.Errorf("meta = %+v", got.Meta)
	}
	if len(got.StatusLog) != 1 || got.StatusLog[0].Status != "Rejected" || !got.StatusLog[0].Approx {
		t.Errorf("status_log = %+v", got.StatusLog)
	}
	if !got.Documents.Resume.Written || !got.Documents.Resume.Built ||
		!got.Documents.CoverLetter.Written || !got.Documents.CoverLetter.Built ||
		got.Documents.State != store.DocsReady || got.Documents.Steps != "4/4" {
		t.Errorf("documents = %+v", got.Documents)
	}
	if got.Inputs.JD || got.Inputs.Gaps {
		t.Errorf("inputs = %+v, want both absent", got.Inputs)
	}

	written := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": "SWE/docs-written"}))
	if written.Inputs.JD || !written.Inputs.Gaps {
		t.Errorf("docs-written inputs = %+v, want gaps only", written.Inputs)
	}
	if written.Documents.State != store.DocsWritten || written.Documents.Steps != "2/4" {
		t.Errorf("docs-written documents = %+v", written.Documents)
	}

	contract := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": "SWE/lead-contract"}))
	if contract.Meta.Recruiter != "Wattle Talent" || contract.Meta.TermMonths == nil || *contract.Meta.TermMonths != 6 ||
		contract.Meta.PayMin == nil || *contract.Meta.PayMin != 900 || contract.Meta.JDCompleteness != "full" {
		t.Errorf("lead-contract meta = %+v", contract.Meta)
	}

	fern := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": "SWE/fern"}))
	if fern.Meta.Applicants == nil || *fern.Meta.Applicants != 41 {
		t.Errorf("fern applicants = %+v", fern.Meta.Applicants)
	}

	if got := failureOf(t, callTool(t, session, "get_application", map[string]any{"id": "SWE/nope"})); got.Code != mcp.NotFound {
		t.Errorf("missing id: %+v", got)
	}
	if got := failureOf(t, callTool(t, session, "get_application", map[string]any{"id": "SWE/not-an-application"})); got.Code != mcp.NotFound {
		t.Errorf("non-Application folder: %+v", got)
	}
}

func TestReadApplicationFileReadsTheNamedFile(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	for _, tc := range []struct{ file, want string }{
		{"gaps", "# Gaps"},
		{"cover-letter", "# Cover letter"},
		{"notes", "notes"},
		{"fit", "fit"},
		{"resume", "# Morgan Example"},
	} {
		got := decode[fileOut](t, callTool(t, session, "read_application_file", map[string]any{"id": "SWE/docs-written", "file": tc.file}))
		if got.ID != "SWE/docs-written" || got.File != tc.file || !strings.Contains(got.Text, tc.want) {
			t.Errorf("file %s = %+v, want text containing %q", tc.file, got, tc.want)
		}
	}
	// jd.md of docs-ready exists but is empty: it is returned, not an error.
	jd := decode[fileOut](t, callTool(t, session, "read_application_file", map[string]any{"id": "SWE/docs-ready", "file": "jd"}))
	if strings.TrimSpace(jd.Text) != "" {
		t.Errorf("docs-ready jd = %q, want empty", jd.Text)
	}
	// A file the Application does not have is not_found.
	if got := failureOf(t, callTool(t, session, "read_application_file", map[string]any{"id": "SWE/docs-none", "file": "notes"})); got.Code != mcp.NotFound {
		t.Errorf("missing file: %+v", got)
	}
	// Only the names docs/reference/mcp.md lists are accepted.
	for _, bad := range []string{"meta.yml", "meta", "../meta.yml", "", "out/resume.pdf"} {
		if got := failureOf(t, callTool(t, session, "read_application_file", map[string]any{"id": "SWE/docs-written", "file": bad})); got.Code != mcp.Invalid {
			t.Errorf("file %q: %+v, want invalid", bad, got)
		}
	}
}

func TestFindDuplicatesUsesTheStoreRule(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	byURL := decode[duplicateOut](t, callTool(t, session, "find_duplicates", map[string]any{"url": "https://example.test/shared"}))
	if len(byURL.Duplicates) != 6 {
		t.Errorf("url match = %d, want 6", len(byURL.Duplicates))
	}
	byTitle := decode[duplicateOut](t, callTool(t, session, "find_duplicates", map[string]any{"title": "Engineer #1", "company": "Example"}))
	if len(byTitle.Duplicates) != 6 {
		t.Errorf("title/company match = %d, want 6", len(byTitle.Duplicates))
	}
	if got := failureOf(t, callTool(t, session, "find_duplicates", map[string]any{})); got.Code != mcp.Invalid {
		t.Errorf("no arguments: %+v, want invalid", got)
	}
}

// checkJobsFindings is exactly what the Plugin's check script (since deleted) printed for
// fixtures/workspace.
var checkJobsFindings = []finding{
	{"jobs/SWE/docs-none", "jd.md is empty"},
	{"jobs/SWE/docs-partial", "jd.md is empty"},
	{"jobs/SWE/docs-partial", "same ad URL as jobs/SWE/docs-none"},
	{"jobs/SWE/docs-ready", "jd.md is empty"},
	{"jobs/SWE/docs-ready", "same ad URL as jobs/SWE/docs-none"},
	{"jobs/SWE/docs-resume-only", "jd.md is empty"},
	{"jobs/SWE/docs-resume-only", "same ad URL as jobs/SWE/docs-none"},
	{"jobs/SWE/docs-written", "jd.md is empty"},
	{"jobs/SWE/docs-written", "same ad URL as jobs/SWE/docs-none"},
	{"jobs/SWE/empty", "jd.md is empty"},
	{"jobs/SWE/empty-log", "jd.md is empty"},
	{"jobs/SWE/fern", "jd.md is empty"},
	{"jobs/SWE/malformed", "its record cannot be read: invalid status_log entry or unexpected nesting"},
	{"jobs/SWE/not-an-application", "no meta.yml, so it is not an Application"},
	{"jobs/SWE/orbit", "jd.md is empty"},
	{"jobs/SWE/status-draft", "jd.md is empty but fit is Good: the verdict never saw the ad"},
	{"jobs/SWE/status-interviewing", "jd.md is empty but fit is Good: the verdict never saw the ad"},
	{"jobs/SWE/status-offer", "jd.md is empty but fit is Good: the verdict never saw the ad"},
	{"jobs/SWE/status-rejected", "jd.md is empty but fit is Good: the verdict never saw the ad"},
	{"jobs/SWE/status-withdrawn", "jd.md is empty but fit is Good: the verdict never saw the ad"},
}

// Legacy: check-jobs ran on the fixture's files, broken folders included.
func TestCheckWorkspaceMatchesCheckJobs(t *testing.T) {
	out := decode[checkOut](t, callTool(t, newSession(t, legacyFixtureStore(t), pluginDir(t)), "check_workspace", map[string]any{}))
	if !slices.Equal(out.Findings, checkJobsFindings) {
		t.Errorf("findings = %+v\nwant %+v", out.Findings, checkJobsFindings)
	}
}

// A symlinked jobs/ is a finding naming it, like a symlinked track.
func TestCheckWorkspaceNamesASymlinkedJobsFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	// A Workspace that holds a symlink cannot be imported, so jobs/ is linked after it.
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := os.Symlink(outside, filepath.Join(root, "jobs")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}

	out := decode[checkOut](t, callTool(t, newSession(t, s, ""), "check_workspace", map[string]any{}))

	if want := []finding{{"jobs", "symlink, not read"}}; !slices.Equal(out.Findings, want) {
		t.Errorf("findings = %+v\nwant %+v", out.Findings, want)
	}
}

// TestApplicationIDIsHostile checks that a client-supplied id cannot escape jobs/.
func TestApplicationIDIsHostile(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	for _, id := range []string{
		"", "/etc/passwd", "SWE/../docs-ready", "SWE\\docs-ready", "SWE//docs-ready",
		"SWE/docs-ready/", "docs-ready", "../etc", "..", "SWE/.", "SWE/..",
	} {
		got := failureOf(t, callTool(t, session, "get_application", map[string]any{"id": id}))
		if got.Code != mcp.Invalid {
			t.Errorf("id %q: %+v, want invalid", id, got)
		}
	}
}

// TestSymlinksOutOfTheWorkspaceAreRefused serves a Workspace whose Application folder is a
// symlink leading outside it. A Workspace that holds a symlink cannot be imported, so the
// folder is linked after the import.
func TestSymlinksOutOfTheWorkspaceAreRefused(t *testing.T) {
	t.Parallel()
	const secret = "ZEBRA-SYMLINK-SECRET"
	root := t.TempDir()
	outside := t.TempDir()
	folder := filepath.Join(root, "jobs", "SWE", "escape")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	write(t, filepath.Join(folder, "meta.yml"), "schema: 1\ntitle: Escape\ncompany: X\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-11-01}\n")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	write(t, filepath.Join(outside, "jd.md"), secret)
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, folder); err != nil {
		t.Fatal(err)
	}
	session := newSession(t, s, "")
	for _, id := range []string{"SWE/escape"} {
		result := callTool(t, session, "get_application", map[string]any{"id": id})
		got := failureOf(t, result)
		if got.Code != mcp.Invalid {
			t.Errorf("id %q: %+v, want invalid", id, got)
		}
		if strings.Contains(errorText(t, result), secret) {
			t.Errorf("id %q: the error repeated file contents", id)
		}
	}
}

// TestALinkedFileOutOfTheWorkspaceIsRefused puts a symlink to an outside file inside a
// readable Application folder.
func TestALinkedFileOutOfTheWorkspaceIsRefused(t *testing.T) {
	t.Parallel()
	const secret = "ZEBRA-LINKED-FILE-SECRET"
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs", "SWE", "fine")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	if err := os.WriteFile(filepath.Join(folder, "meta.yml"), []byte("schema: 1\ntitle: Fine\ncompany: Example\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-11-01}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	// A Workspace that holds a symlink cannot be imported, so it is made after.
	if err := os.Symlink(outside, filepath.Join(folder, "notes.md")); err != nil {
		t.Fatal(err)
	}
	result := callTool(t, newSession(t, s, ""), "read_application_file", map[string]any{"id": "SWE/fine", "file": "notes"})
	if got := failureOf(t, result); got.Code != mcp.Invalid {
		t.Errorf("a linked file: %+v, want invalid", got)
	}
	if strings.Contains(errorText(t, result), secret) {
		t.Error("the error repeated the linked file's contents")
	}
}

// TestMalformedMetaIsFlaggedAndQuotesNothing serves a Workspace with one malformed
// record holding a secret and one readable Application.
func TestMalformedMetaIsFlaggedAndQuotesNothing(t *testing.T) {
	t.Parallel()
	const secret = "ZEBRA-MALFORMED-SECRET"
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		folder := filepath.Join(root, "jobs", "SWE", name)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "meta.yml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "jd.md"), []byte("the ad\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(`{"tracks":["SWE"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	write("broken", "schema: 1\ntitle: Broken\ncompany: X\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-11-01}\n")
	write("fine", "schema: 1\ntitle: Fine\ncompany: Example\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-11-01}\n")
	// The import refuses a Fit that is no rating, so the damage is done in the database.
	sqlExec(t, root, "UPDATE applications SET fit='"+secret+"' WHERE folder='jobs/SWE/broken'")

	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	session := newSession(t, s, "")

	listed := callTool(t, session, "list_applications", map[string]any{})
	out := decode[listOut](t, listed)
	if len(out.Applications) != 2 {
		t.Fatalf("list = %d Applications, want 2 (the malformed one must not hide the rest)", len(out.Applications))
	}
	var malformed int
	for _, r := range out.Applications {
		if r.Malformed {
			malformed++
		}
	}
	if malformed != 1 {
		t.Errorf("malformed rows = %d, want 1", malformed)
	}

	got := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": "SWE/broken"}))
	if !got.Malformed {
		t.Errorf("get_application = %+v, want malformed", got)
	}

	check := callTool(t, session, "check_workspace", map[string]any{})
	for _, result := range []*sdk.CallToolResult{listed, check} {
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Errorf("a result repeated the malformed file's contents: %s", raw)
		}
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Errorf("get_application repeated the malformed file's contents: %s", raw)
	}
}

func TestSettingsResourceIncludesTitleExclusions(t *testing.T) {
	t.Parallel()
	session, _ := blankWorkspace(t, `{"tracks":["SWE"],"search_rules":{"exclude_titles":["Lead","Staff Engineer"]}}`)
	var got struct {
		Rules struct {
			ExcludeTitles []string `json:"exclude_titles"`
		} `json:"search_rules"`
	}
	if err := json.Unmarshal([]byte(readResource(t, session, "rolecall://settings")), &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Rules.ExcludeTitles, []string{"Lead", "Staff Engineer"}) {
		t.Errorf("exclude_titles = %q", got.Rules.ExcludeTitles)
	}
}

func TestResourcesAreListedAndRead(t *testing.T) {
	t.Parallel()
	session := fixtureSession(t)
	listed, err := session.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var uris []string
	for _, r := range listed.Resources {
		uris = append(uris, r.URI)
	}
	for _, want := range []string{"rolecall://profile", "rolecall://profile/form-answers", "rolecall://writing-rules", "rolecall://settings"} {
		if !slices.Contains(uris, want) {
			t.Errorf("resource %s is not listed (%v)", want, uris)
		}
	}

	profile := readResource(t, session, "rolecall://profile")
	if !strings.Contains(profile, "profile/master-profile.md") || !strings.Contains(profile, "Alex Quinn") {
		t.Errorf("profile = %s", profile)
	}

	rules := readResource(t, session, "rolecall://writing-rules")
	if !strings.Contains(rules, "writing") {
		t.Errorf("writing-rules = %q", rules)
	}

	settings := readResource(t, session, "rolecall://settings")
	for _, want := range []string{`"tracks":["SWE","Platform"]`, `"places":["Australia"]`, `"max_posting_age_days":30`, `"linkedin":100`} {
		if !strings.Contains(settings, want) {
			t.Errorf("settings = %s, want %s", settings, want)
		}
	}
}

// formAnswersSession serves a Workspace whose form-answers.yml is text.
func formAnswersSession(t *testing.T, text string) (*sdk.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "profile"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "profile", "form-answers.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return newSession(t, s, ""), root
}

// TestFormAnswersResource reads a clean file as checked answers with no warnings, and
// reports a missing one as not_found.
func TestFormAnswersResource(t *testing.T) {
	t.Parallel()
	session, _ := formAnswersSession(t, "schema: 1\nidentity: {legal_first: Alex}\nwork_rights: {needs_sponsorship: true}\n")
	got := readResource(t, session, "rolecall://profile/form-answers")
	want := `{"answers":{"identity":{"legal_first":"Alex"},"schema":1,"unknown_policy":"ask","work_rights":{"needs_sponsorship":true}},"warnings":[]}`
	if got != want {
		t.Errorf("form-answers = %s, want %s", got, want)
	}

	empty := t.TempDir()
	write(t, filepath.Join(empty, "workspace.json"), `{"tracks":["SWE"]}`)
	es, err := store.OpenWorkspace(empty)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = es.Close() })
	_, err = newSession(t, es, "").ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "rolecall://profile/form-answers"})
	if err == nil || !strings.Contains(err.Error(), "profile/form-answers.yml: does not exist") {
		t.Errorf("missing form-answers: err = %v, want one naming the path", err)
	}
	wantResourceErrorCode(t, err, "not_found")
}

// An unknown key is reported in warnings, naming its line, and left out of the answers.
func TestFormAnswersResourceWarnsAboutAnUnknownKey(t *testing.T) {
	t.Parallel()
	session, _ := formAnswersSession(t, "identity: {legal_first: Alex}\nnickname: Al\n")

	got := readResource(t, session, "rolecall://profile/form-answers")

	if !strings.Contains(got, `"warnings":[{"line":2,"message":"unknown key nickname ignored"}]`) || strings.Contains(got, "Al\"") {
		t.Errorf("form-answers = %s, want a warning for line 2 and no nickname answer", got)
	}
}

// A broken file is a malformed error naming the path and line, and never quotes the file.
func TestFormAnswersResourceRefusesABrokenFileWithoutQuotingIt(t *testing.T) {
	t.Parallel()
	session, root := formAnswersSession(t, "identity: {legal_first: Alex}\nconsents: {privacy_statement: accept}\n")
	// The import refuses an answer outside its values, so the damage is done in the database.
	sqlExec(t, root, "UPDATE profile_sections SET content='consents: {privacy_statement: sure-thing}'||char(10) WHERE document='form-answers.yml' AND position=1")

	_, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "rolecall://profile/form-answers"})

	if err == nil || !strings.Contains(err.Error(), "profile/form-answers.yml: line 2: consents.privacy_statement must be accept or decline") {
		t.Fatalf("err = %v, want one naming the path, line and key", err)
	}
	for _, secret := range []string{"sure-thing", "Alex"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("err = %q quotes %q from the file", err, secret)
		}
	}
	wantResourceErrorCode(t, err, "malformed")
}

// wantResourceErrorCode checks a failed resource read carries docs/reference/mcp.md's code where a
// client can read it: in the error's data, and at the start of its message.
func wantResourceErrorCode(t *testing.T, err error, code string) {
	t.Helper()
	var rpc *jsonrpc.Error
	if !errors.As(err, &rpc) {
		t.Fatalf("err = %T %v, want a JSON-RPC error", err, err)
	}
	var data struct {
		Code string `json:"code"`
	}
	if jerr := json.Unmarshal(rpc.Data, &data); jerr != nil || data.Code != code {
		t.Errorf("error data = %s, want {\"code\":%q}", rpc.Data, code)
	}
	if !strings.HasPrefix(rpc.Message, code+": ") {
		t.Errorf("error message = %q, want it to start with %q", rpc.Message, code+": ")
	}
}

func TestWritingRulesWithoutAPluginIsAClearError(t *testing.T) {
	t.Parallel()
	_, err := newSession(t, fixtureStore(t), "").ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "rolecall://writing-rules"})
	if err == nil || !strings.Contains(err.Error(), "Plugin") {
		t.Errorf("err = %v, want one saying the Plugin is missing", err)
	}
}

func readResource(t *testing.T, session *sdk.ClientSession, uri string) string {
	t.Helper()
	result, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(result.Contents) != 1 {
		t.Fatalf("read %s: %d contents", uri, len(result.Contents))
	}
	return result.Contents[0].Text
}

// TestReadsChangeNothing calls every tool and resource and checks the Workspace is
// byte-for-byte the same afterwards.
func TestReadsChangeNothing(t *testing.T) {
	before := snapshot(t, fixtures)
	session := fixtureSession(t)

	for _, call := range []struct {
		name string
		args any
	}{
		{"list_applications", map[string]any{}},
		{"get_application", map[string]any{"id": "SWE/docs-written"}},
		{"read_application_file", map[string]any{"id": "SWE/docs-written", "file": "gaps"}},
		{"find_duplicates", map[string]any{"url": "https://example.test/shared"}},
		{"check_workspace", map[string]any{}},
	} {
		callTool(t, session, call.name, call.args)
	}
	for _, uri := range []string{"rolecall://profile", "rolecall://writing-rules", "rolecall://settings"} {
		readResource(t, session, uri)
	}
	// A resource that fails must change nothing either.
	_, _ = session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "rolecall://profile/form-answers"})

	if after := snapshot(t, fixtures); !equalSnapshots(before, after) {
		t.Errorf("the Workspace changed: before %d files, after %d", len(before), len(after))
	}
}

// snapshot is every regular file under root, by path, with its bytes.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() == lockFile {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equalSnapshots(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, body := range a {
		if b[path] != body {
			return false
		}
	}
	return true
}

// TestReadToolsOverStdio runs the built binary over real stdio and calls every tool and
// resource once, checking stdout carries only protocol messages.
func TestReadToolsOverStdio(t *testing.T) {
	t.Parallel()
	bin := binary(t)
	workspace := commandWorkspace(t)
	session, closeSession := stdioSession(t, bin, workspace)
	defer closeSession()

	for _, name := range []string{"list_applications", "check_workspace"} {
		if result := callTool(t, session, name, map[string]any{}); result.IsError {
			t.Errorf("%s over stdio: %s", name, errorText(t, result))
		}
	}
	if result := callTool(t, session, "get_application", map[string]any{"id": "SWE/lead-contract"}); result.IsError {
		t.Errorf("get_application over stdio: %s", errorText(t, result))
	}
	if result := callTool(t, session, "read_application_file", map[string]any{"id": "SWE/lead-contract", "file": "jd"}); result.IsError {
		t.Errorf("read_application_file over stdio: %s", errorText(t, result))
	}
	if result := callTool(t, session, "find_duplicates", map[string]any{"url": "https://example.test/shared"}); result.IsError {
		t.Errorf("find_duplicates over stdio: %s", errorText(t, result))
	}
	for _, uri := range []string{"rolecall://profile", "rolecall://writing-rules", "rolecall://settings"} {
		if _, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri}); err != nil {
			t.Errorf("%s over stdio: %v", uri, err)
		}
	}
}

// stdioSession starts the built binary as an MCP server over stdio, with the repo's
// Plugin in the environment so the writing-rules resource resolves.
func stdioSession(t *testing.T, bin, workspace string) (*sdk.ClientSession, func()) {
	t.Helper()
	cmd := command(t.Context(), t, bin, "", "--dir", workspace)
	cmd.Env = append(cmd.Env, "ROLECALL_PLUGIN="+pluginDir(t))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.IOTransport{Reader: stdout, Writer: stdin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return session, func() {
		_ = session.Close()
		_ = stdin.Close()
		_ = cmd.Wait()
	}
}
