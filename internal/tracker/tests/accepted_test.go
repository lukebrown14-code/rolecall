package tracker_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// undoAll takes back the last action, and checks that it was the only one to take back.
func undoAll(b *moveBench) {
	b.t.Helper()
	if u, err := b.Undo(); err != nil || len(u.Items) == 0 {
		b.t.Fatalf("Undo = %+v, %v", u, err)
	}
}

// Accepting a job quietens what was saved by that day, and nothing saved after it.
func TestAcceptingAJobEndsTheSearch(t *testing.T) {
	t.Parallel()
	apps := []store.Application{
		role("won", store.StatusAccepted, "2026-06-12"),
		role("quiet", store.StatusApplied, "2026-05-01"),
		role("booked", store.StatusInterviewing, "2026-06-01", step("2026-06-16T10:00")),
		role("lead", store.StatusLead, "2026-06-02", closes("2026-06-18")),
		role("refused", store.StatusRejected, "2026-06-02"),
		role("new-search", store.StatusLead, "2026-06-14", closes("2026-06-18")),
	}
	ending := tracker.EndingFor(apps, now)
	if !ending.Accepted() || ending.Won.Title != "won" {
		t.Fatalf("ending %+v", ending)
	}
	sent, unsent := ending.Left(apps)
	if !slices.Equal(titles(sent), []string{"booked", "quiet"}) || !slices.Equal(titles(unsent), []string{"lead"}) {
		t.Errorf("left %v and %v", titles(sent), titles(unsent))
	}
	today := tracker.TodayFor(apps, nil, env)
	if got := datedNames(today.Dated); !slices.Equal(got, []string{"booked", "new-search"}) {
		t.Errorf("Today dates %v: an interview still booked stays, and so does the new search", got)
	}
	if len(today.FollowUps) != 0 || !slices.Equal(titles(today.Leads), []string{"new-search"}) {
		t.Errorf("Today still asks about %v, and to decide %v", today.FollowUps, titles(today.Leads))
	}
	for _, e := range tracker.Entries(apps, nil, env) {
		if e.App.Title == "quiet" && (!e.Over || e.Follow != nil) {
			t.Error("the list still asks to follow up after the search ended")
		}
	}
	if none := tracker.EndingFor(apps[1:], now); none.Accepted() || none.Over(apps[1]) {
		t.Error("a search ended with no job accepted")
	}
}

func TestCloseSearchIsOneUndo(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("sent", store.StatusApplied, "")
	b.add("lead", store.StatusLead, "")
	reached, err := b.CloseSearch([]store.Application{b.read("sent")}, []store.Application{b.read("lead")})
	if err != nil || len(reached) != 2 {
		t.Fatalf("reached %v, %v", reached, err)
	}
	b.wantStatus("sent", store.StatusWithdrawn)
	b.wantStatus("lead", store.StatusDismissed)
	if why := b.read("sent").CloseReason; why != store.CloseReasonTookOffer {
		t.Errorf("why it ended = %q", why)
	}
	undoAll(b)
	b.wantStatus("sent", store.StatusApplied)
	b.wantStatus("lead", store.StatusLead)
	if why := b.read("sent").CloseReason; why != "" {
		t.Errorf("undone, it still ended for %q", why)
	}
}

func TestCloseSearchStopsAtAFailureAndCanBeUndone(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("one", store.StatusApplied, "")
	b.add("two", store.StatusLead, "")
	one, two := b.read("one"), b.read("two")
	b.failOn("two", "meta.yml")
	if _, err := b.CloseSearch([]store.Application{one}, []store.Application{two}); !diskFull(err) {
		t.Fatalf("the full disk was not reported: %v", err)
	}
	b.wantStatus("one", store.StatusWithdrawn)
	b.heal()
	b.wantStatus("two", store.StatusLead)
	undoAll(b)
	b.wantStatus("one", store.StatusApplied)
}

func TestCloseBulkRecordsWhy(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("one", store.StatusApplied, "")
	b.add("two", store.StatusInterviewing, "")
	b.add("lead", store.StatusLead, "")
	reached, err := b.CloseBulk([]store.Application{b.read("one"), b.read("two"), b.read("lead")}, "no-response")
	if err != nil || len(reached) != 2 {
		t.Fatalf("reached %d, %v: a Lead was never sent, so it cannot go quiet", len(reached), err)
	}
	for _, name := range []string{"one", "two"} {
		if a := b.read(name); a.Status != store.StatusRejected || a.CloseReason != "no-response" {
			t.Errorf("%s is %s, %q", name, a.Status, a.CloseReason)
		}
	}
	undoAll(b)
	b.wantStatus("one", store.StatusApplied)
	b.wantStatus("two", store.StatusInterviewing)
	if why := b.read("one").CloseReason; why != "" {
		t.Errorf("undone, it still ended for %q", why)
	}
}

func TestRecordFollowUpsPassesOverWhatTakesNone(t *testing.T) {
	t.Parallel()
	b := newMoveBench(t)
	b.add("one", store.StatusApplied, "")
	b.add("two", store.StatusApplied, "")
	b.add("lead", store.StatusLead, "")
	b.add("moved", store.StatusApplied, "")
	stale := b.read("moved")
	b.move(stale, store.StatusRejected)
	before := b.meta("one") + b.meta("two") + b.meta("moved")
	recorded, err := b.RecordFollowUps([]store.Application{b.read("one"), b.read("lead"), stale, b.read("two")})
	if err != nil || !slices.Equal(titles(recorded), []string{"one", "two"}) {
		t.Fatalf("recorded %v, %v", titles(recorded), err)
	}
	if !strings.Contains(b.meta("one"), "followed_up") || !strings.Contains(b.meta("two"), "followed_up") {
		t.Errorf("not recorded:\n%s", b.meta("one"))
	}
	if again, err := b.RecordFollowUps([]store.Application{b.read("one")}); err != nil || len(again) != 0 {
		t.Errorf("a second on one day recorded %v, %v", titles(again), err)
	}
	undoAll(b)
	if after := b.meta("one") + b.meta("two") + b.meta("moved"); after != before {
		t.Errorf("one undo left\n%s\nwant\n%s", after, before)
	}
}
