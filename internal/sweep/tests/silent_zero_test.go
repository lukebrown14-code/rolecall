package sweep_test

// A board that changed its replies must never look like a board with no jobs.

import (
	"errors"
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

// saved is a reply saved under testdata/replies.
func saved(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "replies", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAnUnexpectedReplyFailsAndAnEmptyOneDoesNot(t *testing.T) {
	const mpPage = "https://www.michaelpage.com.au/jobs/technology"
	for platform, c := range map[string]struct {
		target, empty string
		unexpected    []string
	}{
		"greenhouse":      {"acme", "jobs-empty.json", []string{"object-renamed.json", "jobs-null.json", "jobs-renamed-fields.json", "list-empty.json"}},
		"ashby":           {"acme", "jobs-empty.json", []string{"object-renamed.json", "jobs-null.json", "jobs-renamed-fields.json", "list-empty.json"}},
		"lever":           {"acme", "list-empty.json", []string{"object-renamed.json", "jobs-empty.json", "list-renamed-fields.json"}},
		"smartrecruiters": {"acme", "smartrecruiters-empty.json", []string{"object-renamed.json", "smartrecruiters-renamed-fields.json", "smartrecruiters-empty-page.json", "list-empty.json"}},
		"michaelpage":     {mpPage, "michaelpage-empty.html", []string{"michaelpage-redesigned.html", "michaelpage-total-without-jobs.html"}},
	} {
		run := func(reply string) sweep.SourceHealth {
			t.Helper()
			web := serve(func(r *http.Request) (*http.Response, error) { return ok(r, saved(t, reply)), nil })
			s, _ := openWorkspace(t, fmt.Sprintf(`{"tracks":["SWE"],"sources":[{"name":"board","type":"api","platform":%q,"targets":[%q]}]}`, platform, c.target))
			result, err := web.Run(t.Context(), s, sweep.Request{})
			if err != nil {
				t.Fatal(err)
			}
			listing, err := sweep.ListSources(s)
			if err != nil {
				t.Fatal(err)
			}
			label := listing.Sources[0].Trust.Label
			if (label == sweep.LabelChecked) != result.Health[0].OK {
				t.Errorf("%s %s: label %q with health %+v", platform, reply, label, result.Health[0])
			}
			report, err := os.ReadFile(result.Report)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(report), "**FAILED**") == result.Health[0].OK {
				t.Errorf("%s %s: the report does not agree with %+v", platform, reply, result.Health[0])
			}
			return result.Health[0]
		}
		if h := run(c.empty); !h.OK || h.Count != 0 || h.Incomplete != nil {
			t.Errorf("%s: an empty board = %+v, want OK with 0", platform, h)
		}
		for _, reply := range c.unexpected {
			if h := run(reply); h.OK || !strings.Contains(h.Note, "unexpected response") {
				t.Errorf("%s: %s = %+v, want FAILED", platform, reply, h)
			}
		}
	}
}

func TestPostingsNoOneCanReadAreCounted(t *testing.T) {
	jobs, err := sweep.FromGreenhouse("acme", getterReturning(`{"jobs":[{"title":"Engineer"},{"name":"Renamed"},"text"]}`))
	var short *sweep.IncompleteError
	if len(jobs) != 1 || !errors.As(err, &short) || short.Missing != 2 {
		t.Errorf("jobs = %+v, err = %v", jobs, err)
	}
}

func TestMichaelPageSaysHowManyJobsItDidNotRead(t *testing.T) {
	get := func(url string) (string, error) {
		if strings.HasSuffix(url, "/technology") {
			return saved(t, "michaelpage-first-page.html"), nil
		}
		return "", sweep.NewSourceError("not needed", "")
	}
	jobs, err := sweep.FromMichaelPage(t.Context(), "https://www.michaelpage.com.au/jobs/technology", get, quietOf(get), 0)
	var short *sweep.IncompleteError
	if len(jobs) != 2 || !errors.As(err, &short) || short.Missing != 1232 {
		t.Errorf("jobs = %d, err = %v", len(jobs), err)
	}
}

// smartRecruiters answers one board's postings a page at a time, as the API does. page may
// change or refuse the page at an offset.
func smartRecruiters(total int, page func(offset int) (string, bool)) sweep.Getter {
	return func(url string) (string, error) {
		offset := 0
		if _, after, ok := strings.Cut(url, "&offset="); ok {
			if _, err := fmt.Sscan(after, &offset); err != nil {
				return "", err
			}
		}
		if page != nil {
			if body, answered := page(offset); answered {
				if body == "" {
					return "", sweep.NewSourceError("HTTP Error 500", "")
				}
				return body, nil
			}
		}
		var items []string
		for i := offset; i < min(offset+100, total); i++ {
			items = append(items, fmt.Sprintf(`{"id":"%d","name":"Fictional Engineer %d","location":{"city":"Hobart"}}`, i, i))
		}
		return fmt.Sprintf(`{"offset":%d,"limit":100,"totalFound":%d,"content":[%s]}`, offset, total, strings.Join(items, ",")), nil
	}
}

func TestSmartRecruitersReadsEveryPageOrSaysHowManyAreMissing(t *testing.T) {
	at := func(offset int, body string) func(int) (string, bool) {
		return func(asked int) (string, bool) { return body, asked == offset }
	}
	first, _ := smartRecruiters(250, nil)("")
	for name, c := range map[string]struct {
		total          int
		page           func(int) (string, bool)
		found, missing int
	}{
		"one page":                {40, nil, 40, 0},
		"a full page":             {100, nil, 100, 0},
		"three pages":             {250, nil, 250, 0},
		"the last page fails":     {250, at(200, ""), 200, 50},
		"a page is not JSON":      {250, at(100, "<html>"), 100, 150},
		"a page changes shape":    {250, at(100, `{"items":[]}`), 100, 150},
		"a page comes back empty": {250, at(100, `{"totalFound":250,"content":[]}`), 100, 150},
		"the offset is ignored":   {250, at(100, first), 100, 150},
		"past the cap":            {1250, nil, sweep.MaxPostings, 250},
	} {
		t.Run(name, func(t *testing.T) {
			jobs, err := sweep.FromSmartRecruiters("acme", smartRecruiters(c.total, c.page), func(string) string { return "" }, func(string) bool { return false })
			var short *sweep.IncompleteError
			missing := 0
			if errors.As(err, &short) {
				missing = short.Missing
			} else if err != nil {
				t.Fatal(err)
			}
			if len(jobs) != c.found || missing != c.missing {
				t.Errorf("read %d with %d missing (%v), want %d and %d", len(jobs), missing, err, c.found, c.missing)
			}
		})
	}
}

// The postings came, but the time ran out on their ad text, which the Owner's rules read.
func TestASweepThatRunsOutOfTimeOnAdTextKeepsTheLastFullRead(t *testing.T) {
	web := serve(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/postings/") {
			return hang(r)
		}
		return ok(r, `{"totalFound":1,"content":[{"id":"1","name":"Software Engineer"}]}`), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"board","type":"api","platform":"smartrecruiters","targets":["acme"]}]}`)
	before := time.Now().AddDate(0, 0, -3)
	if err := s.RecordBoardReads(map[string]map[string]store.BoardRead{"smartrecruiters": {"acme": {At: before, SucceededAt: before, Found: 7}}}); err != nil {
		t.Fatal(err)
	}
	result, err := web.Run(t.Context(), s, sweep.Request{TimeLimit: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if h := result.Health[0]; !h.OK || h.Count != 1 || !strings.Contains(h.Note, "some ads have no text") {
		t.Fatalf("health = %+v, want one posting without its text", h)
	}
	report, err := os.ReadFile(result.Report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "| smartrecruiters | acme | ok, **some ad text missing** | 1 |") {
		t.Errorf("the report does not say the text is missing:\n%s", report)
	}
	got := listed(t, s, "board").Trust
	if b := got.Boards[0]; got.Label != sweep.LabelUnconfirmed || b.SucceededOn != before.Format(time.DateOnly) || b.Found == nil || *b.Found != 7 || !strings.Contains(b.Problem, "time limit ran out") {
		t.Errorf("trust = %+v, want the last full read kept", got)
	}
}

func TestTheReportSaysHowManyJobsAreMissing(t *testing.T) {
	board := smartRecruiters(250, func(offset int) (string, bool) { return "", offset == 200 })
	web := serve(func(r *http.Request) (*http.Response, error) {
		body, err := board(r.URL.String())
		if err != nil {
			return &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
		}
		return ok(r, body), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"board","type":"api","platform":"smartrecruiters","targets":["acme"]}]}`)
	before := time.Now().AddDate(0, 0, -3)
	if err := s.RecordBoardReads(map[string]map[string]store.BoardRead{"smartrecruiters": {"acme": {At: before, SucceededAt: before, Found: 7}}}); err != nil {
		t.Fatal(err)
	}
	result, err := web.Run(t.Context(), s, sweep.Request{})
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(result.Report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "| smartrecruiters | acme | ok, **50 missing** | 200 |") || !strings.Contains(string(report), "50 jobs missing") {
		t.Errorf("the report does not say how many are missing:\n%s", report)
	}
	listing, err := sweep.ListSources(s)
	if err != nil {
		t.Fatal(err)
	}
	// A read in part is not a successful one, so the last full read's date and count stay.
	got := listing.Sources[0].Trust
	board0 := got.Boards[0]
	if got.Label != sweep.LabelUnconfirmed || !strings.Contains(board0.Problem, "50 jobs missing") || board0.SearchedOn != time.Now().Format(time.DateOnly) ||
		board0.SucceededOn != before.Format(time.DateOnly) || board0.Found == nil || *board0.Found != 7 {
		t.Errorf("trust = %+v", got)
	}
}
