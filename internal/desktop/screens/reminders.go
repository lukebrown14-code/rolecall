package screens

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

const reminderClaimMode = 0o600

func alertEnabled(value string) bool {
	return value != valueOff && slices.ContainsFunc(alertChoices, func(c choice) bool { return c.Value == value })
}

type reminderLink struct {
	Label, Href string
	Unavailable bool
}

type reminderList struct {
	sync.RWMutex
	links []reminderLink
}

func (a *app) reminderRoutes(r router) {
	layout := a.parse()
	r.get("/reminders", func(w http.ResponseWriter, _ *http.Request) {
		a.reminders.RLock()
		links := a.reminders.links
		a.reminders.RUnlock()
		draw(w, layout, "reminders", links)
	})
}

type reminderCheck struct {
	app   *app
	now   time.Time
	links []reminderLink
	due   []reminderDelivery
}

// reminderDelivery is one reminder that may still have to be sent.
type reminderDelivery struct {
	claim string // the file that marks it as sent
	body  string
	link  int // its place in links
}

// CheckReminders rebuilds the due set from current records, and sends what is newly due until ctx
// ends. No future work is handed to the OS, so changing or removing a date cancels its old alert.
func (s *Server) CheckReminders(ctx context.Context, notify func(string) error) {
	check := s.dueReminders()
	if check == nil {
		return
	}
	// The command that shows a notification can hang. Nothing waits for it: the server's lock is
	// free, and the Workspace may close or be switched away from.
	for _, due := range check.due {
		if ctx.Err() != nil {
			return
		}
		link := &check.links[due.link]
		if err := configfile.MakeReceipt(due.claim); err != nil {
			info, statErr := os.Stat(due.claim)
			link.Unavailable = statErr != nil || info.Size() != 0
			s.heldReminders.Delete(due.claim)
			continue
		}
		err := notify(due.body)
		if errors.Is(err, process.ErrHeld) {
			_ = os.Remove(due.claim) // a question is open, so a check after it closes sends this
			s.heldReminders.Store(due.claim, true)
			continue
		}
		s.heldReminders.Delete(due.claim)
		if err != nil {
			if ctx.Err() != nil {
				_ = os.Remove(due.claim) // Rolecall is closing, so the next run sends it
				return
			}
			_ = os.WriteFile(due.claim, []byte("unavailable"), reminderClaimMode)
			link.Unavailable = true
		}
	}
	check.app.publishReminders(check.links)
}

// dueReminders reads what is due from the open Workspace, or returns nil if there is none. With
// every alert off, or a Workspace that cannot be read, nothing is due.
func (s *Server) dueReminders() *reminderCheck {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.app
	if a == nil || a.machine == nil || a.machine.Read == nil || a.machine.Path == "" {
		return nil
	}
	check := &reminderCheck{app: a, now: a.clock()}
	cfg, err := a.machine.Read()
	// config.toml need not name a Workspace, as --dir can.
	if err != nil && !errors.Is(err, configfile.ErrNoWorkspace) {
		return check
	}
	if !alertEnabled(cfg.DeadlineAlert) && !alertEnabled(cfg.FollowUpAlert) && !alertEnabled(cfg.InterviewAlert) && !alertEnabled(cfg.AssessmentAlert) {
		return check
	}
	// The snapshot, so a poll with nothing changed since the last read reads nothing again.
	apps, err := a.applications(false)
	if err != nil {
		return check
	}
	now := check.now
	settings, _ := a.workspace.Settings()
	var allEvents map[string][]store.ApplicationEvent
	if alertEnabled(cfg.InterviewAlert) || alertEnabled(cfg.AssessmentAlert) || alertEnabled(cfg.FollowUpAlert) {
		// One query for every Application's events. A poll that cannot read them alerts on none.
		allEvents = a.workEvents()
	}
	ending := tracker.EndingFor(apps, now)
	env := tracker.Env{Now: now, Rules: settings.Rules, FollowUpDays: cfg.FollowUpDays}
	for _, app := range apps {
		if app.Malformed != nil || app.Filtered() || !schedule.OpenStatus(app.Status) || a.workspace.ArchivedApplication(app.Folder) {
			continue
		}
		if group, ok := tracker.DeadlineGroupOf(app, settings.Rules, now); ok && !ending.Over(app) && group == tracker.DeadlineLive {
			if day, ok := schedule.Deadline(app, settings.Rules); ok {
				check.alert(app, 0, "Deadline", day.Format(time.DateOnly), cfg.DeadlineAlert)
			}
		}
		if f, ok := tracker.FollowUpFor(app, allEvents[app.Folder], env); ok && !ending.Over(app) {
			check.alert(app, 0, "Follow-up", f.Due.Format(time.DateOnly), cfg.FollowUpAlert)
		}
		if !alertEnabled(cfg.InterviewAlert) && !alertEnabled(cfg.AssessmentAlert) {
			continue
		}
		for _, event := range allEvents[app.Folder] {
			var label, setting string
			switch event.Kind {
			case eventInterview:
				label, setting = labelInterview, cfg.InterviewAlert
			case "assessment":
				label, setting = labelAssessment, cfg.AssessmentAlert
			default:
				continue
			}
			check.alert(app, event.ID, label, event.At, setting)
			if event.Deadline != event.At {
				check.alert(app, event.ID, label, event.Deadline, setting)
			}
		}
	}
	return check
}

func (a *app) publishReminders(links []reminderLink) {
	a.reminders.Lock()
	changed := !slices.Equal(a.reminders.links, links)
	a.reminders.links = links
	a.reminders.Unlock()
	if changed {
		a.hub.broadcast(event{name: remindersEvent, data: refreshData})
	}
}

func (c *reminderCheck) alert(app store.Application, event int64, label, date, setting string) {
	a, now := c.app, c.now
	if !alertEnabled(setting) {
		return
	}
	if len(date) == len(time.DateOnly) {
		date += "T09:00"
	}
	at, err := time.ParseInLocation(store.NextStepDateTimeLayout, date, now.Location())
	minutes, _ := strconv.Atoi(setting)
	if err != nil || now.Before(at.Add(-time.Duration(minutes)*time.Minute)) {
		return
	}
	if at.Before(now.AddDate(0, 0, -1)) {
		return
	}
	href := a.applicationHref(app)
	if event != 0 {
		href += "&tab=interviews"
	}
	c.links = append(c.links, reminderLink{Label: label + " · " + app.Company + " · " + at.Format("2 Jan 15:04"), Href: href})
	linkIndex := len(c.links) - 1
	// Claim before delivery, including denied attempts. The key excludes lead
	// time so changing preferences cannot repeat an already delivered alert.
	key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s", app.Folder, event, label, date)))
	dir := filepath.Join(filepath.Dir(a.machine.Path), "reminders")
	path := filepath.Join(dir, fmt.Sprintf("%x", key))
	if _, held := a.server.heldReminders.Load(path); !held && !now.Before(at.Add(time.Minute)) {
		return
	}
	c.due = append(c.due, reminderDelivery{claim: path, body: label + " reminder. Open Rolecall for details.", link: linkIndex})
}
