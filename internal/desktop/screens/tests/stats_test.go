package screens_test

import (
	"cmp"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// statsMoment is the day every Stats test reads its reports for, in the Owner's zone. The
// clock is fixed with screens.WithClock, so the page and the test read the same reports.
func statsMoment() time.Time { return time.Date(2026, 10, 1, 9, 30, 0, 0, time.UTC) }

// statsFollowUpDays is the period the fixture's config.toml sets.
const statsFollowUpDays = 14

// startStats is the Desktop app on fixtures/workspace with its clock fixed.
func startStats(t *testing.T) *run {
	t.Helper()
	return startStatsIn(t, testenv.ImportedFixture(t, fixture))
}

// startStatsIn is startStats on another Workspace, for the empty and escaped-text cases.
func startStatsIn(t *testing.T, root string) *run {
	t.Helper()
	return startIn(t, root, screens.WithClock(statsMoment), screens.WithFollowUpDays(statsFollowUpDays))
}

// How it's going words internal/reporting's figures, for every Track and for each, so the page and
// the core can never count differently.
func TestHowItIsGoingSaysWhatTheReportCounts(t *testing.T) {
	t.Parallel()
	r := startStats(t)
	all, _, tracks := facts(t, r.root)
	for _, track := range append([]string{""}, tracks...) {
		target, on := "/stats", all
		if track != "" {
			target += "?track=" + url.QueryEscape(track)
			on = slices.DeleteFunc(slices.Clone(all), func(a store.Application) bool { return a.Track != track })
		}
		want := reporting.Build(on, statsMoment(), statsFollowUpDays)
		page := html.UnescapeString(r.page(target))
		if want.Response.Applied == 0 {
			silent(t, page, `class="led"`)
			continue
		}
		if want.Response.Applied > 1 {
			says(t, page, fmt.Sprintf("<strong>%d of %d</strong> applications led to an interview or offer (%d%%).", want.Response.Reached, want.Response.Applied, want.Response.Rate))
		}
		for _, step := range want.Funnel {
			row := between(t, page, `<th scope="row">`+step.Status+`</th>`, "</tr>")
			says(t, row, "<td>"+strconv.Itoa(step.Count)+"</td>", strconv.Itoa(step.Current))
		}
		for _, week := range want.Weeks {
			says(t, page, week.Start.Format("2 Jan")+" "+strconv.Itoa(week.Count))
		}
		for _, d := range want.DropOff {
			says(t, page, "<span>"+tracker.CloseReasonLabel(d.Reason)+"</span><strong>"+strconv.Itoa(d.Count))
		}
		if track == "" {
			for _, row := range want.Tracks {
				says(t, between(t, page, `<th scope="row">`+row.Track+`</th>`, "</tr>"), fmt.Sprintf("<td>%d</td><td>%d</td><td>%d</td>", row.Applied, row.Judged, row.Responses))
			}
			if want.Malformed > 0 {
				says(t, page, "can’t be read", "/unreadable")
			}
		} else {
			silent(t, page, "By Track")
		}
	}
}

// A figure opens exactly the jobs it counted.
func TestAFigureOpensWhatItCounted(t *testing.T) {
	t.Parallel()
	r := startStats(t)
	s := signed{r, r.signIn()}
	page := s.get("/stats", "")
	opened := 0
	for _, m := range regexp.MustCompile(`<a href="([^"]*/applications[^"]*)">([^<]*)</a>(?:<strong>(\d+)</strong>)?`).FindAllStringSubmatch(page, -1) {
		count := cmp.Or(m[3], m[2])
		if _, err := strconv.Atoi(count); err != nil {
			continue
		}
		opened++
		list := s.get(strings.TrimPrefix(html.UnescapeString(m[1]), s.base), "")
		if !strings.Contains(list, count+" of ") {
			t.Errorf("%s counted %s, and its list holds another number", m[2], count)
		}
	}
	if opened < 4 {
		t.Errorf("only %d figures can be opened", opened)
	}
}

// Two Tracks are compared only once each has enough to go on.
func TestTracksAreComparedWithCare(t *testing.T) {
	t.Parallel()
	page := func(good, other, sent int) string {
		var records []record
		for _, track := range []struct {
			name    string
			replies int
		}{{"Data", good}, {"SWE", other}} {
			for n := range sent {
				status := "{status: Applied, at: 2026-08-01}"
				if n < track.replies {
					status += "\n  - {status: Interviewing, at: 2026-08-20}"
				}
				records = append(records, record{track.name + "/r" + strconv.Itoa(n), "title: Engineer\ncompany: Example " + strconv.Itoa(n) + "\ntrack: " + track.name + "\nstatus_log:\n  - " + status + "\n", nil})
			}
		}
		return html.UnescapeString(startStatsIn(t, workspaceWith(t, records...)).page("/stats"))
	}
	says(t, page(4, 1, 5), "Data is doing better: 4 of 5 (80%) led to an interview or offer, against SWE’s 1 of 5 (20%).")
	says(t, page(2, 2, 6), "Data and SWE are too close to call.")
	says(t, page(1, 1, 2), "There are not yet two Tracks with enough sent applications to compare.")
}

// The Track is in the address, and the report draws itself again when an Application changes.
func TestHowItIsGoingKeepsItsTrack(t *testing.T) {
	t.Parallel()
	r := startStats(t)
	says(t, r.page("/stats"), `<option value="" selected>All Tracks</option>`, `hx-push-url="true"`, `hx-get="`+r.base+`/stats" hx-trigger="rolecall:refresh"`, "data-rolecall-apps")
	says(t, r.page("/stats?track=SWE"), `<option value="SWE" selected>SWE</option>`, `hx-get="`+r.base+`/stats?track=SWE" hx-trigger="rolecall:refresh"`)
	// A Track that has gone falls back to all, so a stale address hides nothing.
	says(t, r.page("/stats?track=Gone"), `<option value="" selected>All Tracks</option>`, "By Track")
}

// With nothing sent, or nothing old enough, it says so in one sentence and draws no empty chart.
func TestHowItIsGoingBeforeThereIsAnythingToSay(t *testing.T) {
	t.Parallel()
	empty := startStatsIn(t, t.TempDir()).page("/stats")
	says(t, empty, "Nothing to report yet", `hx-get="`)
	silent(t, empty, "Each week")
	page := func(status, at string) string {
		return startStatsIn(t, workspaceWith(t, record{"SWE/a", "title: Engineer\ncompany: Aster\ntrack: SWE\nstatus_log:\n  - {status: " + status + ", at: " + at + "}\n", nil})).page("/stats")
	}
	lead := page("Lead", "2026-09-24")
	says(t, lead, "Nothing has been sent yet. This page starts 14 days after your first application.")
	silent(t, lead, "Each week", "How far")
	says(t, page("Applied", "2026-09-28"), "One application is too recent to judge. One counts 14 days after you send it.")
	says(t, page("Applied", "2026-08-28"), "The one application old enough to count has not led to an interview or offer.", "None has reached an interview yet.")
}

// What a gap or a Track is called is text on the page, whatever it holds.
func TestHowItIsGoingEscapesWorkspaceText(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/a", "title: Engineer\ncompany: Aster\ntrack: SWE\nstatus_log:\n  - {status: Applied, at: 2026-08-01}\n",
		map[string]string{"fit.md": "# Fit\n\n## Gaps\n\n- <img src=x onerror=alert(1)>\n"}})
	page := startStatsIn(t, root).page("/stats")
	silent(t, page, "<img")
	says(t, page, "&lt;img src=x onerror=alert(1)&gt;")
}
