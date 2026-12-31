package sweep_test

// The run itself: its time limit, cancellation and Search area. internal/mcp/tests holds
// the whole-report comparison with sweep.py.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// serve answers every fetch of the Fetcher it returns with answer.
func serve(answer roundTripper) sweep.Fetcher {
	return sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper { return answer }}
}

func ok(r *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

// hang never answers: it waits for the request to be given up on.
func hang(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

const twoBoards = `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first","second"]}]}`

// openWorkspace imports a Workspace with these settings.
func openWorkspace(t *testing.T, settings string) (*store.Store, string) {
	t.Helper()
	return openWorkspaceWith(t, settings, nil)
}

// openWorkspaceWith is openWorkspace with files (paths from the root, and their text) written
// first, since the import reads jobs/ and the catalogue once, when it opens.
func openWorkspaceWith(t *testing.T, settings string, files map[string]string) (*store.Store, string) {
	t.Helper()
	s, root, err := tryWorkspace(t, settings, files)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

// tryWorkspace is openWorkspaceWith that hands back the import's refusal.
func tryWorkspace(t *testing.T, settings string, files map[string]string) (*store.Store, string, error) {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), settings)
	for rel, text := range files {
		write(t, filepath.Join(root, filepath.FromSlash(rel)), text)
	}
	s, err := store.OpenWorkspace(root)
	t.Cleanup(func() { _ = s.Close() })
	return s, root, err
}

func TestRunReportsWhatItsTimeLimitLeftUnfetched(t *testing.T) {
	t.Parallel()
	web := serve(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "first") {
			return ok(r, `[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/1"}]`), nil
		}
		return hang(r)
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first","slow","never"]}]}`)
	started := time.Now()
	result, err := web.Run(t.Context(), s, sweep.Request{TimeLimit: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
	if len(result.ToAssess) != 1 || len(result.Health) != 3 || !result.Health[0].OK {
		t.Fatalf("result = %+v", result)
	}
	for _, h := range result.Health[1:] {
		if h.OK || !strings.Contains(h.Note, "time limit ran out") {
			t.Errorf("health = %+v", h)
		}
	}
}

func TestRunCancelledWritesNothing(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	asked := 0
	web := serve(func(r *http.Request) (*http.Response, error) {
		asked++
		cancel()
		return hang(r)
	})
	s, root := openWorkspace(t, twoBoards)
	if _, err := web.Run(ctx, s, sweep.Request{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if asked != 1 {
		t.Errorf("fetched %d times after cancelling", asked)
	}
	if _, err := os.Stat(filepath.Join(root, "jobs", "sweep-candidates.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a cancelled Sweep wrote a report: %v", err)
	}
}

// The cases of plugin/tests/test_sweep.py's Search area tests, through a whole run.
func TestRunAppliesTheSearchArea(t *testing.T) {
	t.Parallel()
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		remote, location string
		kept, recognised bool
	}{
		{"", "Sydney, NSW", true, true},
		{"", "BRISBANE", true, true},
		{"", "London", false, true},
		{"", "Auckland, New Zealand", false, true},
		{"", "Melbourne, Florida, United States", false, true},
		{"", "San Jose, CR", false, true},
		{"", "Austinmer", true, false},
		{"", "Gotham", true, false},
		{"", "", true, false},
		{"", "Remote", true, true},
		{"", "On-site", true, true},
		{"", "Hybrid - Head Office", true, false},
		{"", "Remote - US only", false, true},
		{"in-places", "Remote, APAC", true, true},
		{"anywhere", "Remote - US only", true, true},
		{"no", "Remote, Australia", false, true},
	}
	for _, c := range cases {
		s, _ := openWorkspace(t, `{"tracks":["SWE"],"search_area":{"places":["Australia"],"remote":"`+c.remote+`"},`+
			`"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`)
		web := serve(func(r *http.Request) (*http.Response, error) {
			return ok(r, `[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/1","categories":{"location":"`+c.location+`"}}]`), nil
		})
		result, err := web.Run(t.Context(), s, sweep.Request{Plugin: plugin})
		if err != nil {
			t.Fatal(err)
		}
		if kept := len(result.ToAssess) == 1; kept != c.kept || kept && (result.Unrecognised == 0) != c.recognised {
			t.Errorf("remote %q, %q: kept %t, unrecognised %d; want kept %t, recognised %t",
				c.remote, c.location, kept, result.Unrecognised, c.kept, c.recognised)
		}
	}
}

// Under in-country a remote role may name the country of a Place; other roles may not.
func TestRunKeepsRemoteRolesInMyCountry(t *testing.T) {
	t.Parallel()
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	// The shipped gazetteer lists no name under two countries.
	ambiguous := t.TempDir()
	if err := os.WriteFile(filepath.Join(ambiguous, "gazetteer.json"), []byte(`{"countries":{
		"Freedonia":{"places":["Springfield"]},"Sylvania":{"places":["Springfield"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	const cities = `"Melbourne","Sydney"`
	cases := []struct {
		plugin, places, location string
		kept                     bool
	}{
		{plugin, cities, "Remote", true},
		{plugin, cities, "Remote, Australia", true},
		{plugin, cities, "Remote - AU", true},
		{plugin, cities, "Remote (Perth)", true},
		{plugin, cities, "Remote, APAC", true},
		{plugin, cities, "Remote - US or Australia", true},
		{plugin, cities, "Remote - Gotham", true},
		{plugin, cities, "Remote - US only", false},
		{plugin, cities, "Remote, EMEA", false},
		{plugin, cities, "Perth, WA", false},
		{plugin, cities, "Hybrid - Australia", false},
		{plugin, `"melbourne"`, "Remote, Australia", true},
		{plugin, `"USA"`, "Remote, United States", true},
		{plugin, `"APAC"`, "Remote, Australia", true},
		{plugin, `"APAC"`, "Remote, US", false},
		{plugin, `"Gotham"`, "Remote, Australia", false},
		{ambiguous, `"Springfield"`, "Remote, Freedonia", false},
		{ambiguous, `"Springfield"`, "Remote, Sylvania", false},
	}
	for _, c := range cases {
		s, _ := openWorkspace(t, `{"tracks":["SWE"],"search_area":{"places":[`+c.places+`],"remote":"in-country"},`+
			`"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`)
		web := serve(func(r *http.Request) (*http.Response, error) {
			return ok(r, `[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/1","categories":{"location":"`+c.location+`"}}]`), nil
		})
		result, err := web.Run(t.Context(), s, sweep.Request{Plugin: c.plugin})
		if err != nil {
			t.Fatal(err)
		}
		if kept := len(result.ToAssess) == 1; kept != c.kept {
			t.Errorf("places %s, %q: kept %t, want %t", c.places, c.location, kept, c.kept)
		}
	}
}

// An ad URL is compared by the store's key (SCHEMA.md, Ad URL): tracking parameters are
// dropped, but the parameter naming the ad is not, as sweep.py's norm_url drops it.
func TestRunKeepsAdsApartByTheStoresURLKey(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspaceWith(t, `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`,
		map[string]string{"jobs/SWE/saved/meta.yml": "schema: 1\ntitle: Saved\ncompany: Exampleco\ntrack: SWE\n" +
			"url: http://www.jobs.example.test/careers?gh_jid=1&utm_source=mail\n" +
			"status_log:\n  - {status: Dismissed, at: 2026-01-10}\n"})
	web := serve(func(r *http.Request) (*http.Response, error) {
		var jobs []string
		for i, query := range []string{"gh_jid=1", "gh_jid=2", "gh_jid=3", "gh_jid=3&utm_source=feed"} {
			jobs = append(jobs, fmt.Sprintf(`{"text":"Software Engineer %d","hostedUrl":"https://jobs.example.test/careers?%s"}`, i, query))
		}
		return ok(r, "["+strings.Join(jobs, ",")+"]"), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, role := range result.ToAssess {
		kept = append(kept, role.Title)
	}
	if !slices.Equal(kept, []string{"Software Engineer 1", "Software Engineer 2"}) || result.Known != 1 {
		t.Errorf("kept %q, %d already captured", kept, result.Known)
	}
}

func TestRunKeepsDistinctOpeningsWithTheSameTitle(t *testing.T) {
	const settings = `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["acme"]}]}`
	meta := "schema: 1\ntitle: Software Engineer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: " + time.Now().Format(time.DateOnly) + "}\n"
	const first = "https://jobs.example.test/acme/4811"
	const second = "https://jobs.example.test/acme/4812"
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, fmt.Sprintf(`[
			{"text":"Software Engineer","hostedUrl":%q},
			{"text":"Software Engineer","hostedUrl":%q}
		]`, first, second)), nil
	})
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string
		known int
	}{
		{name: "two fresh openings", want: []string{first, second}},
		{name: "first opening already saved", files: map[string]string{
			"jobs/SWE/saved/meta.yml": meta + "url: " + first + "\n",
		}, want: []string{second}, known: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openWorkspaceWith(t, settings, tc.files)
			result, err := web.Run(t.Context(), s, sweep.Request{})
			if err != nil {
				t.Fatal(err)
			}
			var kept []string
			for _, role := range result.ToAssess {
				kept = append(kept, role.URL)
			}
			if !slices.Equal(kept, tc.want) || result.Known != tc.known {
				t.Errorf("kept %v, counted %d known, want %v with %d known", kept, result.Known, tc.want, tc.known)
			}
		})
	}
}

func TestRunKeepsGreenhouseOpeningsWithIDsInBothPathAndQuery(t *testing.T) {
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["acme"]}]}`)
	const first = "https://jobs.example.test/careers/4811001?gh_jid=4811001"
	const second = "https://jobs.example.test/careers/4822002?gh_jid=4822002"
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, fmt.Sprintf(`{"jobs":[
			{"title":"Software Engineer (Payments)","absolute_url":%q},
			{"title":"Software Engineer (Search)","absolute_url":%q}
		]}`, first, second)), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, role := range result.ToAssess {
		kept = append(kept, role.URL)
	}
	if !slices.Equal(kept, []string{first, second}) {
		t.Errorf("kept %v, want both openings", kept)
	}
}

func TestRunMatchesTheStoreWhenOnlyAnotherHostHasTheOpening(t *testing.T) {
	const settings = `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["acme"]}]}`
	meta := "schema: 1\ntitle: Software Engineer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: " + time.Now().Format(time.DateOnly) + "}\n"
	const address = "https://jobs.example.test/acme/4812"
	s, _ := openWorkspaceWith(t, settings, map[string]string{
		"jobs/SWE/first/meta.yml": meta + "url: https://jobs.example.test/acme/4811\n",
		"jobs/SWE/board/meta.yml": meta + "url: https://board.example.test/job/9811\n",
	})
	match, err := s.DuplicateCheck().Find(map[string]string{
		"company": "Acme", "title": "Software Engineer", "url": address,
	}, "")
	if err != nil || match == nil || filepath.Base(match.Folder) != "board" {
		t.Fatalf("store match = %+v (%v), want the listing on the other host", match, err)
	}
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, fmt.Sprintf(`[{"text":"Software Engineer","hostedUrl":%q}]`, address)), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToAssess) != 0 || result.Known != 1 {
		t.Errorf("kept %d, counted %d known, want zero kept and one known", len(result.ToAssess), result.Known)
	}
}

// An ad saved under the employer's own url is still the listing named in aggregator_url,
// which capture_lead would refuse to save again.
func TestRunDropsAdsCapturedFromTheSameListing(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspaceWith(t, `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`,
		map[string]string{"jobs/SWE/saved/meta.yml": "schema: 1\ntitle: Saved\ncompany: Exampleco\ntrack: SWE\n" +
			"url: https://employer.example.test/careers/1\n" +
			"aggregator_url: https://jobs.example.test/first/1\n" +
			"status_log:\n  - {status: Lead, at: 2026-01-10}\n"})
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, `[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/first/1"}]`), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToAssess) != 0 || result.Known != 1 {
		t.Errorf("kept %d, %d already captured", len(result.ToAssess), result.Known)
	}
}

// One role listed under "Acme" on one board and "Acme Pty Ltd" on another, with different
// addresses, is one role in the run.
func TestRunKeepsOneRoleListedUnderPtyLtdAndPlainName(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["acme","acme-pty-ltd"]}]}`)
	web := serve(func(r *http.Request) (*http.Response, error) {
		board := "acme"
		if strings.Contains(r.URL.Path, "acme-pty-ltd") {
			board = "acme-pty-ltd"
		}
		return ok(r, fmt.Sprintf(`[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/%s/1"}]`, board)), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToAssess) != 1 {
		t.Errorf("kept %d roles, want 1: %+v", len(result.ToAssess), result.ToAssess)
	}
}

// exclude_titles drops a role by its title and counts it among the filtered total, without
// touching one whose title does not match.
func TestRunExcludesTitlesAndCountsThem(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"search_rules":{"exclude_titles":["Software"]},
		"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`)
	web := serve(func(r *http.Request) (*http.Response, error) {
		var jobs []string
		for i, title := range []string{"Software Engineer", "Backend Engineer"} {
			jobs = append(jobs, fmt.Sprintf(`{"text":%q,"hostedUrl":"https://jobs.example.test/%d"}`, title, i))
		}
		return ok(r, "["+strings.Join(jobs, ",")+"]"), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, role := range result.ToAssess {
		kept = append(kept, role.Title)
	}
	if !slices.Equal(kept, []string{"Backend Engineer"}) {
		t.Errorf("kept %q, want only Backend Engineer", kept)
	}
	if len(result.Filtered) != 1 || result.Filtered[0].Reason != store.FilterTitle || result.Filtered[0].Title != "Software Engineer" {
		t.Errorf("filtered = %+v", result.Filtered)
	}
	report, _, err := s.ReadSweepReport(0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "1 filtered by rules") || !strings.Contains(string(report), "| title | 1 |") {
		t.Errorf("the report does not count the title rule:\n%s", report)
	}
}

func TestRunRefusesNonListTitleExclusions(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "workspace.json"), `{"search_rules":{"exclude_titles":false}}`)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SweepSettings(sweep.CompileBlockers); err == nil || !strings.Contains(err.Error(), "search_rules.exclude_titles") {
		t.Fatalf("SweepSettings returned %v, want an exclude_titles error", err)
	}
}

// With no title patterns set, a role is kept whatever its title.
func TestRunKeepsTitlesWithNoExclusion(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`)
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, `[{"text":"Backend Engineer","hostedUrl":"https://jobs.example.test/1"}]`), nil
	})
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ToAssess) != 1 || len(result.Filtered) != 0 {
		t.Errorf("kept %d, filtered %d", len(result.ToAssess), len(result.Filtered))
	}
}

func TestRunOrdersByThePreferredPlaceWithoutChangingWhatIsKept(t *testing.T) {
	t.Parallel()
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	web := serve(func(r *http.Request) (*http.Response, error) {
		var postings []string
		for i, p := range []struct{ title, location, text string }{
			{"Software Engineer A", "Melbourne", "A permanent role."},
			{"Software Engineer B", "Sydney, NSW", "A permanent role."},
			{"Software Engineer C", "Melbourne", "A 6-month contract."},
			{"Software Engineer D", "Sydneyham", "A permanent role."},
			{"Software Engineer E", "sydney", "A permanent role."},
			{"Software Engineer F", "London", "A permanent role."},
		} {
			postings = append(postings, fmt.Sprintf(`{"text":%q,"hostedUrl":"https://jobs.example.test/%d","categories":{"location":%q},"descriptionPlain":%q}`,
				p.title, i, p.location, p.text))
		}
		return ok(r, "["+strings.Join(postings, ",")+"]"), nil
	})
	titles := func(preferred string) []string {
		t.Helper()
		s, _ := openWorkspace(t, `{"tracks":["SWE"],"search_area":{"places":["Sydney","Australia"]`+preferred+`},`+
			`"sources":[{"name":"lever","type":"api","platform":"lever","targets":["first"]}]}`)
		result, err := web.Run(t.Context(), s, sweep.Request{Plugin: plugin})
		if err != nil {
			t.Fatal(err)
		}
		report, _, err := s.ReadSweepReport(0, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		at := 0
		for _, role := range result.ToAssess {
			letter := strings.TrimPrefix(role.Title, "Software Engineer ")
			out = append(out, letter)
			next := strings.Index(string(report), "### "+role.Title)
			if next < at {
				t.Errorf("the report does not keep the order at %s", role.Title)
			}
			at = next
		}
		return out
	}
	if got, want := titles(""), []string{"C", "A", "B", "D", "E"}; !slices.Equal(got, want) {
		t.Errorf("without a preferred place: %v, want %v", got, want)
	}
	if got, want := titles(`,"preferred_place":"Sydney"`), []string{"C", "B", "E", "A", "D"}; !slices.Equal(got, want) {
		t.Errorf("with Sydney preferred: %v, want %v", got, want)
	}
}
