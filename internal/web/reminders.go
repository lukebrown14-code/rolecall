package web

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func alertEnabled(value string) bool {
	switch value {
	case "0", "15", "60", "1440":
		return true
	}
	return false
}

// CheckReminders rebuilds the due set from current records. No future work
// is handed to the OS, so changing or removing a date cancels its old alert.
func (s *Server) CheckReminders(notify func(string) error) {
	a := s.app
	if a.machine == nil || a.machine.Read == nil || a.machine.Path == "" {
		return
	}
	cfg, err := a.machine.Read()
	if err != nil || (!alertEnabled(cfg.DeadlineAlert) && !alertEnabled(cfg.FollowUpAlert) && !alertEnabled(cfg.InterviewAlert) && !alertEnabled(cfg.AssessmentAlert)) {
		return
	}
	apps, err := a.workspace.Scan()
	if err != nil {
		return
	}
	now := a.clock()
	settings, _ := a.workspace.Settings()
	for _, app := range apps {
		if app.Malformed != nil || app.Status == store.StatusRejected || app.Status == store.StatusWithdrawn || a.workspace.ArchivedApplication(app.Folder) {
			continue
		}
		if group, ok := core.DeadlineGroupOf(app, settings.Rules, now); ok && group == core.DeadlineLive {
			if day, ok := schedule.Deadline(app, settings.Rules); ok {
				a.alert(now, app.Folder, 0, "Deadline", day.Format(time.DateOnly), cfg.DeadlineAlert, notify)
			}
		}
		if day, ok := schedule.FollowUpDueOn(app, now, cfg.FollowUpDays); ok && cfg.FollowUpDays > 0 {
			a.alert(now, app.Folder, 0, "Follow-up", day.Format(time.DateOnly), cfg.FollowUpAlert, notify)
		}
		if !alertEnabled(cfg.InterviewAlert) && !alertEnabled(cfg.AssessmentAlert) {
			continue
		}
		events, err := a.workspace.ApplicationEvents(a.id(app.Folder))
		if err != nil {
			continue
		}
		for _, event := range events {
			var label, setting string
			switch event.Kind {
			case "interview":
				label, setting = "Interview", cfg.InterviewAlert
			case "assessment":
				label, setting = "Assessment", cfg.AssessmentAlert
			default:
				continue
			}
			for _, date := range []string{event.At, event.Deadline} {
				a.alert(now, app.Folder, event.ID, label, date, setting, notify)
			}
		}
	}
}

func (a *app) alert(now time.Time, folder string, event int64, label, date, setting string, notify func(string) error) {
	if !alertEnabled(setting) {
		return
	}
	if len(date) == len(time.DateOnly) {
		date += "T09:00"
	}
	at, err := time.ParseInLocation("2006-01-02T15:04", date, now.Location())
	minutes, _ := strconv.Atoi(setting)
	if err != nil || now.Before(at.Add(-time.Duration(minutes)*time.Minute)) || !now.Before(at.Add(time.Minute)) {
		return
	}
	// Claim before delivery, including denied attempts. The key excludes lead
	// time so changing preferences cannot repeat an already delivered alert.
	key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s\x00%s", folder, event, label, date)))
	dir := filepath.Join(filepath.Dir(a.machine.Path), "reminders")
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%x", key)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	_ = file.Close()
	_ = notify(label + " reminder. Open Rolecall for details.")
}
