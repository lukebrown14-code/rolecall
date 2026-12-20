package screens

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestReminderSchedulingFollowsSettingsChoices(t *testing.T) {
	setting, ok := configSettingByKey("interview_alert")
	if !ok {
		t.Fatal("missing interview alert setting")
	}
	i := slices.IndexFunc(setting.Choices, func(c choice) bool { return c.Value == "15" })
	if i < 0 {
		t.Fatal("missing 15-minute choice")
	}
	original := setting.Choices[i]
	t.Cleanup(func() { setting.Choices[i] = original })
	setting.Choices[i] = choice{Value: "30", Label: "30 minutes before"}

	const timing = "30"
	if _, err := configValue(setting, timing); err != nil {
		t.Fatalf("Settings refused the new timing: %v", err)
	}
	notified := false
	check := reminderCheck{
		app: &app{workspace: &store.Store{}, machine: &Machine{Path: filepath.Join(t.TempDir(), "config.toml")}},
		now: time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC),
		notify: func(string) error {
			notified = true
			return nil
		},
	}
	check.alert(store.Application{Folder: "jobs/SWE/fern"}, 1, "Interview", "2026-12-22T10:00", timing)
	if !notified {
		t.Fatal("scheduler did not deliver an alert for the new Settings choice")
	}
}
