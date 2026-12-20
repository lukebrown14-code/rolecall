package screens_test

import (
	"html"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

func TestSubmittedGroupsCurrentStatuses(t *testing.T) {
	t.Parallel()
	var records []record
	for _, status := range []string{"Applied", "Interviewing", "Offer", "Accepted", "Rejected", "Withdrawn", "Lead", "Shortlisted", "Draft", "Dismissed"} {
		records = append(records, record{"SWE/" + strings.ToLower(status), bulkMeta(status, status+" Example"), nil})
	}
	records = append(records, record{"SWE/undone", bulkMeta("Applied", "Undone Example") + "  - {status: Draft, at: 2026-10-03T01:00:00Z}\n", nil})
	s := startSubmitted(t, records...)

	page := s.get("/submitted?sort=company", "")
	queue := between(t, page, `<div id="row-list"`, `<div id="queue-foot"`)
	active, closed, found := strings.Cut(queue, `<details id="closed"`)
	if !found {
		t.Fatal("Submitted has no Closed disclosure")
	}
	assertSubmittedRows(t, active, "accepted", "applied", "interviewing", "offer")
	assertSubmittedRows(t, closed, "rejected", "withdrawn")
	if opening, _, _ := strings.Cut(closed, ">"); strings.Contains(opening, " open") {
		t.Error("Closed opens by default")
	}
	says(t, page, "<h1>Submitted</h1>", footCount(6), "6 sent · 4 active · 2 closed", `data-rolecall-app="SWE/accepted"`)
	says(t, closed, "Closed · 2")

	for _, view := range []string{"applied", "interviewing", "offer", "accepted", "rejected", "withdrawn"} {
		t.Run(view, func(t *testing.T) {
			page := s.get("/submitted?view="+view, "")
			rows, _ := listed(t, page)
			if want := []string{"SWE/" + view}; !slices.Equal(rows, want) {
				t.Errorf("rows = %v, want %v", rows, want)
			}
			says(t, page, `data-rolecall-app="SWE/`+view+`"`, "<span>1 of 6 applications</span>")
			silent(t, page, `<details id="closed"`)
			if view == "applied" {
				says(t, pane(t, page), `id="record-followed-up"`, "Record follow-up")
			}
			if view == "rejected" || view == "withdrawn" {
				silent(t, pane(t, page), `id="record-followed-up"`, "Record follow-up")
			}
		})
	}
}

func TestSubmittedClosedSelectionAndEmptyFilter(t *testing.T) {
	t.Parallel()
	s := startSubmitted(t,
		record{"SWE/active", bulkMeta("Applied", "Active Example"), nil},
		record{"SWE/closed", bulkMeta("Rejected", "Closed Example"), map[string]string{
			"sent/manifest.yml": "schema: 1\nat: 2026-10-03T01:00:00Z\n",
			"sent/resume.md":    "# Submitted résumé\n",
			"resume.md":         "# Working résumé\n",
		}},
	)

	page := s.get("/submitted?app=SWE%2Fclosed", "")
	closed := between(t, page, `<details id="closed"`, "</details>")
	opening, _, _ := strings.Cut(closed, ">")
	says(t, opening, " open")
	says(t, closed, `id="row-SWE/closed"`, `aria-current="true"`)
	says(t, page, `data-rolecall-app="SWE/closed"`)
	record := pane(t, page)
	silent(t, record, `id="record-followed-up"`, "Record follow-up", `id="working-files"`)
	says(t, record, "Submitted files", "Read only", "Working files")
	read := address(t, record, "hx-get", "sent=sent%2Fresume.md")
	if res, content := s.fetch(read); res.StatusCode != http.StatusOK || !strings.Contains(content, "Submitted résumé") {
		t.Errorf("submitted résumé reader = %d, %q", res.StatusCode, content)
	}
	download := address(t, record, "href", "file=sent%2Fresume.md")
	if res, content := s.fetch(download); res.StatusCode != http.StatusOK || content != "# Submitted résumé\n" {
		t.Errorf("submitted résumé download = %d, %q", res.StatusCode, content)
	}

	empty := s.get("/submitted?view=offer&app=SWE%2Fclosed", "view")
	rows, _ := listed(t, empty)
	if len(rows) != 0 {
		t.Errorf("empty filter lists %v", rows)
	}
	says(t, empty, "Clear filters")
	silent(t, empty, `data-rolecall-app="SWE/closed"`, `<details id="closed"`)
}

func TestSubmittedKeepsClosedOnlyQueueAccessible(t *testing.T) {
	t.Parallel()
	s := startSubmitted(t, record{"SWE/closed", bulkMeta("Withdrawn", "Closed Example"), nil})
	page := s.get("/submitted", "")
	closed := between(t, page, `<details id="closed"`, "</details>")
	assertSubmittedRows(t, closed, "closed")
	says(t, closed, "Closed · 1")
	says(t, page, footCount(1))

	// Follow the real closed-row link so a folded queue can still open its record.
	target := address(t, closed, "href", "app=")
	if got := parse(t, target).Query().Get("app"); got != "SWE/closed" {
		t.Fatalf("closed row links to %q", got)
	}
	page = s.get(strings.TrimPrefix(target, s.base), "")
	says(t, page, `data-rolecall-app="SWE/closed"`)
}

func startSubmitted(t *testing.T, records ...record) signed {
	t.Helper()
	root := workspaceWith(t, records...)
	writeFile(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	workspace := openProduction(t, root)
	r := startWithStore(t, workspace, screens.WithClock(func() time.Time { return listNow }))
	return signed{r, r.signIn()}
}

func assertSubmittedRows(t *testing.T, part string, slugs ...string) {
	t.Helper()
	var got []string
	for _, match := range rowID.FindAllStringSubmatch(part, -1) {
		got = append(got, html.UnescapeString(match[1]))
	}
	want := make([]string, len(slugs))
	for i, slug := range slugs {
		want[i] = "SWE/" + slug
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}
