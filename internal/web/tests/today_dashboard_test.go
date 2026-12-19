package web_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

func TestTodayDashboard(t *testing.T) {
	root := restartWorkspace(t)
	workspace := openProduction(t, root)
	now := func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.FixedZone("Owner", 11*60*60)) }
	event, err := workspace.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{
		Kind: "interview", Title: "Boundary interview", At: "2026-11-07T15:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	r := startWithStore(t, workspace, web.WithClock(now))
	desktop := signedInMover(t, r, root)
	getDashboard := func() string {
		return between(t, desktop.get("/today"), `id="today-dashboard"`, `<div id="queue-foot"`)
	}
	says(t, getDashboard(), "Upcoming events", "Boundary interview", "2026-11-07T15:00",
		"Ready packets", "New Leads", "Pipeline counts", "Recent activity", "app=SWE%2Ffern&amp;tab=interviews")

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
	save("3", "2026-11-01", "Completed")
	if strings.Contains(getDashboard(), "Boundary interview") {
		t.Fatal("completed event is still shown")
	}
}
