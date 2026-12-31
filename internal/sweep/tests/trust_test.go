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
	// The search was of the old address, so it says nothing of the new one.
	if err := s.UpdateSource("Board", store.Source{Name: "Board", Type: store.SourceBrowser, URL: "https://b.example.test"}); err != nil {
		t.Fatal(err)
	}
	needs("has changed since the last recorded search")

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
