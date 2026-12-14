package mcp_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// workspaceCopy is a writable copy of the fixture Workspace, served to a client.
func workspaceCopy(t *testing.T) (*sdk.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixtures)); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return newSession(t, s, ""), root
}

func inJobs(root string, parts ...string) string {
	return filepath.Join(append([]string{root, "jobs"}, parts...)...)
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tree is every file and folder under dir with what it holds, to show that nothing changed.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out[path] = d.Type().String()
		if d.Type().IsRegular() {
			out[path] = read(t, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// refuses calls a tool that must fail with code and change nothing under root.
func refuses(t *testing.T, session *sdk.ClientSession, root, tool string, args map[string]any, code mcp.Code) failure {
	t.Helper()
	before := tree(t, root)
	got := failureOf(t, callTool(t, session, tool, args))
	if got.Code != code || got.Message == "" {
		t.Errorf("%s %v = %s %q, want %s", tool, args, got.Code, got.Message, code)
	}
	if !maps.Equal(before, tree(t, root)) {
		t.Errorf("%s %v was refused but changed the Workspace", tool, args)
	}
	return got
}

// newLead is a capture_lead call that works, with changes over it.
func newLead(changes map[string]any) map[string]any {
	args := map[string]any{
		"title": "Backend Engineer", "company": "Acme", "track": "SWE", "url": "https://example.test/acme/4821",
		"jd_markdown": "# Backend Engineer\n\nBuild services.", "jd_completeness": "full",
	}
	maps.Copy(args, changes)
	return args
}

var backticked = regexp.MustCompile("`([a-z_*]+)`")

func names(cell string) []string {
	var out []string
	for _, m := range backticked.FindAllStringSubmatch(cell, -1) {
		out = append(out, m[1])
	}
	return out
}

// schemaKeys are the meta.yml keys of SCHEMA.md's Keys table, and of those the ones its
// Agent row says an agent may write.
func schemaKeys(t *testing.T) (all, agent []string) {
	t.Helper()
	text := read(t, "../../../SCHEMA.md")
	_, table, ok := strings.Cut(text, "\n### Keys\n")
	if !ok {
		t.Fatal("SCHEMA.md has no Keys table")
	}
	table, _, _ = strings.Cut(strings.TrimSpace(table), "\n\n")
	for _, line := range strings.Split(table, "\n") {
		all = append(all, names(strings.Split(line, "|")[1])...)
	}
	_, row, ok := strings.Cut(text, "\n| Agent (skills) |")
	if !ok {
		t.Fatal("SCHEMA.md has no Agent row")
	}
	for _, name := range names(strings.Split(row, "|")[0]) {
		prefix, family := strings.CutSuffix(name, "*")
		for _, key := range all {
			if key == name || family && strings.HasPrefix(key, prefix) {
				agent = append(agent, key)
			}
		}
	}
	return all, agent
}

// storeKeys are the meta.yml keys internal/store names: its key… constants.
func storeKeys(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../store/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, name := range spec.Names {
				if !strings.HasPrefix(name.Name, "key") || i >= len(spec.Values) {
					continue
				}
				if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					value, _ := strconv.Unquote(lit.Value)
					out = append(out, value)
				}
			}
			return true
		})
	}
	return out
}

// agentValues is one good value for every key the Agent row grants, as JSON gives it, and
// the line it becomes.
var agentValues = map[string]struct {
	value any
	line  string
}{
	"title":            {"Staff Engineer", `title: "Staff Engineer"`},
	"company":          {"Acme", `company: "Acme"`},
	"track":            {"Platform", `track: "Platform"`},
	"url":              {"https://example.test/acme/1", `url: "https://example.test/acme/1"`},
	"aggregator_url":   {"https://example.test/listing/1", `aggregator_url: "https://example.test/listing/1"`},
	"closes":           {"2026-12-31", `closes: "2026-12-31"`},
	"resume_only":      {true, `resume_only: "true"`},
	"posted":           {"2026-12-01", `posted: "2026-12-01"`},
	"posted_label":     {"14d ago", `posted_label: "14d ago"`},
	"applicants":       {12, `applicants: "12"`},
	"source":           {"linkedin", `source: "linkedin"`},
	"salary_expected":  {160_000, `salary_expected: "160000"`},
	"salary_basis":     {"incl_super", `salary_basis: "incl_super"`},
	"salary_stated_as": {"$150k - $160k", `salary_stated_as: "$150k - $160k"`},
}

func TestUpdateWritesOnlyTheAgentRowsKeys(t *testing.T) {
	session, root := workspaceCopy(t)
	all, agent := schemaKeys(t)
	// Guards on the reading itself: an empty list would prove nothing.
	if len(all) < 35 || !slices.Contains(all, "status_log") || !slices.Contains(all, "pay_max") ||
		!slices.Contains(agent, "salary_basis") || slices.Contains(agent, "status_log") {
		t.Fatalf("SCHEMA.md read as keys %v, agent %v", all, agent)
	}
	stored := storeKeys(t)
	if len(stored) < 30 || !slices.Contains(stored, "close_reason") {
		t.Fatalf("store keys read as %v", stored)
	}

	every := slices.Concat(all, stored, []string{"status", "a_key_added_tomorrow", "Title", "title: x\nstatus_log", ""})
	slices.Sort(every)
	for _, key := range slices.Compact(every) {
		granted := slices.Contains(agent, key) && key != "fit" // set_fit's: it checks there is an ad
		sample, known := agentValues[key]
		if known != granted {
			t.Errorf("%q: the Agent row grants it = %v, but agentValues has it = %v", key, granted, known)
		}
		if granted {
			out := decode[struct {
				Updated []string `json:"updated"`
			}](t, callTool(t, session, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{key: sample.value}}))
			if !slices.Equal(out.Updated, []string{key}) || !strings.Contains(read(t, inJobs(root, "SWE/fern/meta.yml")), sample.line+"\n") {
				t.Errorf("%s: updated %v, want the line %s", key, out.Updated, sample.line)
			}
			continue
		}
		for _, value := range []any{"x", nil, true, 1} {
			refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{key: value}}, mcp.Refused)
		}
		// One forbidden key refuses the good ones beside it too.
		refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{"title": "Changed", key: "x"}}, mcp.Refused)
	}
}

func TestNoToolButMoveAppendsAStatus(t *testing.T) {
	session, root := workspaceCopy(t)
	for _, status := range store.Statuses {
		entry := []any{map[string]any{"status": status, "at": "2026-12-14T00:00:00Z"}}
		for key, value := range map[string]any{"status_log": entry, "status": status} {
			got := refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{key: value}}, mcp.Refused)
			if !strings.Contains(got.Message, "move_application") {
				t.Errorf("%s: %q does not name the tool to use", key, got.Message)
			}
			refuses(t, session, root, "capture_lead", newLead(map[string]any{key: value}), mcp.Invalid)
		}
	}
}

func TestOnlyALeadOrDraftIsDismissed(t *testing.T) {
	session, root := workspaceCopy(t)
	for id, allowed := range map[string]bool{
		"SWE/fern": true, "SWE/status-draft": true, "SWE/orbit": false, "SWE/status-interviewing": false, "SWE/status-offer": false,
		"SWE/status-rejected": false, "SWE/status-withdrawn": false, "SWE/status-dismissed": false,
	} {
		args := map[string]any{"id": id, "status": "Dismissed", "force": true}
		if !allowed {
			refuses(t, session, root, "move_application", args, mcp.Refused)
			continue
		}
		if out := decode[moveOut](t, callTool(t, session, "move_application", args)); !out.Moved || currentStatus(t, session, id) != "Dismissed" {
			t.Errorf("%s: %+v, want it Dismissed", id, out)
		}
	}
}

func TestWriteToolsSayWhatTheyDo(t *testing.T) {
	session, _ := workspaceCopy(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tool := range listed.Tools {
		if a := tool.Annotations; !a.ReadOnlyHint {
			got[tool.Name] = fmt.Sprintf("idempotent=%v destructive=%v", a.IdempotentHint, *a.DestructiveHint)
		}
	}
	for name, want := range map[string]string{
		"capture_lead":       "idempotent=false destructive=false",
		"update_application": "idempotent=true destructive=false",
		"set_fit":            "idempotent=true destructive=false",
		"write_document":     "idempotent=true destructive=false",
		"move_application":   "idempotent=false destructive=true",
	} {
		if got[name] != want {
			t.Errorf("%s: %s, want %s", name, got[name], want)
		}
	}
}

func TestUpdatePatchesAndKeepsEveryOtherByte(t *testing.T) {
	session, root := workspaceCopy(t)
	meta := inJobs(root, "SWE/fern/meta.yml")
	text := "schema: 1\ntitle: Platform Engineer  # as advertised\ncompany: Fern Systems\ntrack: Platform\ncustom_key:  kept \napplied: 2026-01-01\nposted: 2026-09-04\n# a note\nstatus_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n"
	write(t, meta, text)
	callOK(t, session, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{"title": "Lead \"SRE\"\n\x1b[31m", "posted": nil, "closes": "2026-12-31"}})
	want := strings.NewReplacer("title: Platform Engineer ", `title: "Lead \"SRE\" [31m" `, "posted: 2026-09-04", `posted: ""`, "status_log:", "closes: \"2026-12-31\"\nstatus_log:").Replace(text)
	if got := read(t, meta); got != want {
		t.Errorf("meta.yml = %s\nwant %s", got, want)
	}
}

func TestUpdateRefusesValuesAKeyDoesNotTake(t *testing.T) {
	session, root := workspaceCopy(t)
	for key, bad := range map[string][]any{
		"title": {"", "  ", "\u200b", nil, 7}, "company": {"", nil}, "track": {"", "Nursing", "../SWE", nil},
		"url":    {"javascript:alert(1)", "file:///etc/passwd", "example.test/1", "https://", " https://example.test/1", 3},
		"closes": {"31/12/2026", "2026-02-30", "tomorrow", 20_261_231}, "posted": {"14d ago"},
		"resume_only": {"true", nil, 1}, "applicants": {-1, 1.5, "12", 1e300}, "salary_expected": {-1, "160k", 1e300}, "salary_basis": {"gross", 1},
		"source": {[]string{"linkedin"}}, "posted_label": {map[string]any{"a": 1}},
	} {
		for _, value := range bad {
			got := refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{key: value}}, mcp.Invalid)
			if !strings.Contains(got.Message, key) {
				t.Errorf("%s = %v: %q does not name the key", key, value, got.Message)
			}
		}
	}
	refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{}}, mcp.Invalid)
}

func TestCaptureLeadCreatesTheFolder(t *testing.T) {
	session, root := workspaceCopy(t)
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
		"title": "Backend Engineer\n(Remote)", "closes": "2026-12-31", "posted": "2026-12-10", "applicants": 0, "source": "greenhouse", "recruiter": "Wattle Talent",
		"employment_type": "contract", "term_months": 6, "pay_min": 95.5, "pay_unit": "hour", "currency": "AUD", "search_query": "backend",
	})))
	if !regexp.MustCompile(`^SWE/acme-backend-engineer-remote-\d{4}-\d{2}-\d{2}$`).MatchString(out.ID) || len(out.Warnings) != 0 {
		t.Fatalf("capture = %+v", out)
	}
	meta := read(t, inJobs(root, out.ID, "meta.yml"))
	want := regexp.MustCompile(`^schema: 1
title: "Backend Engineer \(Remote\)"
company: "Acme"
track: "SWE"
url: "https://example.test/acme/4821"
closes: "2026-12-31"
posted: "2026-12-10"
applicants: "0"
source: "greenhouse"
recruiter: "Wattle Talent"
employment_type: "contract"
term_months: "6"
pay_min: "95.5"
pay_unit: "hour"
currency: "AUD"
jd_completeness: "full"
added_by: "agent"
search_query: "backend"
status_log:
  - \{status: Lead, at: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z\}
$`)
	if !want.MatchString(meta) {
		t.Errorf("meta.yml = %s", meta)
	}
	if jd := read(t, inJobs(root, out.ID, "jd.md")); jd != "# Backend Engineer\n\nBuild services.\n" {
		t.Errorf("jd.md = %q", jd)
	}
	for _, path := range []string{"", "meta.yml", "jd.md"} {
		if info, err := os.Stat(inJobs(root, out.ID, path)); err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%q is not private: %v, %v", path, info, err)
		}
	}
}

func TestCaptureLeadRefusesALikelyDuplicate(t *testing.T) {
	session, root := workspaceCopy(t)
	ad := strings.Repeat("Build and run the services behind our hosting platform. ", 10)
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"jd_markdown": ad})))
	for name, changes := range map[string]map[string]any{
		"same url":                {"title": "Other", "company": "Other", "url": "http://www.example.test/acme/4821/?utm_source=x"},
		"same title and employer": {"company": "Acme Pty Ltd", "title": "The Backend Engineer (Sydney)", "url": "https://example.test/other/9999"},
		"same ad text":            {"title": "Other", "company": "Other", "url": "https://example.test/other/9999", "jd_markdown": strings.ToUpper(ad)},
	} {
		if got := refuses(t, session, root, "capture_lead", newLead(changes), mcp.Refused); !strings.Contains(got.Message, first.ID) {
			t.Errorf("%s: %q does not name %s", name, got.Message, first.ID)
		}
	}
}

func TestCaptureLeadWarnsAboutASearchPage(t *testing.T) {
	session, _ := workspaceCopy(t)
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"url": "https://example.test/jobs/search?q=engineer"})))
	if out.ID == "" || len(out.Warnings) != 1 {
		t.Errorf("capture = %+v, want it saved with one warning", out)
	}
}

func TestCaptureLeadStaysInsideJobs(t *testing.T) {
	session, root := workspaceCopy(t)
	for name, args := range map[string]map[string]any{
		"a parent track": newLead(map[string]any{"track": "../profile"}), "an absolute track": newLead(map[string]any{"track": "/tmp"}),
		"the archive": newLead(map[string]any{"track": "_archive"}), "an unlisted track": newLead(map[string]any{"track": "Nursing"}),
		"no title": newLead(map[string]any{"title": " "}), "no company": newLead(map[string]any{"company": "\u200b"}),
		"no ad": newLead(map[string]any{"jd_markdown": " \n"}), "no completeness": newLead(map[string]any{"jd_completeness": ""}),
		"an odd completeness": newLead(map[string]any{"jd_completeness": "most"}), "a script url": newLead(map[string]any{"url": "javascript:alert(1)"}),
		"a zero term": newLead(map[string]any{"term_months": 0}), "a currency in words": newLead(map[string]any{"currency": "dollars"}),
		"its own added_by": newLead(map[string]any{"added_by": "owner"}), "a fit": newLead(map[string]any{"fit": "Strong"}),
		"a dismissal": newLead(map[string]any{"filter_reason": "expired"}),
	} {
		t.Run(name, func(t *testing.T) { refuses(t, session, root, "capture_lead", args, mcp.Invalid) })
	}
	// A title and company that look like paths only ever name a folder of the Track.
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"title": "../../../etc/passwd", "company": "/root/\\.."})))
	if !strings.HasPrefix(out.ID, "SWE/root-etc-passwd-") {
		t.Errorf("id = %q", out.ID)
	}

	// With no Tracks yet any plain name will do, but not one jobs/ uses for something else.
	write(t, filepath.Join(root, "workspace.json"), `{"schema": 1}`)
	for _, track := range []string{"..", ".", "a/b", `a\b`, "_archive", "_Archive", "manual-sweeps", ".git", "/"} {
		refuses(t, session, root, "capture_lead", newLead(map[string]any{"track": track}), mcp.Invalid)
	}
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"track": "Nursing", "title": "Nurse", "url": "https://example.test/ward/1"})))
	if !strings.HasPrefix(first.ID, "Nursing/") {
		t.Errorf("id = %q", first.ID)
	}
}

func TestSetFitSavesTheReasoningAndTheFit(t *testing.T) {
	session, root := workspaceCopy(t)
	callOK(t, session, "set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "Marginal", "reasoning_markdown": "Close.\n\n## Gaps\n- Go\n"})
	if got := read(t, inJobs(root, "SWE/lead-contract/fit.md")); got != "Close.\n\n## Gaps\n- Go\n" {
		t.Errorf("fit.md = %q", got)
	}
	if meta := read(t, inJobs(root, "SWE/lead-contract/meta.yml")); !strings.Contains(meta, "\nfit: \"Marginal\"\nstatus_log:") {
		t.Errorf("meta.yml = %s", meta)
	}
	// fern's jd.md is blank: there is no ad to judge.
	got := refuses(t, session, root, "set_fit", map[string]any{"id": "SWE/fern", "fit": "Good", "reasoning_markdown": "Fine."}, mcp.Refused)
	if !strings.Contains(got.Message, "jd.md") {
		t.Errorf("message = %q", got.Message)
	}
	refuses(t, session, root, "set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "Great", "reasoning_markdown": "x"}, mcp.Invalid)
	refuses(t, session, root, "set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "", "reasoning_markdown": "x"}, mcp.Invalid)
	refuses(t, session, root, "set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "Good", "reasoning_markdown": " "}, mcp.Invalid)
}

func TestWriteDocumentTakesOnlyItsKinds(t *testing.T) {
	session, root := workspaceCopy(t)
	for kind, file := range map[string]string{"resume": "resume.md", "cover-letter": "cover-letter.md", "gaps": "gaps.md",
		"follow-up": "follow-up.md", "prep": "prep.md", "answers": "answers.md"} {
		callOK(t, session, "write_document", map[string]any{"id": "SWE/fern", "kind": kind, "markdown": "# " + kind})
		if got := read(t, inJobs(root, "SWE/fern", file)); got != "# "+kind+"\n" {
			t.Errorf("%s = %q", file, got)
		}
	}
	if got := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": "SWE/fern"})); got.Documents.Steps != "2/4" {
		t.Errorf("documents = %+v, want both Written", got.Documents)
	}
	for kind, code := range map[string]mcp.Code{"jd": mcp.Refused, "notes": mcp.Refused, "fit": mcp.Refused,
		"meta": mcp.Invalid, "meta.yml": mcp.Invalid, "../fern/meta.yml": mcp.Invalid, "resume.md": mcp.Invalid, "": mcp.Invalid} {
		refuses(t, session, root, "write_document", map[string]any{"id": "SWE/fern", "kind": kind, "markdown": "x"}, code)
	}
	refuses(t, session, root, "write_document", map[string]any{"id": "SWE/fern", "kind": "resume", "markdown": "\n \n"}, mcp.Invalid)
}

type captureOut struct {
	ID       string   `json:"id"`
	Warnings []string `json:"warnings"`
}

type moveOut struct {
	Moved     bool   `json:"moved"`
	SentSaved bool   `json:"sent_saved"`
	Warning   string `json:"warning"`
}

func callOK(t *testing.T, session *sdk.ClientSession, tool string, args map[string]any) {
	t.Helper()
	if result := callTool(t, session, tool, args); result.IsError {
		t.Fatalf("%s %v: %s", tool, args, errorText(t, result))
	}
}

func currentStatus(t *testing.T, session *sdk.ClientSession, id string) string {
	t.Helper()
	log := decode[getOut](t, callTool(t, session, "get_application", map[string]any{"id": id})).StatusLog
	if len(log) == 0 {
		return store.StatusLead
	}
	return log[len(log)-1].Status
}

func TestMoveToAppliedFreezesWhatWasSent(t *testing.T) {
	session, root := workspaceCopy(t)
	got := refuses(t, session, root, "move_application", map[string]any{"id": "SWE/status-draft", "status": "Applied"}, mcp.Refused)
	if !strings.Contains(got.Message, "Resume PDF not built") {
		t.Errorf("message = %q, want what is not built", got.Message)
	}
	out := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "SWE/status-draft", "status": "Applied", "force": true, "application_id": "ACME-4821"}))
	if !out.Moved || !out.SentSaved || out.Warning != "" || currentStatus(t, session, "SWE/status-draft") != "Applied" {
		t.Errorf("move = %+v", out)
	}
	if manifest := read(t, inJobs(root, "SWE/status-draft/sent/manifest.yml")); !strings.Contains(manifest, `application_id: "ACME-4821"`) {
		t.Errorf("manifest = %s", manifest)
	}
	again := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "SWE/status-draft", "status": "Applied", "force": true}))
	if again.Moved || again.SentSaved {
		t.Errorf("a repeat = %+v, want nothing written", again)
	}
	// docs-ready is Ready and already has a sent/: it is kept, and an id has nowhere to go.
	refuses(t, session, root, "move_application", map[string]any{"id": "SWE/docs-ready", "status": "Applied", "application_id": "X-1"}, mcp.Refused)
	kept := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "SWE/docs-ready", "status": "Applied"}))
	if !kept.Moved || kept.SentSaved || kept.Warning == "" {
		t.Errorf("move with a sent/ = %+v, want a warning", kept)
	}
	refuses(t, session, root, "move_application", map[string]any{"id": "SWE/fern", "status": "Draft", "application_id": "X-1"}, mcp.Invalid)
	refuses(t, session, root, "move_application", map[string]any{"id": "SWE/fern", "status": "Hired"}, mcp.Invalid)
}

// writeCalls is one good call of every tool that takes an id.
func writeCalls(id string) map[string]map[string]any {
	return map[string]map[string]any{
		"update_application": {"id": id, "fields": map[string]any{"title": "Changed"}},
		"set_fit":            {"id": id, "fit": "Good", "reasoning_markdown": "x"},
		"write_document":     {"id": id, "kind": "resume", "markdown": "x"},
		"move_application":   {"id": id, "status": "Applied", "force": true},
	}
}

func TestWritesCheckTheID(t *testing.T) {
	session, root := workspaceCopy(t)
	for id, code := range map[string]mcp.Code{
		"": mcp.Invalid, "SWE": mcp.Invalid, "../profile": mcp.Invalid, "SWE/..": mcp.Invalid, "SWE/../..": mcp.Invalid, "/SWE/orbit": mcp.Invalid,
		`SWE\orbit`: mcp.Invalid, "SWE/orbit/sent": mcp.Invalid, "SWE/nope": mcp.NotFound, "SWE/not-an-application": mcp.NotFound,
		"SWE/malformed": mcp.Malformed, "_archive/old": mcp.Refused,
	} {
		for tool, args := range writeCalls(id) {
			refuses(t, session, root, tool, args, code)
		}
	}
}

func TestWritesNeverFollowASymlink(t *testing.T) {
	session, root := workspaceCopy(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "meta.yml"), read(t, inJobs(root, "SWE/status-draft/meta.yml")))
	write(t, filepath.Join(outside, "secret.md"), secret)
	write(t, filepath.Join(outside, "Owner Resume.pdf"), secret)
	link := func(to, at string) {
		t.Helper()
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	link(outside, inJobs(root, "SWE/linked-out"))
	link(inJobs(root, "SWE/orbit"), inJobs(root, "SWE/linked-in"))
	link(inJobs(root, "SWE"), inJobs(root, "Linked"))
	link(inJobs(root, "_archive/old"), inJobs(root, "SWE/linked-archive"))
	for id, code := range map[string]mcp.Code{"SWE/linked-out": mcp.Invalid, "SWE/linked-in": mcp.Refused, "Linked/orbit": mcp.Refused, "SWE/linked-archive": mcp.Refused} {
		for tool, args := range writeCalls(id) {
			refuses(t, session, root, tool, args, code)
		}
	}

	// One file or folder of a real Application that is a symlink.
	draft := inJobs(root, "SWE/status-draft")
	meta := read(t, filepath.Join(draft, "meta.yml"))
	write(t, filepath.Join(draft, "jd.md"), "The ad.\n")
	for _, to := range []struct {
		path string
		code mcp.Code
	}{{filepath.Join(outside, "secret.md"), mcp.Invalid}, {filepath.Join(root, "profile/projects.md"), mcp.Refused}, {filepath.Join(outside, "new.md"), mcp.Refused}} {
		for _, file := range []string{"resume.md", "fit.md"} {
			os.Remove(filepath.Join(draft, file))
			link(to.path, filepath.Join(draft, file))
		}
		refuses(t, session, root, "write_document", writeCalls("SWE/status-draft")["write_document"], to.code)
		refuses(t, session, root, "set_fit", writeCalls("SWE/status-draft")["set_fit"], to.code)
	}
	link(outside, filepath.Join(draft, "out"))
	refuses(t, session, root, "move_application", writeCalls("SWE/status-draft")["move_application"], mcp.Invalid)
	write(t, filepath.Join(root, "other.yml"), meta)
	os.Remove(filepath.Join(draft, "meta.yml"))
	link(filepath.Join(root, "other.yml"), filepath.Join(draft, "meta.yml"))
	for tool, args := range writeCalls("SWE/status-draft") {
		refuses(t, session, root, tool, args, mcp.Refused)
	}

	// The Track folder a new Lead goes into, and jobs/ itself.
	link(outside, inJobs(root, "Platform"))
	refuses(t, session, root, "capture_lead", newLead(map[string]any{"track": "Platform"}), mcp.Invalid)
	if err := os.Rename(filepath.Join(root, "jobs"), filepath.Join(outside, "jobs")); err != nil {
		t.Fatal(err)
	}
	link(filepath.Join(outside, "jobs"), filepath.Join(root, "jobs"))
	before := tree(t, outside)
	refuses(t, session, root, "capture_lead", newLead(nil), mcp.Invalid)
	refuses(t, session, root, "update_application", writeCalls("SWE/orbit")["update_application"], mcp.Invalid)
	if !maps.Equal(before, tree(t, outside)) || read(t, filepath.Join(outside, "secret.md")) != secret {
		t.Error("something outside the Workspace changed")
	}
}

func TestWriteErrorsNamePathsNotContents(t *testing.T) {
	session, root := workspaceCopy(t)
	meta := inJobs(root, "SWE/fern/meta.yml")
	write(t, meta, "title: x\nfit: "+secret+"\n")
	for tool, args := range writeCalls("SWE/fern") {
		if got := refuses(t, session, root, tool, args, mcp.Malformed); got.Message != meta+": line 2 cannot be read" {
			t.Errorf("%s: %q", tool, got.Message)
		}
	}
	write(t, filepath.Join(root, "workspace.json"), `{"tracks": `+secret)
	if got := refuses(t, session, root, "capture_lead", newLead(nil), mcp.Malformed); !strings.Contains(got.Message, "workspace.json") || strings.Contains(got.Message, secret) {
		t.Errorf("message = %q", got.Message)
	}
	// Only a Track needs workspace.json, so nothing else is held up by it.
	callOK(t, session, "update_application", map[string]any{"id": "SWE/orbit", "fields": map[string]any{"source": "seek"}})
}

// busyFS has another program change meta.yml just before every publication.
type busyFS struct{ meta string }
type busyFile struct {
	*os.File
	meta string
}

func (f busyFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	file, err := os.CreateTemp(dir, pattern)
	return busyFile{file, f.meta}, err
}
func (busyFS) Rename(a, b string) error                  { return os.Rename(a, b) }
func (busyFS) Remove(p string) error                     { return os.Remove(p) }
func (busyFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (busyFS) Mkdir(p string, mode os.FileMode) error    { return os.Mkdir(p, mode) }
func (busyFS) RemoveAll(p string) error                  { return os.RemoveAll(p) }
func (busyFS) SyncDir(string) error                      { return nil }
func (f busyFile) Sync() error {
	b, err := os.ReadFile(f.meta)
	if err != nil {
		return err
	}
	return os.WriteFile(f.meta, append(b, "# touched\n"...), 0o600)
}

func TestAChangeByAnotherProgramIsNamed(t *testing.T) {
	_, root := workspaceCopy(t)
	s, err := store.OpenWithFileSystem(root, busyFS{inJobs(root, "SWE/fern/meta.yml")})
	if err != nil {
		t.Fatal(err)
	}
	session := newSession(t, s, "")
	for tool, args := range map[string]map[string]any{
		"update_application": {"id": "SWE/fern", "fields": map[string]any{"title": "Changed"}},
		"move_application":   {"id": "SWE/fern", "status": "Draft"},
	} {
		got := failureOf(t, callTool(t, session, tool, args))
		if got.Code != mcp.Refused || !strings.Contains(got.Message, "SWE/fern") || !strings.Contains(got.Message, "retry") {
			t.Errorf("%s = %s %q, want refused, naming the folder and to retry", tool, got.Code, got.Message)
		}
	}
	if strings.Contains(read(t, inJobs(root, "SWE/fern/meta.yml")), "Changed") {
		t.Error("the change was written anyway")
	}
}

// The SDK runs a session's calls at once, so a burst must come out as if made in turn.
func TestParallelWritesLoseNothing(t *testing.T) {
	session, root := workspaceCopy(t)
	const captures = 8
	saved := make(chan string, captures)
	var wg sync.WaitGroup
	call := func(tool string, args map[string]any) {
		wg.Go(func() {
			result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: args})
			switch {
			case err != nil:
				t.Error(err)
			case tool == "capture_lead" && result.IsError:
				if !strings.Contains(errorText(t, result), "likely the same role") {
					t.Error(errorText(t, result))
				}
			case tool == "capture_lead":
				saved <- fmt.Sprint(result.StructuredContent)
			case result.IsError:
				t.Errorf("%s %v: %s", tool, args, errorText(t, result))
			}
		})
	}
	for range captures {
		call("capture_lead", newLead(nil))
	}
	for key, sample := range agentValues {
		call("update_application", map[string]any{"id": "SWE/lead-contract", "fields": map[string]any{key: sample.value}})
	}
	call("set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "Good", "reasoning_markdown": "x"})
	call("move_application", map[string]any{"id": "SWE/lead-contract", "status": "Draft"})
	wg.Wait()
	close(saved)
	if len(saved) != 1 {
		t.Errorf("%d parallel captures of one ad saved %d Leads, want 1", captures, len(saved))
	}
	meta := read(t, inJobs(root, "SWE/lead-contract/meta.yml"))
	for _, sample := range agentValues {
		if !strings.Contains(meta, sample.line+"\n") {
			t.Errorf("lost %s", sample.line)
		}
	}
	if !strings.Contains(meta, "fit: \"Good\"\n") || strings.Count(meta, "status: Draft") != 1 {
		t.Errorf("meta.yml = %s", meta)
	}
}
