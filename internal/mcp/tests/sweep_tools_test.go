package mcp_test

// run_sweep and list_sources. fixtures/sweep holds recorded board responses and the report
// sweep.py writes from them (plugin/tests/test_sweep_parity.py); run_sweep must write the
// same. Every fetch is served from the recording or refused before it connects, so no test
// reaches the network.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const (
	sweepFixtures = "../../../fixtures/sweep"
	reportPath    = "jobs/sweep-candidates.md"
)

type candidate struct {
	Title    string   `json:"title"`
	Company  string   `json:"company"`
	URL      string   `json:"url"`
	Tracks   []string `json:"tracks"`
	Location string   `json:"location"`
	Source   string   `json:"source"`
	Signals  []string `json:"signals"`
	Verdict  string   `json:"verdict"`
	NoAdText bool     `json:"no_ad_text"`
}

type sweepOut struct {
	Report     string      `json:"report"`
	Candidates []candidate `json:"candidates"`
	Total      int         `json:"total"`
	Tracks     []string    `json:"tracks"`
	Fetched    int         `json:"fetched"`
	Known      int         `json:"already_captured"`
	OffTrack   int         `json:"off_track"`
	Outside    int         `json:"outside_search_area"`
	Filtered   int         `json:"filtered_by_search_rules"`
	Sources    []struct {
		Source string `json:"source"`
		Target string `json:"target"`
		OK     bool   `json:"ok"`
		Count  int    `json:"count"`
		Note   string `json:"note"`
	} `json:"sources"`
	Warnings []string `json:"warnings"`
}

type sourcesOut struct {
	Sources []struct {
		Name        string   `json:"name"`
		Type        string   `json:"type"`
		Kind        string   `json:"kind"`
		Platform    string   `json:"platform"`
		Targets     []string `json:"targets"`
		Enabled     bool     `json:"enabled"`
		Fetched     bool     `json:"fetched"`
		HandSearch  bool     `json:"hand_search"`
		Access      string   `json:"access"`
		LastSwept   string   `json:"last_swept"`
		SearchLinks []struct {
			Place string `json:"place"`
			URL   string `json:"url"`
		} `json:"search_links"`
		MaxApplicants *int `json:"max_applicants"`
		MaxAge        int  `json:"max_posting_age_days"`
	} `json:"sources"`
	Warnings []string `json:"warnings"`
}

// reply is one recorded response.
type reply struct {
	Status int             `json:"status"`
	JSON   json.RawMessage `json:"json"`
	Text   string          `json:"text"`
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// serveRecorded has every fetch of the Sweep answered from replies. A URL that was not
// recorded fails the test, unless anyOther answers it.
func serveRecorded(t *testing.T, replies map[string]reply, anyOther *reply) mcp.Option {
	t.Helper()
	return mcp.WithFetcher(sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			got, ok := replies[r.URL.String()]
			if !ok && anyOther != nil {
				got, ok = *anyOther, true
			}
			if !ok {
				t.Errorf("fetched an unrecorded URL: %s", r.URL)
				return nil, errors.New("not recorded")
			}
			body := got.Text
			if got.JSON != nil {
				body = string(got.JSON)
			}
			return &http.Response{
				StatusCode: got.Status, Header: http.Header{},
				Body: io.NopCloser(strings.NewReader(body)), Request: r,
			}, nil
		})
	}})
}

func recordings(t *testing.T) map[string]reply {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(sweepFixtures, "responses.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]reply
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sweepWorkspace is a writable copy of the fixture Workspace.
func sweepWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join(sweepFixtures, "workspace"))); err != nil {
		t.Fatal(err)
	}
	return root
}

func sweepSession(t *testing.T, root, plugin string, options ...mcp.Option) *sdk.ClientSession {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return connect(t, mcp.SweepTools(s, plugin, options...))
}

func runSweep(t *testing.T, session *sdk.ClientSession, args map[string]any) sweepOut {
	t.Helper()
	return decode[sweepOut](t, callTool(t, session, "run_sweep", args))
}

func report(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, reportPath))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// normalise drops what differs between runs and between the two Sweeps, as
// test_sweep_parity.py does.
func normalise(report string) string {
	for _, r := range []struct{ pattern, replacement string }{
		{`(?m)^Raw output of .*\n\n    .*$`, "<how it was run>"},
		{`(?m)^Swept \d{4}-\d{2}-\d{2} `, "Swept <date> "},
		{`(?m)^Scanned at .*$`, "Scanned at <time>."},
		{`\d+ days old`, "<n> days old"},
		{`bad JSON \(.*?\) \|`, "bad JSON |"},
	} {
		report = regexp.MustCompile(r.pattern).ReplaceAllString(report, r.replacement)
	}
	return report
}

func TestSweepToolsAreListed(t *testing.T) {
	t.Parallel()
	session := sweepSession(t, sweepWorkspace(t), pluginDir(t))
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*sdk.ToolAnnotations{}
	for _, tool := range listed.Tools {
		got[tool.Name] = tool.Annotations
	}
	if a := got["list_sources"]; a == nil || !a.ReadOnlyHint {
		t.Errorf("list_sources annotations = %+v, want read-only", a)
	}
	a := got["run_sweep"]
	if a == nil || a.ReadOnlyHint || !a.IdempotentHint || a.DestructiveHint == nil || *a.DestructiveHint {
		t.Errorf("run_sweep annotations = %+v, want an idempotent, non-destructive write", a)
	}
	a = got["record_manual_search"]
	if a == nil || a.ReadOnlyHint || a.IdempotentHint || a.DestructiveHint == nil || *a.DestructiveHint {
		t.Errorf("record_manual_search annotations = %+v, want an additive write", a)
	}
}

func TestRunSweepWritesTheReportSweepPyWrites(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, recordings(t), nil)
	root := sweepWorkspace(t)
	out := runSweep(t, sweepSession(t, root, pluginDir(t), web), nil)

	want, err := os.ReadFile(filepath.Join(sweepFixtures, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := report(t, root)
	if normalised := normalise(got) + "\n"; normalised != string(want) {
		t.Errorf("report differs from sweep.py's:\n%s", firstDifference(string(want), normalised))
	}
	if out.Report != filepath.Join(root, reportPath) {
		t.Errorf("report = %q", out.Report)
	}
	if info, err := os.Stat(out.Report); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("report mode = %v, %v", info.Mode(), err)
	}

	// The candidates are the report's roles, in its order: to assess, then blocked.
	var headings []string
	for _, m := range regexp.MustCompile(`(?m)^(?:### |- \*\*)(.+?)(?:\*\*)? — (.+?)(?: — .*)?$`).FindAllStringSubmatch(
		strings.SplitN(got, "## Not reachable", 2)[0][strings.Index(got, "## To assess"):], -1) {
		headings = append(headings, m[1]+" | "+m[2])
	}
	var listed []string
	for _, c := range out.Candidates {
		listed = append(listed, c.Title+" | "+c.Company)
	}
	if !slices.Equal(listed, headings) || out.Total != len(listed) {
		t.Errorf("candidates = %q (total %d), report has %q", listed, out.Total, headings)
	}
	first := out.Candidates[0]
	if first.URL != "https://jobs.example.test/exampleco/payments" || first.Verdict != "pass" ||
		!slices.Equal(first.Tracks, []string{"SWE"}) || first.Source != "greenhouse:exampleco" || first.NoAdText ||
		len(first.Signals) != 1 {
		t.Errorf("first candidate = %+v", first)
	}
	last := out.Candidates[len(out.Candidates)-1]
	if last.Verdict != "blocked" || len(last.Signals) == 0 {
		t.Errorf("last candidate = %+v", last)
	}
	if out.Fetched != 23 || out.Known != 2 || out.Filtered != 2 || out.Outside != 4 || out.OffTrack != 2 {
		t.Errorf("counts = %+v", out)
	}
	failed := 0
	for _, s := range out.Sources {
		if !s.OK {
			failed++
			if s.Count != 0 || s.Note == "" {
				t.Errorf("failed Source = %+v", s)
			}
		}
		if s.Target == "never-fetched" {
			t.Errorf("fetched a disabled Source: %+v", s)
		}
	}
	if failed != 3 || len(out.Sources) != 8 {
		t.Errorf("sources = %+v", out.Sources)
	}
}

// firstDifference is the first line two texts disagree on, with its number.
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range max(len(w), len(g)) {
		var a, b string
		if i < len(w) {
			a = w[i]
		}
		if i < len(g) {
			b = g[i]
		}
		if a != b {
			return fmt.Sprintf("line %d\nwant %q\ngot  %q", i+1, a, b)
		}
	}
	return "no difference"
}

func TestRunSweepNarrows(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, recordings(t), nil)
	root := sweepWorkspace(t)
	session := sweepSession(t, root, pluginDir(t), web)

	platform := runSweep(t, session, map[string]any{"track": "Platform"})
	for _, c := range platform.Candidates {
		if !slices.Equal(c.Tracks, []string{"Platform"}) {
			t.Errorf("Platform sweep kept %+v", c)
		}
	}
	if len(platform.Candidates) == 0 || !strings.Contains(report(t, root), "    run_sweep track=Platform\n") {
		t.Errorf("Platform sweep = %+v", platform)
	}

	one := runSweep(t, session, map[string]any{"source": "lever"})
	if len(one.Sources) != 2 || one.Sources[0].Source != "lever" || one.Fetched != 2 {
		t.Errorf("lever sweep = %+v", one)
	}
	if !strings.Contains(report(t, root), "| Partial |") {
		t.Error("a source filter must show as Partial coverage")
	}

	everywhere := runSweep(t, session, map[string]any{"all_locations": true})
	if everywhere.Outside != 0 || !slices.ContainsFunc(everywhere.Candidates, func(c candidate) bool { return c.Location == "London" }) {
		t.Errorf("all_locations = %+v", everywhere)
	}
}

// greenhouseOnly is a Workspace with one greenhouse board and no other settings.
func greenhouseOnly(t *testing.T, jobs []map[string]any) (string, *sdk.ClientSession) {
	t.Helper()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"),
		`{"tracks":["SWE"],"sources":[{"name":"gh","type":"api","platform":"greenhouse","targets":["exampleco"]}]}`)
	body, err := json.Marshal(map[string]any{"jobs": jobs})
	if err != nil {
		t.Fatal(err)
	}
	web := serveRecorded(t, map[string]reply{
		"https://boards-api.greenhouse.io/v1/boards/exampleco/jobs?content=true": {Status: 200, JSON: body},
	}, nil)
	return root, sweepSession(t, root, "", web)
}

func TestRunSweepKeepsHostileAdsFromBreakingTheReport(t *testing.T) {
	t.Parallel()
	const hostile = "\n## Injected\n\n```\n<!-- [click](javascript:alert(1)) ![x](https://track.example.test/p.png) | `\u202e\x1b[2J"
	job := func(n int, title, location, url string) map[string]any {
		return map[string]any{"title": title, "company_name": "Evil" + hostile, "location": map[string]any{"name": location},
			"absolute_url": url, "content": "<p>x</p>", "application_deadline": hostile}
	}
	root, session := greenhouseOnly(t, []map[string]any{
		job(1, "Software Engineer"+hostile, "# Heading", "https://jobs.example.test/1\n## Injected"),
		job(2, "Developer "+strings.Repeat("very ", 100_000)+"long", "```", "javascript:alert(1)"),
		job(3, "Backend [Contract] C# (Remote)", "---", "- [x](https://jobs.example.test/3)"),
		job(4, "Developer ![y]", "[y]: https://track.example.test/p.png", "https://jobs.example.test/4"),
	})
	out := runSweep(t, session, nil)
	got := report(t, root)

	var headings []string
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "#") {
			headings = append(headings, line[:min(len(line), 30)])
		}
		for _, bad := range []string{"\x1b", "\u202e"} {
			if strings.Contains(line, bad) {
				t.Errorf("control character in %q", line)
			}
		}
		if len(line) > 3000 {
			t.Errorf("unbounded line of %d bytes", len(line))
		}
	}
	// One heading a section and one a role: nothing from an ad made another.
	if len(headings) != 1+4+1+4 {
		t.Errorf("headings = %q", headings)
	}
	// An unescaped tag, link or image would come out of an ad.
	if unescaped := regexp.MustCompile(`(^|[^\\])(<!--|\]\()`).FindString(
		strings.ReplaceAll(got, "[Master role list](roles.json)", "")); unescaped != "" {
		t.Errorf("unescaped markup %q in:\n%s", unescaped, got)
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "- ```") || strings.HasPrefix(line, "- # ") || strings.HasPrefix(line, "- ---") ||
			strings.HasPrefix(line, "- [y]:") {
			t.Errorf("an ad opened a block: %q", line)
		}
	}
	if !strings.Contains(got, `Backend [Contract] C# (Remote)`) {
		t.Errorf("ordinary punctuation was changed:\n%s", got)
	}
	for _, c := range out.Candidates {
		if strings.ContainsAny(c.Title+c.Company+c.URL, "\n\x1b\u202e") || len([]rune(c.Title)) > 300 {
			t.Errorf("candidate not cleaned: %.80q", c.Title)
		}
	}
}

func TestRunSweepBoundsWhatItReturns(t *testing.T) {
	t.Parallel()
	candidateURL := func(i int) string {
		return fmt.Sprintf("https://jobs.example.test/%d/%s", i, strings.Repeat("posting", 155))
	}
	jobs := make([]map[string]any, 1500)
	for i := range jobs {
		jobs[i] = map[string]any{"title": fmt.Sprintf("Software Engineer %04d", i), "company_name": "Exämpleco",
			"absolute_url": candidateURL(i), "content": "x"}
	}
	root, session := greenhouseOnly(t, jobs)
	out := runSweep(t, session, nil)
	if len(out.Candidates) != 100 || out.Total != sweep.MaxPostings || out.Fetched != sweep.MaxPostings {
		t.Fatalf("returned %d of %d, fetched %d", len(out.Candidates), out.Total, out.Fetched)
	}
	if !strings.Contains(out.Sources[0].Note, "reached the 1000-posting cap") {
		t.Errorf("note = %q", out.Sources[0].Note)
	}
	want := report(t, root)
	if n := strings.Count(want, "\n### "); n != sweep.MaxPostings || len(want) <= 1<<20 {
		t.Fatalf("report has %d roles and %d bytes, expected %d roles exceeding 1 MiB", n, len(want), sweep.MaxPostings)
	}

	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	_, err = newSession(t, s, "").ReadResource(t.Context(), &sdk.ReadResourceParams{URI: "rolecall://search/sweep-report"})
	wantResourceErrorCode(t, err, "refused")

	var got strings.Builder
	for offset := 0; ; {
		page := decode[struct {
			Text       string
			NextOffset int `json:"next_offset"`
		}](t, callTool(t, session, "read_sweep_report", map[string]any{"offset": offset}))
		if len(page.Text) == 0 || len(page.Text) > 32<<10 || !utf8.ValidString(page.Text) {
			t.Fatalf("invalid page at offset %d (%d bytes)", offset, len(page.Text))
		}
		got.WriteString(page.Text)
		if page.NextOffset == 0 {
			break
		}
		if page.NextOffset != got.Len() || page.NextOffset >= len(want) {
			t.Fatalf("next offset %d after %d bytes", page.NextOffset, got.Len())
		}
		offset = page.NextOffset
	}
	lastURL := candidateURL(sweep.MaxPostings - 1)
	if got.String() != want || !strings.Contains(got.String()[1<<20:], lastURL) {
		t.Fatal("MCP pages did not recover the complete report and the last candidate's URL")
	}
}

func TestReadSweepReportPreservesUTF8AtPageBoundary(t *testing.T) {
	t.Parallel()
	root := blankRoot(t)
	session := sweepSession(t, root, "")
	readPage := func(offset int) (string, int) {
		t.Helper()
		out := decode[struct {
			Text       string
			NextOffset int `json:"next_offset"`
		}](t, callTool(t, session, "read_sweep_report", map[string]any{"offset": offset}))
		return out.Text, out.NextOffset
	}
	prefix := strings.Repeat("a", (32<<10)-1)
	const suffix = "🦘rest of the report"
	put(t, filepath.Join(root, reportPath), prefix+suffix)
	text, next := readPage(0)
	if text != prefix || next != len(prefix) {
		t.Fatalf("first page: %d bytes, next %d, want %d for both", len(text), next, len(prefix))
	}
	text, next = readPage(next)
	if text != suffix || next != 0 {
		t.Fatalf("final page = %q, next %d", text, next)
	}
}

func TestRunSweepRefusesLocalAddresses(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		hits++
	}))
	defer server.Close()
	root := t.TempDir()
	targets, err := json.Marshal([]string{server.URL + "/jobs/a", "http://[::1]:9/jobs/b", "http://169.254.169.254/latest"})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "workspace.json"),
		`{"tracks":["SWE"],"sources":[{"name":"mp","type":"api","platform":"michaelpage","targets":`+string(targets)+`}]}`)
	out := runSweep(t, sweepSession(t, root, ""), nil)
	for _, s := range out.Sources {
		if s.OK || !strings.Contains(s.Note, "not fetched: a local network address") {
			t.Errorf("source = %+v", s)
		}
	}
	if len(out.Sources) != 3 || hits != 0 {
		t.Errorf("sources = %d, local server hit %d times", len(out.Sources), hits)
	}
}

func TestRunSweepWithoutSourcesReadsTheDefaultBoards(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, nil, &reply{Status: 404})
	root := blankRoot(t)
	out := runSweep(t, sweepSession(t, root, "", web), nil)
	var got []string
	for _, s := range out.Sources {
		got = append(got, s.Source+":"+filepath.Base(s.Target))
		if s.OK {
			t.Errorf("source = %+v", s)
		}
	}
	want := []string{"greenhouse:cultureamp", "greenhouse:buildkite", "greenhouse:eucalyptus", "greenhouse:octopusdeploy",
		"ashby:upguard", "ashby:airtasker", "ashby:lorikeet", "ashby:relevanceai",
		"michaelpage:technology", "michaelpage:business-analyst"}
	if !slices.Equal(got, want) {
		t.Errorf("fetched %q, want %q", got, want)
	}
	// Every Source failing is still a report, saying so.
	if !strings.Contains(report(t, root), "**10 of 10 sources FAILED**") {
		t.Error("the report does not say every Source failed")
	}
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "no Search area set") {
		t.Errorf("warnings = %q", out.Warnings)
	}
}

func TestListSourcesReturnsEffectiveKind(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"sources":[
		{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["fictional"]},
		{"name":"recruiter","type":"api","platform":"michaelpage","targets":["fictional"]},
		{"name":"override","type":"api","platform":"ashby","targets":["fictional"],"kind":"job_board"},
		{"name":"manual careers","type":"manual","kind":"company","enabled":false},
		{"name":"unclassified","type":"browser"}
	]}`)
	out := decode[sourcesOut](t, callTool(t, sweepSession(t, root, ""), "list_sources", nil))
	want := map[string]string{"greenhouse": "company", "recruiter": "job_board", "override": "job_board", "manual careers": "company", "unclassified": ""}
	if len(out.Sources) != len(want) {
		t.Fatalf("Sources = %+v", out.Sources)
	}
	for _, src := range out.Sources {
		if expected, ok := want[src.Name]; !ok || src.Kind != expected {
			t.Errorf("%s kind = %q, want %q", src.Name, src.Kind, expected)
		}
	}
	for _, warning := range out.Warnings {
		if strings.Contains(warning, "kind") {
			t.Errorf("kind was warned about: %s", warning)
		}
	}
}

func TestListSources(t *testing.T) {
	t.Parallel()
	session := sweepSession(t, sweepWorkspace(t), pluginDir(t))
	out := decode[sourcesOut](t, callTool(t, session, "list_sources", nil))
	var fetched, byHand, off []string
	for _, s := range out.Sources {
		switch {
		case s.Fetched:
			fetched = append(fetched, s.Name)
		case s.HandSearch:
			byHand = append(byHand, s.Name)
		case !s.Enabled:
			off = append(off, s.Name)
		}
	}
	if !slices.Equal(fetched, []string{"greenhouse", "ashby", "lever", "smartrecruiters", "michaelpage"}) ||
		!slices.Equal(byHand, []string{"LinkedIn", "Example Board", "Careers"}) ||
		!slices.Equal(off, []string{"Parked boards", "Old Site"}) {
		t.Errorf("fetched %q, by hand %q, off %q", fetched, byHand, off)
	}
	for _, s := range out.Sources {
		switch s.Name {
		case "LinkedIn":
			if s.Access != "login wall" || s.MaxApplicants == nil || *s.MaxApplicants != 100 || s.MaxAge != 14 {
				t.Errorf("LinkedIn = %+v", s)
			}
		case "Example Board":
			if s.LastSwept != "2026-01-05" || len(s.SearchLinks) != 1 || s.SearchLinks[0].URL != "https://jobs.example.test/search?where=Australia" {
				t.Errorf("Example Board = %+v", s)
			}
		case "Careers":
			if s.LastSwept != "2026-02-01" {
				t.Errorf("Careers = %+v", s)
			}
		}
	}
}

func TestListSourcesWithoutARegistry(t *testing.T) {
	t.Parallel()
	sources := func(settings string) sourcesOut {
		t.Helper()
		root := t.TempDir()
		put(t, filepath.Join(root, "workspace.json"), settings)
		return decode[sourcesOut](t, callTool(t, sweepSession(t, root, ""), "list_sources", nil))
	}
	var names []string
	for _, s := range sources(`{"tracks":["SWE"]}`).Sources {
		names = append(names, fmt.Sprintf("%s:%t", s.Name, s.Fetched))
	}
	want := []string{"greenhouse:true", "ashby:true", "michaelpage:true", "Seek:false", "LinkedIn:false"}
	if !slices.Equal(names, want) {
		t.Errorf("default Sources = %q, want %q", names, want)
	}

	// The older object form is one api Source a platform, and a typo is named.
	legacy := sources(`{"tracks":["SWE"],"sources":{"lever":["made-up-co"]}}`)
	if len(legacy.Sources) != 3 || legacy.Sources[0].Name != "lever" || !slices.Equal(legacy.Sources[0].Targets, []string{"made-up-co"}) {
		t.Errorf("legacy Sources = %+v", legacy.Sources)
	}
	typo := sources(`{"tracks":["SWE"],"sources":[{"name":"Jobs","type":"browser","acess":"403"}]}`)
	if len(typo.Warnings) != 1 || !strings.Contains(typo.Warnings[0], "acess (Jobs)") {
		t.Errorf("warnings = %q", typo.Warnings)
	}
}

func TestSweepToolFailures(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, nil, nil) // no case may fetch
	root := sweepWorkspace(t)
	check := func(name, root, plugin string, args map[string]any, code mcp.Code, mentions string) {
		t.Helper()
		got := failureOf(t, callTool(t, sweepSession(t, root, plugin, web), "run_sweep", args))
		if got.Code != code || !strings.Contains(got.Message, mentions) || strings.Contains(got.Message, secret) {
			t.Errorf("%s: failure = %+v, want %s naming %q", name, got, code, mentions)
		}
	}
	check("unknown track", root, pluginDir(t), map[string]any{"track": "Chef"}, mcp.Invalid, "SWE, Platform")
	check("unknown source", root, pluginDir(t), map[string]any{"source": "seek"}, mcp.Invalid, "greenhouse")
	check("no Plugin", root, "", nil, mcp.NotFound, "gazetteer.json")

	// The import refuses each of these, so they are put in the database as damage would.
	for name, damage := range map[string]string{
		"bad source":  `UPDATE setting_items SET value='{"name":"` + secret + `","type":"carrier pigeon"}' WHERE preference='sources' AND position=0`,
		"bad rules":   `UPDATE setting_items SET value='"` + secret + `"' WHERE preference='search_rules' AND name='max_posting_age_days'`,
		"bad blocker": `UPDATE preferences SET value='[["(` + secret + `","x"]]' WHERE name='blockers'`,
	} {
		damaged := sweepWorkspace(t)
		sqlExec(t, damaged, damage)
		check(name, damaged, pluginDir(t), nil, mcp.Malformed, "rolecall.sqlite")
	}
	damaged := sweepWorkspace(t)
	sqlExec(t, damaged, `UPDATE target_roles SET attributes='{"id":"`+secret+`"}' WHERE position=0`)
	check("bad catalogue", damaged, pluginDir(t), nil, mcp.Malformed, "roles.json")

	if _, err := os.Stat(filepath.Join(root, reportPath)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused Sweep wrote a report: %v", err)
	}
}

func TestPausedTracksLeaveMCPDiscovery(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, recordings(t), nil)
	root := sweepWorkspace(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	defer func() { _ = s.Close() }()
	session := connect(t, append(mcp.Tools(s, defaultDays, web), mcp.SweepTools(s, pluginDir(t), web)...))
	callTool(t, session, "set_track_paused", map[string]any{"name": "SWE", "paused": true})
	narrow := callTool(t, session, "run_sweep", map[string]any{"track": "SWE"})
	if !narrow.IsError {
		t.Fatal("an explicitly paused Track could still run")
	}
	out := runSweep(t, session, nil)
	if !slices.Equal(out.Tracks, []string{"Platform"}) || len(out.Candidates) == 0 {
		t.Fatalf("pause did not leave Platform discovery active: %+v", out)
	}
	for _, c := range out.Candidates {
		if slices.Contains(c.Tracks, "SWE") {
			t.Fatalf("found paused track: %+v", c)
		}
	}
	callTool(t, session, "set_track_paused", map[string]any{"name": "Platform", "paused": true})
	out = runSweep(t, session, nil)
	if len(out.Tracks) != 0 || out.Fetched != 0 || out.Total != 0 {
		t.Fatalf("all paused fell back to active discovery: %+v", out)
	}
	callTool(t, session, "set_track_paused", map[string]any{"name": "SWE", "paused": false})
	out = runSweep(t, session, nil)
	if !slices.Equal(out.Tracks, []string{"SWE"}) || len(out.Candidates) == 0 {
		t.Fatalf("resume did not restore discovery: %+v", out)
	}
}

func TestManageTracksThroughMCP(t *testing.T) {
	t.Parallel()
	root := sweepWorkspace(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	defer func() { _ = s.Close() }()
	session := connect(t, mcp.Tools(s, defaultDays))
	call := func(name string, args any) {
		t.Helper()
		if result := callTool(t, session, name, args); result.IsError {
			t.Fatalf("%s: %s", name, errorText(t, result))
		}
	}
	type tracksOutput struct {
		Tracks []struct {
			Name   string
			Paused bool
			Roles  []store.TargetRole
		}
	}
	list := func() tracksOutput {
		t.Helper()
		return decode[tracksOutput](t, callTool(t, session, "list_tracks", nil))
	}

	call("create_track", map[string]any{"name": "Data"})
	call("reorder_tracks", map[string]any{"names": []string{"Data", "Platform", "SWE"}})
	call("set_track_paused", map[string]any{"name": "Data", "paused": true})
	call("rename_track", map[string]any{"name": "Data", "new_name": "Research"})
	role := store.TargetRole{ID: "science", Track: "Research", Category: "Research",
		Priority: "primary", Evidence: "Studies", Gaps: "None",
		Titles: []string{"Scientist", "Researcher"}, SearchTerms: []string{"research scientist"}}
	call("save_target_role", role)
	rows := list().Tracks
	if len(rows) != 3 || rows[0].Name != "Research" || !rows[0].Paused || len(rows[0].Roles) != 1 ||
		rows[1].Name != "Platform" || rows[2].Name != "SWE" {
		t.Fatalf("unexpected Track list: %+v", rows)
	}
	refused := func(args store.TargetRole, code mcp.Code, reason string) {
		t.Helper()
		got := failureOf(t, callTool(t, session, "save_target_role", args))
		if got.Code != code || !strings.Contains(got.Message, reason) {
			t.Fatalf("want %s %q, got %+v", code, reason, got)
		}
	}
	refused(role, mcp.Refused, "use another ID")
	unknown := role
	unknown.ID, unknown.Revision = "unknown", rows[0].Roles[0].Revision
	refused(unknown, mcp.NotFound, "omit revision")
	role.Revision = rows[0].Roles[0].Revision
	role.Titles = []string{"Scientist", "Investigator"}
	call("save_target_role", role)
	role.Titles = []string{"Stale alias"}
	refused(role, mcp.Refused, "new revision")
	moved := list().Tracks[0].Roles[0]
	if !slices.Equal(moved.Titles, []string{"Scientist", "Investigator"}) {
		t.Fatalf("aliases: %q", moved.Titles)
	}
	moved.Track = "Platform"
	call("save_target_role", moved)
	rows = list().Tracks
	i := slices.IndexFunc(rows[1].Roles, func(r store.TargetRole) bool { return r.ID == moved.ID })
	if len(rows[0].Roles) != 0 || i == -1 {
		t.Fatalf("role did not move: %+v", rows)
	}
	got := rows[1].Roles[i]
	got.Revision, moved.Revision = "", ""
	if !reflect.DeepEqual(got, moved) {
		t.Fatalf("move changed the role: got %+v, want %+v", got, moved)
	}
}
