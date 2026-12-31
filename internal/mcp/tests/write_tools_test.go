package mcp_test

import (
	"database/sql"
	"encoding/json"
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
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite"
)

// workspaceCopy is a writable copy of the fixture Workspace, served to a client.
func workspaceCopy(t *testing.T) (*sdk.ClientSession, string) {
	t.Helper()
	return workspaceCopyWith(t, "")
}

// workspaceCopyWith is workspaceCopy with workspace.json replaced by settings before the
// import, since the imported Workspace keeps its settings in SQLite. Empty keeps the fixture's.
func workspaceCopyWith(t *testing.T, settings string) (*sdk.ClientSession, string) {
	t.Helper()
	var root string
	if settings == "" {
		root = testenv.ImportedFixture(t, fixtures)
	} else {
		root = testenv.SQLiteFixture(t, fixtures)
		write(t, filepath.Join(root, "workspace.json"), settings)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return newSession(t, s, ""), root
}

// blankRoot is a Workspace folder of no records, with one Track, not yet imported.
func blankRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	return root
}

// blankWorkspace is an imported Workspace of no records, with the given workspace.json.
func blankWorkspace(t *testing.T, settings string) (*sdk.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), settings)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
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

// recordText is the record of the Application id (such as "SWE/fern") as meta.yml text, which the
// imported Workspace renders from SQLite and no longer keeps as a file.
func recordText(t *testing.T, root, id string) string {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	text, err := s.ReadText(inJobs(root, id), "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// lockFile is the Workspace's lock. A call that writes, even one then refused, leaves it
// there with nothing in it, so it is no change to the Workspace.
const lockFile = ".rolecall-lock"

// bookkeeping reports a file or folder the Workspace keeps for itself rather than for the
// Owner's records: the lock, the activity log, the database and the Document history, which
// every write, even a refused one, may touch.
func bookkeeping(name string) bool {
	return name == lockFile || strings.HasPrefix(name, activityFile) || strings.HasPrefix(name, "rolecall.sqlite") || name == ".versions"
}

// sqlExec imports the Workspace at root if it is not yet, then runs the statements on its
// database, to set up what the tools cannot: a record that does not parse, a failing write.
func sqlExec(t *testing.T, root string, statements ...string) {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

// addRecord adds a record at jobs/folder (such as "_archive/old") with the Track of SWE/orbit
// and one Lead entry, and makes its folder.
func addRecord(t *testing.T, root, folder string) {
	t.Helper()
	if err := os.MkdirAll(inJobs(root, folder), 0o700); err != nil {
		t.Fatal(err)
	}
	where := "jobs/" + folder
	sqlExec(t, root,
		"INSERT INTO applications(folder,track_id,title,company) SELECT '"+where+"',track_id,'Added','X' FROM applications WHERE folder='jobs/SWE/orbit'",
		"INSERT INTO status_history(application_id,seq,status,at,approx) SELECT id,1,'Lead','2026-01-01',0 FROM applications WHERE folder='"+where+"'")
}

// breakRecord gives the record in folder (such as "SWE/broken", under jobs/) a Fit that is no rating, so
// it comes back Malformed, with secret in it to show that nothing quotes it.
func breakRecord(t *testing.T, root, folder string) {
	t.Helper()
	sqlExec(t, root, "UPDATE applications SET fit='"+secret+"' WHERE folder='jobs/"+folder+"'")
}

// records is what an imported Workspace at root holds in SQLite: each record as meta.yml
// text and the settings, keyed so that they sit beside the files in a tree. A folder that
// is not an imported Workspace has none.
func records(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if _, err := os.Stat(filepath.Join(root, "rolecall.sqlite")); err != nil {
		return out
	}
	// A Workspace whose jobs/ is a symlink cannot be opened for writing. It is compared as
	// the error it gives, as the tools refuse it before they change anything.
	s, err := store.Open(root)
	if err != nil {
		out["records"] = err.Error()
		return out
	}
	defer func() { _ = s.Close() }()
	apps, err := s.Scan()
	if err != nil {
		out["records"] = err.Error()
		return out
	}
	for _, a := range apps {
		text, err := s.ReadText(a.Folder, "meta.yml")
		out["record "+a.Folder] = string(text)
		if err != nil {
			out["record "+a.Folder] = err.Error()
		}
	}
	settings, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	out["settings"] = string(encoded)
	return out
}

// tree is every file and folder under dir but the lock and the activity log, with what it
// holds, to show that nothing changed. A refused call is recorded in the log.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := records(t, dir)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if bookkeeping(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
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

// refusesEach is refuses for several calls of one tool, each of which must fail with code and
// none of which may change anything under root. The Workspace is read once before the first
// and once after the last, since reading every record is what a refusal costs.
func refusesEach(t *testing.T, session *sdk.ClientSession, root, tool string, code mcp.Code, calls []map[string]any) {
	t.Helper()
	before := tree(t, root)
	for _, args := range calls {
		got := failureOf(t, callTool(t, session, tool, args))
		if got.Code != code || got.Message == "" {
			t.Errorf("%s %v = %s %q, want %s", tool, args, got.Code, got.Message, code)
		}
	}
	if !maps.Equal(before, tree(t, root)) {
		t.Errorf("%s %v were refused but changed the Workspace", tool, calls)
	}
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
	text := read(t, "../../../docs/reference/SCHEMA.md")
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
	"title":                    {"Staff Engineer", `title: "Staff Engineer"`},
	"company":                  {"Acme", `company: "Acme"`},
	"track":                    {"Platform", `track: "Platform"`},
	"url":                      {"https://example.test/acme/1", `url: "https://example.test/acme/1"`},
	"aggregator_url":           {"https://example.test/listing/1", `aggregator_url: "https://example.test/listing/1"`},
	"closes":                   {"2026-12-31", `closes: "2026-12-31"`},
	"resume_only":              {true, `resume_only: "true"`},
	"cover_letter_requirement": {"omitted", `cover_letter_requirement: "omitted"`},
	"posted":                   {"2026-12-01", `posted: "2026-12-01"`},
	"posted_label":             {"14d ago", `posted_label: "14d ago"`},
	"applicants":               {12, `applicants: "12"`},
	"source":                   {"linkedin", `source: "linkedin"`},
	"salary_expected":          {160_000, `salary_expected: "160000"`},
	"salary_basis":             {"incl_super", `salary_basis: "incl_super"`},
	"salary_stated_as":         {"$150k - $160k", `salary_stated_as: "$150k - $160k"`},
}

// ownTool is the Agent row's keys that update_application leaves to a tool which writes
// them together with the file they describe.
var ownTool = map[string]string{"fit": "set_fit", "jd_completeness": "update_jd"}

func TestUpdateWritesOnlyTheAgentRowsKeys(t *testing.T) {
	t.Parallel()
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
		granted := slices.Contains(agent, key)
		if tool := ownTool[key]; tool != "" {
			if !granted {
				t.Errorf("the Agent row does not grant %s, which %s writes", key, tool)
			}
			got := refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{key: "full"}}, mcp.Refused)
			if !strings.Contains(got.Message, tool) {
				t.Errorf("%s: %q does not name %s", key, got.Message, tool)
			}
			granted = false
		}
		sample, known := agentValues[key]
		if known != granted {
			t.Errorf("%q: the Agent row grants it = %v, but agentValues has it = %v", key, granted, known)
		}
		if granted {
			out := decode[struct {
				Updated []string `json:"updated"`
			}](t, callTool(t, session, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{key: sample.value}}))
			if !slices.Equal(out.Updated, []string{key}) || !strings.Contains(recordText(t, root, "SWE/fern"), sample.line+"\n") {
				t.Errorf("%s: updated %v, want the line %s", key, out.Updated, sample.line)
			}
			continue
		}
		var calls []map[string]any
		for _, value := range []any{"x", nil, true, 1} {
			calls = append(calls, map[string]any{"id": "SWE/fern", "fields": map[string]any{key: value}})
		}
		// One forbidden key refuses the good ones beside it too.
		calls = append(calls, map[string]any{"id": "SWE/fern", "fields": map[string]any{"title": "Changed", key: "x"}})
		refusesEach(t, session, root, "update_application", mcp.Refused, calls)
	}
}

func TestNoToolButMoveAppendsAStatus(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	session, root := workspaceCopy(t)
	for id, allowed := range map[string]bool{
		// status-draft is a Draft now, but its status_log holds an Applied.
		"SWE/fern": true, "SWE/docs-none": true, "SWE/status-draft": false, "SWE/orbit": false, "SWE/status-interviewing": false, "SWE/status-offer": false,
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
	t.Parallel()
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
		"set_fit":            "idempotent=false destructive=true",
		"update_jd":          "idempotent=false destructive=true",
		"write_document":     "idempotent=false destructive=true",
		"move_application":   "idempotent=false destructive=true",
		"write_cv":           "idempotent=false destructive=true",
	} {
		if got[name] != want {
			t.Errorf("%s: %s, want %s", name, got[name], want)
		}
	}
}

// A patch changes the keys it names and nothing else of the record. The record is the
// fixture's SWE/fern, whose title and posted date the patch replaces and clears.
func TestUpdatePatchesAndKeepsEveryOtherKey(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	callOK(t, session, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{"title": "Lead \"SRE\"\n\x1b[31m", "posted": nil, "closes": "2026-12-31"}})
	// The title keeps its quotes, escaped, and loses the newline and the escape character.
	want := `schema: 1
track: "Platform"
title: "Lead \"SRE\" [31m"
company: "Fern Systems"
closes: "2026-12-31"
posted_label: "27d ago"
applicants: "41"
source: "greenhouse"
status_log:
  - {status: Lead, at: 2026-09-24T01:00:00Z}
`
	if got := recordText(t, root, "SWE/fern"); got != want {
		t.Errorf("meta.yml = %s\nwant %s", got, want)
	}
}

func TestUpdateRefusesValuesAKeyDoesNotTake(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	session, root := workspaceCopy(t)
	posted := time.Now().AddDate(0, 0, -14).Format(time.DateOnly) // recent, so no Search rule refuses it
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
		"title": "Backend Engineer\n(Remote)", "closes": "2099-12-31", "posted": posted, "applicants": 0, "source": "greenhouse", "recruiter": "Wattle Talent",
		"employment_type": "contract", "term_months": 6, "pay_min": 95.5, "pay_unit": "hour", "currency": "AUD", "search_query": "backend",
		"location": "Melbourne, VIC", "work_arrangement": "on-site",
	})))
	if !regexp.MustCompile(`^SWE/acme-backend-engineer-remote-\d{4}-\d{2}-\d{2}$`).MatchString(out.ID) || len(out.Warnings) != 0 {
		t.Fatalf("capture = %+v", out)
	}
	meta := recordText(t, root, out.ID)
	want := regexp.MustCompile(`^schema: 1
track: "SWE"
title: "Backend Engineer \(Remote\)"
company: "Acme"
url: "https://example.test/acme/4821"
closes: "2099-12-31"
posted: "` + posted + `"
applicants: "0"
source: "greenhouse"
location: "Melbourne, VIC"
work_arrangement: "on-site"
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
	testenv.PrivateFiles(t, func(t *testing.T) {
		for _, path := range []string{"", "jd.md"} {
			if info, err := os.Stat(inJobs(root, out.ID, path)); err != nil || info.Mode().Perm()&0o077 != 0 {
				t.Errorf("%q is not private: %v, %v", path, info, err)
			}
		}
	})
}

func TestCaptureLeadRefusesALikelyDuplicate(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	ad := strings.Repeat("Build and run the services behind our hosting platform. ", 10)
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"jd_markdown": ad})))
	for name, changes := range map[string]map[string]any{
		"same url":                {"title": "Other", "company": "Other", "url": "http://www.example.test/acme/4821/?utm_source=x"},
		"same title and employer": {"company": "Acme Pty Ltd", "title": "The Backend Engineer (Sydney)", "url": "https://boards.example.test/other/9999"},
		"same ad text":            {"title": "Other", "company": "Other", "url": "https://boards.example.test/other/9999", "jd_markdown": strings.ToUpper(ad)},
	} {
		if got := refuses(t, session, root, "capture_lead", newLead(changes), mcp.Refused); !strings.Contains(got.Message, first.ID) {
			t.Errorf("%s: %q does not name %s", name, got.Message, first.ID)
		}
	}
}

func TestCaptureLeadRefusesURLAliasesWithEditedText(t *testing.T) {
	t.Parallel()
	for _, pair := range []struct{ name, first, second string }{
		{"LinkedIn", "https://www.linkedin.com/jobs/view/software-engineer-481148112/", "https://www.linkedin.com/jobs/view/481148112/?trk=public_jobs"},
		{"Seek", "https://www.seek.com.au/job/4811", "https://www.seek.com.au/job/4811?ref=search-standalone"},
		{"locale", "https://jobs.example.test/en-us/careers/platform-engineer", "https://jobs.example.test/en-au/careers/platform-engineer"},
		{"query ID", "https://jobs.example.test/view?jobid=4811", "https://jobs.example.test/view?jobid=4811&source=feed"},
		{"fragment ID", "https://jobs.example.test/search#!job=4811", "https://jobs.example.test/search#!job=4811&source=feed"},
		{"fragment route ID", "https://jobs.example.test/search#/jobs/4811?jobid=4811", "https://jobs.example.test/search#/jobs/4811?jobid=4811&source=feed"},
	} {
		t.Run(pair.name, func(t *testing.T) {
			session, root := workspaceCopy(t)
			ad := strings.Repeat("Build and run the services behind our hosting platform. ", 5)
			first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
				"url": pair.first, "jd_markdown": ad,
			})))
			got := refuses(t, session, root, "capture_lead", newLead(map[string]any{
				"url": pair.second, "jd_markdown": ad + "Our office is in Melbourne.",
			}), mcp.Refused)
			if !strings.Contains(got.Message, first.ID) {
				t.Errorf("%q does not name %s", got.Message, first.ID)
			}
		})
	}
}

// The same employer and title on two different job URLs of one host, with different ad
// text, are distinct postings, so both are saved (issue 628).
func TestCaptureLeadAllowsDistinctPostingsOnOneHost(t *testing.T) {
	t.Parallel()
	session, _ := workspaceCopy(t)
	ad := strings.Repeat("Build and run the services behind our hosting platform. ", 10)
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"jd_markdown": ad})))
	if first.ID == "" {
		t.Fatal("the first posting was not saved")
	}
	// A different job URL on the same host, and a different ad text.
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
		"url": "https://example.test/acme/9999", "jd_markdown": strings.Repeat("A separate role on the team. ", 20),
	})))
	if out.ID == "" || out.ID == first.ID {
		t.Errorf("a distinct posting on the same host was refused: %+v", out)
	}
}

func TestCaptureLeadWarnsAboutASearchPage(t *testing.T) {
	t.Parallel()
	session, _ := workspaceCopy(t)
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"url": "https://example.test/jobs/search?q=engineer"})))
	if out.ID == "" || len(out.Warnings) != 1 {
		t.Errorf("capture = %+v, want it saved with one warning", out)
	}
}

func TestCaptureLeadStaysInsideJobs(t *testing.T) {
	t.Parallel()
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

	// With no Tracks yet, a name that jobs/ uses for something else is refused too.
	session, root = blankWorkspace(t, `{"schema": 1}`)
	for _, track := range []string{"..", ".", "a/b", `a\b`, "_archive", "_Archive", "manual-sweeps", ".git", "/"} {
		refuses(t, session, root, "capture_lead", newLead(map[string]any{"track": track}), mcp.Invalid)
	}
}

func TestSetFitSavesTheReasoningAndTheFit(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	callOK(t, session, "set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "Marginal", "reasoning_markdown": "Close.\n\n## Gaps\n- Go\n"})
	if got := read(t, inJobs(root, "SWE/lead-contract/fit.md")); got != "Close.\n\n## Gaps\n- Go\n" {
		t.Errorf("fit.md = %q", got)
	}
	if meta := recordText(t, root, "SWE/lead-contract"); !strings.Contains(meta, "\nfit: \"Marginal\"\n") {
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
	t.Parallel()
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

func TestUnsentApplicationCannotBeClosed(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	for _, status := range []string{"Withdrawn", "Rejected"} {
		got := refuses(t, session, root, "move_application", map[string]any{"id": "SWE/lead-contract", "status": status}, mcp.Refused)
		if !strings.Contains(got.Message, "dismiss an unsent Application") {
			t.Errorf("unexpected refusal: %s", got.Message)
		}
	}
}

// The client is told that the move was made, in a normal result, so that it does not try again.
func TestAMoveThatTheDiskDoesNotConfirmIsToldAsMade(t *testing.T) {
	session, root := workspaceCopy(t)
	testenv.LastFlushFails(t)
	out := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "SWE/status-draft", "status": "Applied", "force": true}))
	if !out.Moved || !out.SentSaved || !strings.Contains(out.Warning, "the disk did not confirm it") || currentStatus(t, session, "SWE/status-draft") != "Applied" {
		t.Errorf("move = %+v", out)
	}
	if manifest := read(t, inJobs(root, "SWE/status-draft/sent/manifest.yml")); manifest == "" {
		t.Error("sent/ has no manifest")
	}
}

func TestMoveToAppliedFreezesWhatWasSent(t *testing.T) {
	t.Parallel()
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
	// docs-ready is Ready and already has a sent/ of other documents, which the client is told of.
	aside := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "SWE/docs-ready", "status": "Applied", "application_id": "X-1"}))
	if !aside.Moved || !aside.SentSaved || !strings.Contains(aside.Warning, "sent.earlier-") {
		t.Errorf("move with a sent/ = %+v, want a warning", aside)
	}
	// Moved back and again with nothing changed, the copy is kept.
	callOK(t, session, "move_application", map[string]any{"id": "SWE/docs-ready", "status": "Draft"})
	kept := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "SWE/docs-ready", "status": "Applied"}))
	if !kept.Moved || kept.SentSaved || !strings.Contains(kept.Warning, "same documents") {
		t.Errorf("a repeat of the same documents = %+v, want it kept", kept)
	}
	refuses(t, session, root, "move_application", map[string]any{"id": "SWE/fern", "status": "Draft", "application_id": "X-1"}, mcp.Invalid)
	refuses(t, session, root, "move_application", map[string]any{"id": "SWE/fern", "status": "Hired"}, mcp.Invalid)
}

// writeCalls is one good call of every tool that takes an id.
func writeCalls(id string) map[string]map[string]any {
	return map[string]map[string]any{
		"update_application": {"id": id, "fields": map[string]any{"title": "Changed"}},
		"set_fit":            {"id": id, "fit": "Good", "reasoning_markdown": "x"},
		"update_jd":          {"id": id, "jd_markdown": "x", "jd_completeness": "full"},
		"write_document":     {"id": id, "kind": "resume", "markdown": "x"},
		"move_application":   {"id": id, "status": "Applied", "force": true},
	}
}

func TestWritesCheckTheID(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	addRecord(t, root, "_archive/old")
	addRecord(t, root, "SWE/malformed")
	breakRecord(t, root, "SWE/malformed")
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
	t.Parallel()
	session, root := workspaceCopy(t)
	addRecord(t, root, "_archive/old")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "meta.yml"), recordText(t, root, "SWE/status-draft"))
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
	meta := recordText(t, root, "SWE/status-draft")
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
	os.Remove(filepath.Join(draft, "jd.md"))
	link(filepath.Join(outside, "secret.md"), filepath.Join(draft, "jd.md"))
	refuses(t, session, root, "update_jd", writeCalls("SWE/status-draft")["update_jd"], mcp.Invalid)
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
	t.Parallel()
	session, root := workspaceCopy(t)
	breakRecord(t, root, "SWE/fern")
	for tool, args := range writeCalls("SWE/fern") {
		if got := refuses(t, session, root, tool, args, mcp.Malformed); got.Message != "jobs/SWE/fern: cannot be read" {
			t.Errorf("%s: %q", tool, got.Message)
		}
	}
	sqlExec(t, root, `UPDATE setting_items SET value='"`+secret+`"' WHERE preference='search_rules' AND name='max_posting_age_days'`)
	if got := refuses(t, session, root, "capture_lead", newLead(nil), mcp.Malformed); !strings.Contains(got.Message, "search_rules") || strings.Contains(got.Message, secret) {
		t.Errorf("message = %q", got.Message)
	}
	// Only a new Lead reads the Search rules, so nothing else is held up by them.
	callOK(t, session, "update_application", map[string]any{"id": "SWE/orbit", "fields": map[string]any{"source": "seek"}})
}

// The SDK runs a session's calls at once, so a burst must come out as if made in turn.
func TestParallelWritesLoseNothing(t *testing.T) {
	t.Parallel()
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
	call("update_jd", map[string]any{"id": "SWE/lead-contract", "jd_markdown": "The ad.", "jd_completeness": "summary"})
	call("move_application", map[string]any{"id": "SWE/lead-contract", "status": "Draft"})
	wg.Wait()
	close(saved)
	if len(saved) != 1 {
		t.Errorf("%d parallel captures of one ad saved %d Leads, want 1", captures, len(saved))
	}
	meta := recordText(t, root, "SWE/lead-contract")
	for _, sample := range agentValues {
		if !strings.Contains(meta, sample.line+"\n") {
			t.Errorf("lost %s", sample.line)
		}
	}
	if !strings.Contains(meta, "fit: \"Good\"\n") || !strings.Contains(meta, "jd_completeness: \"summary\"\n") || strings.Count(meta, "status: Draft") != 1 {
		t.Errorf("meta.yml = %s", meta)
	}
}

func TestUpdateJDReplacesTheTextAndWhatItHolds(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	type jdOut struct {
		JDCompleteness string `json:"jd_completeness"`
		Fit            string `json:"fit"`
		Warning        string `json:"warning"`
	}
	update := func(id, jd, completeness string) jdOut {
		return decode[jdOut](t, callTool(t, session, "update_jd", map[string]any{"id": id, "jd_markdown": jd, "jd_completeness": completeness}))
	}
	// A blurb becomes the full ad, and nothing else of meta.yml changes.
	before := recordText(t, root, "SWE/lead-blurb")
	if out := update("SWE/lead-blurb", "\n# The whole ad\n\nAll of it.\n\n", "full"); out.JDCompleteness != "full" || out.Fit != "" || out.Warning != "" {
		t.Errorf("update_jd = %+v", out)
	}
	if got := read(t, inJobs(root, "SWE/lead-blurb/jd.md")); got != "# The whole ad\n\nAll of it.\n" {
		t.Errorf("jd.md = %q", got)
	}
	if want := strings.Replace(before, `jd_completeness: "blurb"`, `jd_completeness: "full"`, 1); want == before || recordText(t, root, "SWE/lead-blurb") != want {
		t.Errorf("meta.yml = %s\nwant %s", recordText(t, root, "SWE/lead-blurb"), want)
	}

	// A Fit and its reasoning stay, and the result says they are now out of date.
	callOK(t, session, "set_fit", map[string]any{"id": "SWE/lead-contract", "fit": "Good", "reasoning_markdown": "Fine."})
	if out := update("SWE/lead-contract", "Longer ad.", "summary"); out.Fit != "Good" || !strings.Contains(out.Warning, "assess it again") {
		t.Errorf("with a Fit = %+v", out)
	}
	if read(t, inJobs(root, "SWE/lead-contract/fit.md")) != "Fine.\n" || !strings.Contains(recordText(t, root, "SWE/lead-contract"), "fit: \"Good\"\n") {
		t.Error("update_jd changed the Fit")
	}

	for name, args := range map[string]map[string]any{
		"blank text": {"jd_markdown": " \n", "jd_completeness": "full"}, "no completeness": {"jd_markdown": "x", "jd_completeness": ""},
		"an unknown completeness": {"jd_markdown": "x", "jd_completeness": "most"}, "missing text": {"jd_completeness": "full"},
	} {
		args["id"] = "SWE/fern"
		t.Run(name, func(t *testing.T) { refuses(t, session, root, "update_jd", args, mcp.Invalid) })
	}
}

func TestMarkdownHasALimit(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const limit = 1 << 20
	long := strings.Repeat("a", limit+1)
	for tool, args := range map[string]map[string]any{
		"capture_lead":   newLead(map[string]any{"jd_markdown": long}),
		"update_jd":      {"id": "SWE/lead-blurb", "jd_markdown": long, "jd_completeness": "full"},
		"set_fit":        {"id": "SWE/lead-contract", "fit": "Good", "reasoning_markdown": long},
		"write_document": {"id": "SWE/fern", "kind": "prep", "markdown": long},
	} {
		before := tree(t, root)
		if got := failureOf(t, callTool(t, session, tool, args)); got.Code != mcp.Invalid || !strings.Contains(got.Message, "1 MiB") {
			t.Errorf("%s = %s %.200q", tool, got.Code, got.Message)
		}
		if !maps.Equal(before, tree(t, root)) {
			t.Errorf("%s changed the Workspace", tool)
		}
	}
	callOK(t, session, "write_document", map[string]any{"id": "SWE/fern", "kind": "prep", "markdown": long[:limit]})
}

// daysAgo is a date as posted and closes hold it.
func daysAgo(n int) string { return time.Now().AddDate(0, 0, -n).Format(time.DateOnly) }

// The fixture Workspace's rules: 30 days, "1mo ago" discarded, 100 applicants on linkedin,
// and Australian citizenship as a blocker.
func TestCaptureLeadAppliesTheSearchRules(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		changes map[string]any
		// refusal or warning is what the client is told; neither means saved without a word.
		refusal, warning []string
	}{
		"past the age limit":          {changes: map[string]any{"posted": daysAgo(45)}, refusal: []string{"expired", "45 days old", "limit 30 days"}},
		"a label past the limit":      {changes: map[string]any{"posted_label": "Posted 60+ Days Ago"}, refusal: []string{"expired"}},
		"a label the Owner discards":  {changes: map[string]any{"posted_label": "1mo ago"}, refusal: []string{"expired", "borderline"}},
		"over the applicant cap":      {changes: map[string]any{"source": "linkedin", "applicants": 250}, refusal: []string{"applicant_cap", "250 applicants"}},
		"every rule it breaks":        {changes: map[string]any{"source": "linkedin", "applicants": 250, "posted": daysAgo(45)}, refusal: []string{"expired", "applicant_cap"}},
		"a label that may be either":  {changes: map[string]any{"posted_label": "4 weeks ago"}, warning: []string{"ask the Owner", "expired", "borderline"}},
		"a blocker in the ad":         {changes: map[string]any{"jd_markdown": "You must be an Australian citizen."}, warning: []string{"blocker", "citizenship"}},
		"a close date gone by":        {changes: map[string]any{"closes": daysAgo(3)}, warning: []string{"closed"}},
		"under the cap":               {changes: map[string]any{"source": "linkedin", "applicants": 100, "posted": daysAgo(29)}},
		"another Source's applicants": {changes: map[string]any{"source": "greenhouse", "applicants": 250}},
		"a long contract":             {changes: map[string]any{"term_months": 24, "jd_markdown": "A 24-month contract."}},
	} {
		t.Run(name, func(t *testing.T) {
			session, root := workspaceCopy(t)
			said, want := "", tc.warning
			if tc.refusal != nil {
				said, want = refuses(t, session, root, "capture_lead", newLead(tc.changes), mcp.Refused).Message, append(tc.refusal, "Search rule", "not saved")
			} else {
				out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(tc.changes)))
				if len(out.Warnings) != min(len(tc.warning), 1) {
					t.Errorf("warnings = %q", out.Warnings)
				}
				said = strings.Join(out.Warnings, "\n")
			}
			for _, part := range want {
				if !strings.Contains(said, part) {
					t.Errorf("%q does not say %q", said, part)
				}
			}
		})
	}
}

func TestCaptureLeadRefusesRulesItCannotRead(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	// The import refuses a bad rule, so it is put in the database as damage would.
	sqlExec(t, root, `UPDATE setting_items SET value='"`+secret+`"' WHERE preference='search_rules' AND name='max_posting_age_days'`)
	got := refuses(t, session, root, "capture_lead", newLead(nil), mcp.Malformed)
	if !strings.Contains(got.Message, "search_rules.max_posting_age_days") || strings.Contains(got.Message, secret) {
		t.Errorf("message = %q", got.Message)
	}
}

func TestCaptureLeadRefusesAListingSavedBefore(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	listing := "https://jobs.example.test/listing/88120"
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"aggregator_url": listing})))
	other := map[string]any{"title": "Site Reliability Engineer", "company": "Acme Hosting", "url": "https://example.test/hosting/5512"}
	for name, changes := range map[string]map[string]any{
		"the same listing":             {"aggregator_url": listing},
		"the listing with tracking":    {"aggregator_url": listing + "/?utm_source=mail"},
		"the listing as the ad itself": {"url": listing},
	} {
		maps.Copy(changes, map[string]any{"title": other["title"], "company": other["company"]})
		if changes["url"] == nil {
			changes["url"] = other["url"]
		}
		got := refuses(t, session, root, "capture_lead", newLead(changes), mcp.Refused)
		if !strings.Contains(got.Message, "same listing") || !strings.Contains(got.Message, first.ID) {
			t.Errorf("%s: %q does not name the listing and %s", name, got.Message, first.ID)
		}
	}
	// A page of search results lists many ads, so sharing one means nothing.
	search := "https://jobs.example.test/jobs/search?q=engineer"
	callOK(t, session, "capture_lead", newLead(map[string]any{"title": "One", "url": "https://example.test/one/1001", "aggregator_url": search}))
	callOK(t, session, "capture_lead", newLead(map[string]any{"title": "Two", "url": "https://example.test/two/1002", "aggregator_url": search}))
}

// apply_rules decides and writes in one turn with the other write tools: a move lands
// wholly before it or wholly after it.
func TestParallelApplyRulesAndMoves(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"search_rules":{"max_posting_age_days":30}}`)
	const leads = 40
	var ids []string
	for i := range leads {
		name := fmt.Sprintf("lead-%02d", i)
		putApplication(t, root, name, oldAd, "Lead")
		ids = append(ids, "SWE/"+name)
	}
	session := rulesSession(t, root)
	moves := make([]*sdk.CallToolResult, leads)
	var applied *sdk.CallToolResult
	var wg sync.WaitGroup
	call := func(into **sdk.CallToolResult, tool string, args map[string]any) {
		wg.Go(func() {
			result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: args})
			if err != nil {
				t.Error(err)
			}
			*into = result
		})
	}
	status := func(i int) string { return []string{"Applied", "Dismissed"}[i%2] }
	for i, id := range ids {
		if i == leads/2 {
			call(&applied, "apply_rules", map[string]any{"ids": ids})
		}
		call(&moves[i], "move_application", map[string]any{"id": id, "status": status(i), "force": true})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	for i, r := range decode[applyRulesOut](t, applied).Results {
		meta := recordText(t, root, ids[i])
		_, log, _ := strings.Cut(meta, "status_log:")
		var statuses []string
		for _, m := range regexp.MustCompile(`status: (\w+)`).FindAllStringSubmatch(log, -1) {
			statuses = append(statuses, m[1])
		}
		moved, byRule := !moves[i].IsError, strings.Contains(meta, "filter_reason: ")
		var want []string
		switch {
		case !r.Dismissed: // the move came first, so the rule found nothing to dismiss
			want = []string{"Lead", status(i)}
			if !moved || byRule || r.Code != mcp.Refused || !strings.Contains(r.Message, "is "+status(i)+";") {
				t.Errorf("%s moved = %v, filter = %v, rule = %+v", ids[i], moved, byRule, r)
			}
		case status(i) == "Dismissed": // the rule came first, and it is not dismissed twice
			want = []string{"Lead", "Dismissed"}
			if moved || !byRule {
				t.Errorf("%s dismissed twice, or without its filter_reason:\n%s", ids[i], meta)
			}
		default: // the rule came first, and the move overruled it
			want = []string{"Lead", "Dismissed", "Applied"}
			if !moved || byRule || !strings.Contains(meta, "filter_overruled: \"true\"") {
				t.Errorf("%s moved = %v:\n%s", ids[i], moved, meta)
			}
		}
		if !slices.Equal(statuses, want) {
			t.Errorf("%s status_log = %v, want %v", ids[i], statuses, want)
		}
		if _, err := os.Stat(inJobs(root, ids[i], "sent")); (err == nil) != (status(i) == "Applied") {
			t.Errorf("%s has sent/ = %v at %v", ids[i], err == nil, statuses)
		}
	}
}

func TestApplyRulesNeverWritesThroughASymlink(t *testing.T) {
	t.Parallel()
	root := ruleWorkspace(t)
	session := rulesSession(t, root)
	old := inJobs(root, "SWE/old/meta.yml")
	elsewhere := filepath.Join(root, "elsewhere.yml")
	if err := os.Rename(old, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, old); err != nil {
		t.Fatal(err)
	}
	before := tree(t, root)
	out := decode[applyRulesOut](t, callTool(t, session, "apply_rules", map[string]any{"ids": []string{"SWE/old"}}))
	if len(out.Dismissed) != 0 || out.Results[0].Code != mcp.Refused || !strings.Contains(out.Results[0].Message, "symlink") || !maps.Equal(before, tree(t, root)) {
		t.Errorf("apply_rules = %+v", out)
	}
}

// Every tool that names a new Track refuses the folders jobs/ uses for something else, which
// check_workspace skips.
func TestANewTrackMayNotTakeAReservedFolderName(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	for _, name := range []string{"_archive", "_Archive", "manual-sweeps", "Manual-Sweeps", ".git"} {
		refuses(t, session, root, "create_track", map[string]any{"name": name}, mcp.Invalid)
		if result := callTool(t, session, "rename_track", map[string]any{"name": "SWE", "new_name": name}); !result.IsError {
			t.Errorf("rename_track to %q accepted", name)
		}
		if result := callTool(t, session, "apply_track_suggestion", map[string]any{"approved": true, "create_track": true, "role": role("sweeper", name),
			"positioning": map[string]any{"emphasis": "Craft", "tone": "", "restrictions": "", "revision": 0}}); !result.IsError {
			t.Errorf("apply_track_suggestion for %q accepted", name)
		}
	}
}
