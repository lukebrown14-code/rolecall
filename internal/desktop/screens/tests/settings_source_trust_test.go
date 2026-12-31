package screens_test

import (
	"cmp"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// boardRow is what Settings → Job boards shows for one board.
func (s *settings) boardRow(name string) string {
	s.t.Helper()
	_, after, ok := strings.Cut(s.get("/settings?page=job-boards"), `<div class="setting-label">`+name+`</div>`)
	if !ok {
		return ""
	}
	row, _, _ := strings.Cut(after, `data-setting="`)
	return html.UnescapeString(row)
}

func (s *settings) record(r sweep.ManualResult, at time.Time) {
	s.t.Helper()
	r.Source, r.Query = "linkedin", cmp.Or(r.Query, "platform engineer")
	if _, err := sweep.RecordManual(another(s.t, s.root), []sweep.ManualResult{r}, at); err != nil {
		s.t.Fatal(err)
	}
}

var searchField = regexp.MustCompile(`name="search" value="([^"]+)"`)

func TestTheOwnerConfirmsAJobBoard(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	today := time.Now().Format("2 Jan 2006")
	compare := func() string { return html.UnescapeString(s.get("/settings/source/compare?name=linkedin")) }
	answer := func(search, what string) string {
		return html.UnescapeString(s.post("/settings/source/confirm", url.Values{"name": {"linkedin"}, "search": {search}, "answer": {what}}))
	}

	says(t, s.boardRow("linkedin"), "Unconfirmed", "Never searched.", "Check this source")
	if row := s.boardRow("linkedin"); strings.Contains(row, "0 jobs") {
		t.Errorf("a board never searched says it found 0 jobs: %s", row)
	}
	out := compare()
	says(t, out, "No search of this job board is recorded yet")
	if strings.Contains(out, "It matches") {
		t.Error("a board with no search can be confirmed")
	}
	says(t, answer("", "matches"), "Nothing was confirmed.")
	says(t, s.boardRow("linkedin"), "Unconfirmed")

	total, count, now := 31, 3, time.Now()
	s.record(sweep.ManualResult{Location: "Melbourne", Status: sweep.ManualSearched, Count: &count, SiteTotal: &total,
		ResultsURL: "https://jobs.example.test/?q=platform",
		Jobs:       []sweep.ManualJob{{Title: "Engineer <img src=x onerror=alert(1)>", Company: "Fictional Labs", URL: "https://jobs.example.test/1"}, {Title: "SRE"}}}, now)
	says(t, s.boardRow("linkedin"), "Last searched "+today+". 3 jobs found. The site showed 31 results in total.")
	raw := s.get("/settings/source/compare?name=linkedin")
	if strings.Contains(raw, "<img") {
		t.Error("job text is drawn as markup")
	}
	out = compare()
	says(t, out, today, "“platform engineer” in Melbourne", "3 jobs reported.", "31 results in total", "Fictional Labs", "1 more job was reported but not listed.",
		`href="https://jobs.example.test/?q=platform" target="_blank" rel="noopener noreferrer"`,
		`name="answer" value="matches"`, `name="answer" value="missing"`)
	search := searchField.FindStringSubmatch(raw)[1]

	// A search recorded while the dialog was open is not the one that was compared.
	s.record(sweep.ManualResult{Status: sweep.ManualSearched, Count: &count, ResultsURL: "https://jobs.example.test/?q=other"}, now.Add(time.Second))
	says(t, answer(search, "matches"), "A newer search was recorded", "?q=other")
	says(t, s.boardRow("linkedin"), "Unconfirmed")
	search = searchField.FindStringSubmatch(compare())[1]
	says(t, answer(search, "matches"), "Confirmed linkedin")
	says(t, s.boardRow("linkedin"), "Confirmed by you, "+today)

	// A blocked search shows even so, and keeps the last success.
	s.record(sweep.ManualResult{Status: sweep.ManualBlocked, Note: "login wall"}, now.Add(2*time.Second))
	says(t, s.boardRow("linkedin"), "Confirmed by you, "+today, "Problem at the last search", "login wall", "Last searched "+today)

	says(t, answer(search, "missing"), "linkedin is Unconfirmed")
	if row := s.boardRow("linkedin"); strings.Contains(row, "Confirmed by you") || !strings.Contains(row, "Unconfirmed") {
		t.Errorf("Jobs are missing left the board confirmed: %s", row)
	}
	says(t, answer(search, "matches"), "Confirmed linkedin")

	// A new address asks for another check, and a new search first.
	edit := url.Values{"old": {"linkedin"}, "name": {"linkedin"}, "type": {"browser"}, "platform": {""}, "targets": {""},
		"url": {"https://elsewhere.example.test/"}, "access": {"unknown"}}
	says(t, s.post("/settings/source/save", edit), "Saved linkedin")
	says(t, s.boardRow("linkedin"), "Check again (you confirmed it on "+today+")")
	says(t, answer(search, "matches"), "Nothing was confirmed.", "has changed since")
	if kept, err := another(t, s.root).SourceConfirmations(); err != nil || !kept["linkedin"].Changed {
		t.Errorf("confirmations = %+v, %v", kept, err)
	}

	s.post("/settings/source/remove", url.Values{"name": {"linkedin"}})
	if row := s.boardRow("linkedin"); strings.Contains(row, "Last searched") || strings.Contains(row, "Check again") {
		t.Errorf("a removed board is still listed: %s", row)
	}
}

func TestJobBoardsShowsEachBoardOfAnAPISource(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	ws, err := another(t, s.root).Settings()
	if err != nil {
		t.Fatal(err)
	}
	var api store.Source
	for _, src := range ws.SourceList {
		if src.Name == "greenhouse" {
			api = src
		}
	}
	if len(api.Targets) < 2 {
		t.Fatalf("greenhouse = %+v", api)
	}
	says(t, s.boardRow("greenhouse"), "Unconfirmed", api.Targets[0]+": Never searched.")
	if strings.Contains(s.boardRow("greenhouse"), "Check this source") {
		t.Error("a board Rolecall reads offers a check by hand")
	}
	now := time.Now()
	reads := map[string]store.BoardRead{}
	for i, target := range api.Targets {
		reads[target] = store.BoardRead{At: now, SucceededAt: now, Found: i + 1}
	}
	record := func() {
		t.Helper()
		if err := another(t, s.root).RecordBoardReads(map[string]map[string]store.BoardRead{"greenhouse": reads}); err != nil {
			t.Fatal(err)
		}
	}
	record()
	says(t, s.boardRow("greenhouse"), "Checked by Rolecall", api.Targets[0]+": Last searched "+now.Format("2 Jan 2006")+". 1 job found.", api.Targets[1]+": Last searched")
	reads[api.Targets[1]] = store.BoardRead{At: now, Problem: "HTTP Error 500"}
	record()
	says(t, s.boardRow("greenhouse"), "Unconfirmed", api.Targets[1]+": HTTP Error 500", "2 jobs found")
}
