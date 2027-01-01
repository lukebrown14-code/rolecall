package sweep_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

func listed(t *testing.T, s *store.Store, name string) sweep.ListedSource {
	t.Helper()
	listing, err := sweep.ListSources(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range listing.Sources {
		if src.Name == name {
			return src
		}
	}
	t.Fatalf("no Source %q", name)
	return sweep.ListedSource{}
}

func TestAConfirmationLastsThirtyDays(t *testing.T) {
	s, _ := openWorkspace(t, `{"sources":[{"name":"Board","type":"browser","url":"https://a.example.test"}]}`)
	board := listed(t, s, "Board")
	if board.Trust.Label != sweep.LabelUnconfirmed {
		t.Errorf("label = %q before any confirmation", board.Trust.Label)
	}
	for days, want := range map[int]string{0: sweep.LabelConfirmed, 30: sweep.LabelConfirmed, 31: sweep.LabelCheckAgain} {
		if err := s.ConfirmSource(board.RegistrySource, time.Now().AddDate(0, 0, -days)); err != nil {
			t.Fatal(err)
		}
		if got := listed(t, s, "Board").Trust.Label; got != want {
			t.Errorf("after %d days: %q, want %q", days, got, want)
		}
	}
}

func TestWhatASourceNeedsBeforeItCanBeConfirmed(t *testing.T) {
	s, root := openWorkspace(t, `{"sources":[{"name":"Board","type":"browser","url":"https://a.example.test"}]}`)
	needs := func(want string) {
		t.Helper()
		if got := listed(t, s, "Board").NotConfirmable(); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("NotConfirmable = %q, want %q", got, want)
		}
	}
	none, clock := 0, time.Now().Add(-time.Hour)
	record := func(r sweep.ManualResult) {
		t.Helper()
		clock = clock.Add(time.Minute)
		r.Source, r.Query = "board", "engineer"
		if _, err := sweep.RecordManual(s, []sweep.ManualResult{r}, clock); err != nil {
			t.Fatal(err)
		}
	}
	needs("No search of this job board is recorded yet")
	record(sweep.ManualResult{Status: sweep.ManualSearched, Count: &none})
	needs("no link to its results")
	record(sweep.ManualResult{Status: sweep.ManualSearched, Count: &none, ResultsURL: "https://a.example.test/?q=engineer"})
	needs("") // 0 jobs is something to compare
	record(sweep.ManualResult{Status: sweep.ManualBlocked, Note: "login wall"})
	needs("")
	if got := listed(t, s, "Board").Trust; !strings.Contains(got.Problem, "login wall") || got.SucceededOn == "" {
		t.Errorf("a blocked search does not show: %+v", got)
	}
	record(sweep.ManualResult{Status: sweep.ManualSearched, Count: &none, ResultsURL: "https://b.example.test/?q=engineer"})
	needs("goes to b.example.test, which is not this job board’s site (a.example.test)")
	// The search was of the old address, so it says nothing of the new one.
	if err := s.UpdateSource("Board", store.Source{Name: "Board", Type: store.SourceBrowser, URL: "https://b.example.test"}); err != nil {
		t.Fatal(err)
	}
	needs("has changed since the last recorded search")

	if err := s.UpdateSource("Board", store.Source{Name: "Board", Type: store.SourceBrowser}); err != nil {
		t.Fatal(err)
	}
	record(sweep.ManualResult{Status: sweep.ManualSearched, Count: &none, ResultsURL: "https://b.example.test/?q=engineer"})
	needs("Add its Listing URL under Edit details")

	// What is on disk is read as untrusted too.
	write(t, filepath.Join(root, "jobs", "manual-sweeps", "2999-01-01-x.json"), `{"recorded_at":"2999-01-01T00:00:00Z","date":"2999-01-01","results":[
		{"source":"Board","query":"a\u202eb","status":"searched","count":1,"results_url":"javascript:alert(1)","jobs":[{"title":"T","url":"data:text/html,x"}]}]}`)
	got := listed(t, s, "Board").Trust.Search
	if got.ResultsURL != "" || got.Jobs[0].URL != "" || got.Query != "ab" {
		t.Errorf("a hostile record was kept: %+v", got)
	}
}

// Jobs found counts what passed the Owner's rules, however the Sweep was narrowed, and a
// failed read shows without taking the last success away.
func TestAnAPISourceIsCheckedOnlyAfterASuccessfulRead(t *testing.T) {
	broken := false
	web := serve(func(r *http.Request) (*http.Response, error) {
		if broken {
			return ok(r, `{"ok":false}`), nil
		}
		return ok(r, `[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/1"},
			{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/2","descriptionPlain":"COBOL needed"},
			{"text":"Chef","hostedUrl":"https://jobs.example.test/3"},
			{"text":"Principal Software Engineer","hostedUrl":"https://jobs.example.test/4"}]`), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"blockers":["COBOL"],"search_rules":{"exclude_titles":["principal"]},"sources":[{"name":"lever","type":"api","platform":"lever","targets":["acme"]}]}`)
	if got := listed(t, s, "lever").Trust; got.Label != sweep.LabelUnconfirmed || got.Boards[0].SearchedOn != "" || got.Boards[0].Found != nil {
		t.Errorf("before a read = %+v", got)
	}
	run := func() sweep.BoardTrust {
		t.Helper()
		if _, err := web.Run(t.Context(), s, sweep.Request{}); err != nil {
			t.Fatal(err)
		}
		return listed(t, s, "lever").Trust.Boards[0]
	}
	today := time.Now().Format(time.DateOnly)
	if got := run(); got.Found == nil || *got.Found != 1 || got.SucceededOn != today || listed(t, s, "lever").Trust.Label != sweep.LabelChecked {
		t.Errorf("after a read = %+v", got)
	}
	broken = true
	if got := run(); got.Found == nil || *got.Found != 1 || got.SucceededOn != today || got.Problem == "" || listed(t, s, "lever").Trust.Label != sweep.LabelUnconfirmed {
		t.Errorf("after a failed read = %+v", got)
	}
}

func TestTheReportShowsTheLabel(t *testing.T) {
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"Board","type":"browser"},{"name":"Other","type":"manual"}]}`)
	if err := s.ConfirmSource(listed(t, s, "Board").RegistrySource, time.Now()); err != nil {
		t.Fatal(err)
	}
	result, err := serve(hang).Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(result.Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("- **Board** — browser · access: unknown · Confirmed by you, %s\n", time.Now().Format(time.DateOnly)),
		"- **Other** — manual · access: unknown · Unconfirmed\n",
	} {
		if !strings.Contains(string(report), want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
}

// Rolecall reading the board itself says nothing of the search the Owner compared, until it
// has read all of it.
func TestAConfirmedSourceThatBecomesAPIWantsCheckingAgain(t *testing.T) {
	s, _ := openWorkspace(t, `{"sources":[{"name":"Board","type":"browser","url":"https://a.example.test"}]}`)
	if err := s.ConfirmSource(listed(t, s, "Board").RegistrySource, time.Now()); err != nil {
		t.Fatal(err)
	}
	read := func(at time.Time) {
		t.Helper()
		reads := map[string]map[string]store.BoardRead{"lever": {"acme": {At: at, SucceededAt: at}, "other": {At: at, SucceededAt: at}}}
		if err := s.RecordBoardReads(reads); err != nil {
			t.Fatal(err)
		}
	}
	read(time.Now().Add(-time.Hour)) // by another Source, before this one took the boards over
	if err := s.UpdateSource("Board", store.Source{Name: "Board", Type: store.SourceAPI, Platform: "lever", Targets: []string{"acme", "other"}}); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, s, "Board").Trust; got.Label != sweep.LabelCheckAgain || got.ConfirmedOn != time.Now().Format(time.DateOnly) {
		t.Errorf("after the change = %+v, want Check again", got)
	}
	read(time.Now().Add(time.Minute))
	if got := listed(t, s, "Board").Trust; got.Label != sweep.LabelChecked {
		t.Errorf("after a full read = %+v, want Checked by Rolecall", got)
	}
}

func TestASourcesOwnAgeLimitGoesByItsName(t *testing.T) {
	posted := time.Now().AddDate(0, 0, -10).UnixMilli()
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, fmt.Sprintf(`[{"text":"Software Engineer","hostedUrl":"https://jobs.example.test/1","createdAt":%d}]`, posted)), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"Fictional Labs careers","type":"api","platform":"lever","targets":["acme"],"rules":{"max_posting_age_days":5}}]}`)
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if h := result.Health[0]; len(result.Filtered) != 1 || len(result.ToAssess) != 0 || h.Found != 0 {
		t.Errorf("filtered %+v, to assess %+v, health %+v; want the old role left out", result.Filtered, result.ToAssess, h)
	}
}

func TestTheReportAndTheListAgreeOnLabels(t *testing.T) {
	web := serve(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "gone") {
			return ok(r, `{"ok":false}`), nil
		}
		return ok(r, `[]`), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[
		{"name":"Half","type":"api","platform":"lever","targets":["acme","gone"]},
		{"name":"Whole","type":"api","platform":"lever","targets":["acme"]},
		{"name":"Off","type":"api","platform":"ashby","targets":["acme"],"enabled":false},
		{"name":"Hand","type":"manual","enabled":false}]}`)
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(result.Report)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct{ label, line string }{
		"Half":  {sweep.LabelUnconfirmed, "- **Half** — Unconfirmed\n"},
		"Whole": {sweep.LabelChecked, "- **Whole** — Checked by Rolecall\n"},
		"Off":   {sweep.LabelUnconfirmed, "- **Off** (disabled) — Unconfirmed\n"},
		"Hand":  {sweep.LabelUnconfirmed, "- ~~Hand~~ (disabled) · Unconfirmed\n"},
	} {
		if got := listed(t, s, name).Trust.Label; got != want.label {
			t.Errorf("%s is listed as %q, want %q", name, got, want.label)
		}
		if !strings.Contains(string(report), want.line) {
			t.Errorf("the report lacks %q:\n%s", want.line, report)
		}
	}
	if strings.Count(string(report), sweep.LabelChecked) != 1 {
		t.Errorf("a board has a label of its own:\n%s", report)
	}
}

// The default hand searches are on no list the Owner can edit, so Rolecall knows their sites.
func TestTheDefaultHandSearchesCanBeConfirmed(t *testing.T) {
	const catalogue = `{"version":1,"manual_search_sources":["seek","Careers pages"],"roles":[
		{"id":"analyst","category":"Data","track":"SWE","evidence":"none","gaps":"none","titles":["Analyst"],"search_terms":["analyst"],"priority":"primary"}]}`
	record := func(s *store.Store, name, link string, at time.Time) sweep.ListedSource {
		t.Helper()
		none := 0
		if _, err := sweep.RecordManual(s, []sweep.ManualResult{{Source: name, Query: "engineer", Status: sweep.ManualSearched, Count: &none, ResultsURL: link}}, at); err != nil {
			t.Fatal(err)
		}
		return listed(t, s, name)
	}
	defaults, _ := openWorkspace(t, `{"tracks":["SWE"]}`)
	catalogued, _ := openWorkspaceWith(t, `{"tracks":["SWE"]}`, map[string]string{"jobs/roles.json": catalogue})
	now := time.Now()
	for i, c := range []struct {
		s          *store.Store
		name, link string
	}{
		{defaults, "Seek", "https://www.seek.com.au/engineer-jobs"},
		{defaults, "LinkedIn", "https://au.linkedin.com/jobs/search?keywords=engineer"},
		{catalogued, "seek", "https://seek.com.au/engineer-jobs"},
	} {
		at := now.Add(time.Duration(2*i) * time.Second)
		if got := record(c.s, c.name, "https://elsewhere.example.test/", at).NotConfirmable(); !strings.Contains(got, "goes to elsewhere.example.test") {
			t.Errorf("%s from another site: %q", c.name, got)
		}
		board := record(c.s, c.name, c.link, at.Add(time.Second))
		if got := board.NotConfirmable(); got != "" {
			t.Errorf("%s from %s: %q", c.name, c.link, got)
			continue
		}
		if err := sweep.Confirm(t.Context(), c.s, c.name, board.Trust.Search.ID, now); err != nil {
			t.Fatal(err)
		}
		if got := listed(t, c.s, c.name).Trust.Label; got != sweep.LabelConfirmed {
			t.Errorf("%s = %q after the Owner confirmed it", c.name, got)
		}
	}
	// Adding a first board of one's own drops the default ones, so nothing suggests it.
	if got := record(catalogued, "Careers pages", "https://a.example.test/", now.Add(time.Minute)).NotConfirmable(); !strings.Contains(got, "role catalogue") || strings.Contains(got, "Add ") || strings.Contains(got, "add the") {
		t.Errorf("a catalogue Source with no address: %q", got)
	}
}

// Files already written by newer servers can still contain an older client's count.
func TestSavedManualCounts(t *testing.T) {
	s, root := openWorkspace(t, `{"sources":[{"name":"Board","type":"browser","url":"https://a.example.test"}]}`)
	count := func(n *int) string {
		if n == nil {
			return ""
		}
		return fmt.Sprint(*n)
	}
	for _, tc := range []struct {
		fields          string
		found, reported string
	}{
		{`"count":14,"jobs":null,"site_total":null`, "", "14"},
		{`"count":14,"results_url":"https://a.example.test/jobs"`, "", "14"},
		{`"count":1,"site_total":14`, "1", ""},
		{`"count":2,"jobs":[{"title":"Engineer"}]`, "2", ""},
		{`"count":0`, "0", ""},
		{`"count":null`, "", ""},
		{`"count":-1`, "", ""},
		{`"count":14,"jobs":[]`, "", "14"},
		{`"jobs":[]`, "", ""},
	} {
		write(t, filepath.Join(root, "jobs", "manual-sweeps", "2020-01-01-test.json"),
			`{"date":"2020-01-01","results":[{"source":"Board","status":"searched","source_address":"saved",`+tc.fields+`}]}`)
		got := listed(t, s, "Board").Trust
		if got.SucceededOn != "2020-01-01" || count(got.Found) != tc.found || count(got.Reported) != tc.reported {
			t.Errorf("%s: found %q, reported %q, want %q and %q", tc.fields, count(got.Found), count(got.Reported), tc.found, tc.reported)
		}
	}
}

// With nothing saved and nothing blocked, a board's jobs found are the roles to assess, so
// both must tell two postings apart by the same rules.
func TestJobsFoundAndTheRolesToAssessAgree(t *testing.T) {
	plugin := filepath.Join("..", "..", "..", "plugin")
	text := strings.Repeat("Design and maintain the fictional payment platform. ", 6)
	posting := func(title, id, place, text string) string {
		return fmt.Sprintf(`{"text":%q,"hostedUrl":"https://jobs.example.test/acme/%s","categories":{"location":%q},"descriptionPlain":%q}`, title, id, place, text)
	}
	for name, c := range map[string]struct {
		want     int
		postings []string
	}{
		"two openings of one title": {2, []string{posting("Software Engineer", "4811", "Melbourne", ""), posting("Software Engineer", "4812", "Melbourne", "")}},
		"one opening listed twice":  {1, []string{posting("Software Engineer", "4811", "Melbourne", ""), posting("Software Engineer", "4811", "Melbourne", "")}},
		"a note after the title":    {1, []string{posting("Software Engineer", "careers", "Melbourne", ""), posting("Software Engineer (Payments)", "team", "Melbourne", "")}},
		"one text, two titles":      {1, []string{posting("Software Engineer", "4811", "Melbourne", text), posting("Backend Engineer", "4812", "Melbourne", text)}},
		"the first is elsewhere":    {1, []string{posting("Software Engineer", "careers", "Perth", ""), posting("Software Engineer", "team", "Melbourne", "")}},
	} {
		web := serve(func(r *http.Request) (*http.Response, error) {
			return ok(r, "["+strings.Join(c.postings, ",")+"]"), nil
		})
		s, _ := openWorkspace(t, `{"tracks":["SWE"],"search_area":{"places":["Melbourne"]},"sources":[{"name":"lever","type":"api","platform":"lever","targets":["acme"]}]}`)
		result, err := web.Run(t.Context(), s, sweep.Request{Plugin: plugin})
		if err != nil {
			t.Fatal(err)
		}
		if found := result.Health[0].Found; found != c.want || len(result.ToAssess) != c.want {
			t.Errorf("%s: %d jobs found and %d to assess, want %d of each", name, found, len(result.ToAssess), c.want)
		}
		// Once saved, a role is still one the board showed.
		if name == "one opening listed twice" {
			role := result.ToAssess[0]
			if _, err := s.Create(store.CreateFields{Company: role.Company, Title: role.Title, Track: "SWE", URL: role.URL}, time.Now()); err != nil {
				t.Fatal(err)
			}
			if result, err = web.Run(t.Context(), s, sweep.Request{Plugin: plugin}); err != nil || result.Health[0].Found != 1 || result.Known != 1 {
				t.Errorf("a saved role: %d jobs found and %d known (%v), want 1 of each", result.Health[0].Found, result.Known, err)
			}
		}
	}
}
