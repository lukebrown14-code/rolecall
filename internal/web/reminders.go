package web

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	reminderDirMode   = 0o700
	reminderClaimMode = 0o600
)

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
	app    *app
	now    time.Time
	notify func(string) error
	links  []reminderLink
}

// CheckReminders rebuilds the due set from current records. No future work
// is handed to the OS, so changing or removing a date cancels its old alert.
func (s *Server) CheckReminders(notify func(string) error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.app
	if a == nil || a.machine == nil || a.machine.Read == nil || a.machine.Path == "" {
		return
	}
	check := reminderCheck{app: a, now: a.clock(), notify: notify}
	defer func() {
		a.reminders.Lock()
		changed := !slices.Equal(a.reminders.links, check.links)
		a.reminders.links = check.links
		a.reminders.Unlock()
		if changed {
			a.hub.broadcast(event{name: "reminders", data: refreshData})
		}
	}()
	cfg, err := a.machine.Read()
	if err != nil || (!alertEnabled(cfg.DeadlineAlert) && !alertEnabled(cfg.FollowUpAlert) && !alertEnabled(cfg.InterviewAlert) && !alertEnabled(cfg.AssessmentAlert)) {
		return
	}
	// The snapshot, so a poll with nothing changed since the last read reads nothing again.
	apps, err := a.applications(false)
	if err != nil {
		return
	}
	now := check.now
	settings, _ := a.workspace.Settings()
	var allEvents map[string][]store.ApplicationEvent
	if (alertEnabled(cfg.InterviewAlert) || alertEnabled(cfg.AssessmentAlert)) && a.workspace.SupportsApplicationEvents() {
		// One query for every Application's events. A poll that cannot read them alerts on none.
		allEvents, _ = a.workspace.AllApplicationEvents()
	}
	for _, app := range apps {
		if app.Malformed != nil || app.Filtered() || app.Status == store.StatusDismissed || app.Status == store.StatusRejected || app.Status == store.StatusWithdrawn || a.workspace.ArchivedApplication(app.Folder) {
			continue
		}
		if group, ok := core.DeadlineGroupOf(app, settings.Rules, now); ok && group == core.DeadlineLive {
			if day, ok := schedule.Deadline(app, settings.Rules); ok {
				check.alert(app, 0, "Deadline", day.Format(time.DateOnly), cfg.DeadlineAlert)
			}
		}
		if day, ok := schedule.FollowUpDueOn(app, now, cfg.FollowUpDays); ok && cfg.FollowUpDays > 0 {
			check.alert(app, 0, "Follow-up", day.Format(time.DateOnly), cfg.FollowUpAlert)
		}
		if !alertEnabled(cfg.InterviewAlert) && !alertEnabled(cfg.AssessmentAlert) {
			continue
		}
		for _, event := range allEvents[app.Folder] {
			var label, setting string
			switch event.Kind {
			case "interview":
				label, setting = labelInterview, cfg.InterviewAlert
			case "assessment":
				label, setting = "Assessment", cfg.AssessmentAlert
			default:
				continue
			}
			check.alert(app, event.ID, label, event.At, setting)
			if event.Deadline != event.At {
				check.alert(app, event.ID, label, event.Deadline, setting)
			}
		}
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
	at, err := time.ParseInLocation("2006-01-02T15:04", date, now.Location())
	minutes, _ := strconv.Atoi(setting)
	if err != nil || now.Before(at.Add(-time.Duration(minutes)*time.Minute)) {
		return
	}
	if at.Before(now.AddDate(0, 0, -1)) {
		return
	}
	href := a.statsApplicationHref(app)
	if event != 0 {
		href += "&tab=interviews"
	}
	c.links = append(c.links, reminderLink{Label: label + " · " + app.Company + " · " + at.Format("2 Jan 15:04"), Href: href})
	link := &c.links[len(c.links)-1]
	// Claim before delivery, including denied attempts. The key excludes lead
	// time so changing preferences cannot repeat an already delivered alert.
	key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s", app.Folder, event, label, date)))
	dir := filepath.Join(filepath.Dir(a.machine.Path), "reminders")
	path := filepath.Join(dir, fmt.Sprintf("%x", key))
	if !now.Before(at.Add(time.Minute)) {
		return
	}
	if os.MkdirAll(dir, reminderDirMode) != nil {
		link.Unavailable = true
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, reminderClaimMode)
	if err != nil {
		info, statErr := os.Stat(path)
		link.Unavailable = statErr != nil || info.Size() != 0
		return
	}
	if err := c.notify(label + " reminder. Open Rolecall for details."); err != nil {
		link.Unavailable = true
		_, _ = file.WriteString("unavailable")
	}
	_ = file.Close()
}
