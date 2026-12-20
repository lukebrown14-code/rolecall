package screens_test

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestTodayDashboard(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "jobs/SWE/new-lead/meta.yml"), `schema: 1
title: Backend Engineer
company: Fictional New Lead
track: SWE
closes: 2026-11-07
status_log:
  - {status: Lead, at: 2026-10-31T13:01:00Z}
`)
	put(t, filepath.Join(root, "jobs/SWE/follow-up/meta.yml"), `schema: 1
title: Backend Engineer
company: Fictional Follow-up
track: SWE
status_log:
  - {status: Applied, at: 2026-10-17T13:01:00Z}
`)
	for _, lead := range []struct{ slug, date string }{
		{"due-today", "2026-11-01"}, {"due-tomorrow", "2026-11-02"},
	} {
		put(t, filepath.Join(root, "jobs/SWE", lead.slug, "meta.yml"),
			"schema: 1\ntitle: Backend Engineer\ncompany: Example Deadline\ntrack: SWE\ncloses: "+lead.date+
				"\nstatus_log:\n  - {status: Lead, at: 2026-10-24T13:00:00Z}\n")
	}
	ready := filepath.Join(root, "jobs/SWE/ready")
	put(t, filepath.Join(ready, "meta.yml"), "schema: 1\nresume_only: true\n"+draftMeta)
	put(t, filepath.Join(ready, "resume.md"), "# Fictional resume")
	put(t, filepath.Join(ready, "out/Ada Resume Role.pdf"), "%PDF-1.4\n%%EOF\n")
	workspace := openProduction(t, root)
	now := func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.FixedZone("Owner", 11*60*60)) }
	event, err := workspace.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{
		Kind: "interview", Title: "Boundary interview", At: "2026-11-07T15:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	r := startWithStore(t, workspace, screens.WithClock(now))
	desktop := signedInMover(t, r, root)
	getDashboard := func() string {
		return between(t, desktop.get("/today"), `id="today-dashboard"`, `<div id="queue-foot"`)
	}
	page := desktop.get("/today")
	says(t, page, "Fictional Follow-up", "Follow-up · 1 Nov", "Fictional New Lead", "Closes 7 Nov")
	says(t, page, "<h1>Today</h1>", "Sunday, 1 November 2026")
	for _, group := range []struct{ label, slug string }{
		{"Follow-ups due", "follow-up"}, {"Due today", "due-today"},
		{"Tomorrow", "due-tomorrow"}, {"Later this week", "new-lead"},
	} {
		markup := between(t, page, "<h2>"+group.label+" · ", "</section>")
		says(t, markup, `id="row-SWE/`+group.slug+`"`)
	}
	says(t, getDashboard(), "Lead · 4", "Ready · 1", "Applied · 1",
		"app=SWE%2Fready#application-files", "datetime=\"2026-11-01\"",
		"Upcoming events", "Boundary interview", "2026-11-07T15:00",
		"Ready packets", "New Leads", "Pipeline counts", "Recent activity", "app=SWE%2Ffern&amp;tab=interviews")

	dashboard := getDashboard()
	if strings.Index(dashboard, "Boundary interview") > strings.Index(dashboard, "More from Today") {
		t.Error("upcoming events should be visible without opening More from Today")
	}
	packet := desktop.get("/today?app=SWE%2Fready&packet=1")
	says(t, packet, `packet=1" hx-push-url="true" aria-current="true"`, "Packet ready", "Resume built. Submit outside Rolecall.")
	if strings.Count(packet, `aria-current="true"`) != 1 || strings.Contains(packet, "data-clear-filters") {
		t.Error("a packet selection should mark one current row and leave filters at their defaults")
	}
	says(t, desktop.get("/today?view=ready"), "Ready packets · 1", "Packet ready", "data-clear-filters")
	save := func(revision, date, outcome string) {
		t.Helper()
		says(t, desktop.post("/record/interviews", form("fern", "event_id", strconv.FormatInt(event.ID, 10),
			"revision", revision, "kind", "interview", "title", "Boundary interview", "date", date, "outcome", outcome)), "Event saved")
	}
	save("1", "2026-11-08", "")
	if strings.Contains(getDashboard(), "Boundary interview") {
		t.Fatal("rescheduled event outside the seven-day window is still shown")
	}
	save("2", "2026-11-01", "")
	says(t, getDashboard(), "Boundary interview")
	live := startLiveWithStore(t, workspace, screens.WithClock(now))
	stream := live.stream()
	stream.next("refresh")
	save("3", "2026-11-01", "Completed")
	stream.next("refresh")
	request, err := http.NewRequest(http.MethodGet, live.base+"/today", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("HX-Request", "true")
	request.Header.Set("HX-Trigger", "rows")
	response, err := live.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	refreshed := body(t, response)
	says(t, refreshed, `id="rows"`, `id="today-dashboard"`, `data-rolecall-apps`)
	if strings.Contains(refreshed, "Boundary interview") {
		t.Fatal("completed event is still shown in the live fragment")
	}
	if strings.Contains(getDashboard(), "Boundary interview") {
		t.Fatal("completed event is still shown")
	}
	says(t, desktop.postFrom("/today", "/move/followed-up", form("follow-up")), "Follow-up recorded")
	page = desktop.get("/today")
	if strings.Contains(between(t, page, `id="row-list"`, `id="today-dashboard"`), "Fictional Follow-up") {
		t.Fatal("recorded follow-up is still in the due queue")
	}
	says(t, getDashboard(), "Followed up", "Fictional Follow-up")
}
