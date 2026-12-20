package screens

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

type todayAction struct {
	Company, Title, Href, Detail, At, When string
	Packet                                 string // Today address for an in-place selection
	Current                                bool
}

type todaySection struct {
	Heading string
	Actions []todayAction
}

type todayQueueGroup struct {
	Heading string
	Rows    []queueRow
}

const (
	todayGroupFollowUps = iota
	todayGroupDue
	todayGroupTomorrow
	todayGroupLater
)

func todayGroupOf(item tracker.TodayItem, now time.Time) int {
	if item.Kind == tracker.TodayFollowUp {
		return todayGroupFollowUps
	}
	today := store.Today(now)
	switch {
	case item.Day.Equal(today):
		return todayGroupDue
	case item.Day.Equal(today.AddDate(0, 0, 1)):
		return todayGroupTomorrow
	default:
		return todayGroupLater
	}
}

func todayQueueGroups(entries []entry, rows []queueRow, now time.Time) []todayQueueGroup {
	groups := []todayQueueGroup{
		{Heading: "Follow-ups due"},
		{Heading: "Due today"},
		{Heading: "Tomorrow"},
		{Heading: "Later this week"},
	}
	for i, e := range entries {
		group := todayGroupOf(*e.today, now)
		groups[group].Rows = append(groups[group].Rows, rows[i])
	}
	return slices.DeleteFunc(groups, func(g todayQueueGroup) bool { return len(g.Rows) == 0 })
}

type todayDashboard struct {
	Visible, More []todaySection
	Counts        []link
}

func (a *app) todayDashboard(apps []store.Application, index *tracker.Index, q tracker.Query, state listState, packets []entry) todayDashboard {
	events := todaySection{Heading: "Upcoming events"}
	ready := todaySection{Heading: "Ready packets"}
	leads := todaySection{Heading: "New Leads"}
	recent := todaySection{Heading: "Recent activity"}
	for _, entry := range packets {
		app := entry.app
		picked := state
		picked.app, picked.auto, picked.packet = a.id(app.Folder), false, true
		detail := app.Title
		if date := closing(app, q.Env); date != none {
			detail = join([]string{detail, date})
		}
		ready.Actions = append(ready.Actions, todayAction{
			Company: name(picked.app, app), Detail: detail, Href: a.home(app).Href + "#application-files",
			Packet: a.address(todayScreen, picked), Current: state.packet && state.app == picked.app,
		})
	}
	now := q.Env.Now
	var allEvents map[string][]store.ApplicationEvent
	if a.workspace.SupportsApplicationEvents() {
		// One query for every Application's events, not one each. Unreadable events show none.
		allEvents, _ = a.workspace.AllApplicationEvents()
	}
	for _, app := range apps {
		if app.Malformed != nil || !q.Matches(app) {
			continue
		}
		href := a.home(app).Href
		action := todayAction{Company: name(a.id(app.Folder), app), Href: href, Detail: join([]string{app.Title, app.Status})}
		if app.Status == store.StatusLead && len(app.StatusLog) > 0 {
			if day, ok := store.LocalDay(app.StatusLog[0].At, now.Location()); ok && withinTodayWeek(day, now) {
				lead := action
				lead.At, lead.When = day.Format(time.DateOnly), tracker.ShortDate(day, now)
				leads.Actions = append(leads.Actions, lead)
			}
		}
		for _, change := range schedule.EffectiveLog(app) {
			if day, ok := store.LocalDay(change.At, now.Location()); ok && withinTodayWeek(day, now) {
				activity := action
				activity.Detail = change.Status
				activity.At, activity.When = day.Format(time.DateOnly), tracker.ShortDate(day, now)
				recent.Actions = append(recent.Actions, activity)
			}
		}
		if day, ok := store.LocalDay(app.FollowedUp, now.Location()); ok && withinTodayWeek(day, now) {
			followed := action
			followed.Detail = "Followed up"
			followed.At, followed.When = day.Format(time.DateOnly), tracker.ShortDate(day, now)
			recent.Actions = append(recent.Actions, followed)
		}
		if app.Status != store.StatusDismissed && a.workspace.SupportsApplicationEvents() {
			events.Actions = append(events.Actions, todayEvents(app, allEvents[app.Folder], href, now)...)
		}
	}
	slices.SortStableFunc(events.Actions, func(a, b todayAction) int { return cmp.Compare(a.At, b.At) })
	for _, section := range []*todaySection{&leads, &recent} {
		slices.Reverse(section.Actions)
		slices.SortStableFunc(section.Actions, func(a, b todayAction) int { return cmp.Compare(b.At, a.At) })
	}
	var result todayDashboard
	for _, section := range []todaySection{events, ready} {
		if len(section.Actions) > 0 {
			result.Visible = append(result.Visible, section)
		}
	}
	for _, section := range []todaySection{leads, recent} {
		if len(section.Actions) > 0 {
			result.More = append(result.More, section)
		}
	}
	q.Screen = tracker.Pipeline
	for _, view := range pipelineList.views {
		switch view.view {
		case tracker.ViewIncludingInactive, tracker.ViewFollowUps:
			continue
		}
		q.View = view.view
		count := index.ReadableCount(q)
		result.Counts = append(result.Counts, link{
			Label: view.label + " · " + strconv.Itoa(count),
			Href:  a.address(pipelineScreen, listState{view: view.value, text: q.Search, track: state.track}),
		})
	}
	return result
}

func (d todayDashboard) HasActions() bool {
	return len(d.Visible) > 0 || len(d.More) > 0
}

func withinTodayWeek(day, now time.Time) bool {
	today := store.Today(now)
	return !day.After(today) && !day.Before(today.AddDate(0, 0, -tracker.TodayThrough))
}

func todayEvents(app store.Application, events []store.ApplicationEvent, href string, now time.Time) []todayAction {
	var actions []todayAction
	for _, event := range events {
		if strings.TrimSpace(event.Outcome) != "" {
			continue
		}
		appendDate := func(at, detail string) {
			date, days, ok := schedule.DaysFrom(at, now)
			if !ok || days < 0 || days > tracker.TodayThrough {
				return
			}
			step := store.NextStep{At: at}
			if days == 0 && step.Time() != "" && step.Time() < now.Format("15:04") && detail != "Deadline" {
				return
			}
			actions = append(actions, todayAction{
				Company: app.CompanyLabel(),
				Title:   event.Title, Href: href + "&tab=interviews#application-event-" + strconv.FormatInt(event.ID, 10),
				Detail: app.CompanyLabel() + " · " + detail, At: at,
				When: join([]string{tracker.ShortDate(date, now), step.Time()}),
			})
		}
		appendDate(event.At, "Scheduled")
		if event.Deadline != event.At {
			appendDate(event.Deadline, "Deadline")
		}
	}
	return actions
}
