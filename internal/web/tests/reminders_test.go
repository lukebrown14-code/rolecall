package web_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestReminderSettings(t *testing.T) {
	s := restStart(t)
	says(t, s.get("/settings?group=Tracking"), "Interview alerts", "Assessment alerts", "Deadline alerts", "Follow-up alerts", "Off")
	for _, kind := range []string{"interview", "assessment", "deadline", "follow_up"} {
		key := kind + "_alert"
		save := func(value string) string {
			return s.post("/settings/config", url.Values{"key": {key}, "value": {value}})
		}
		says(t, save("15"), "15 minutes before")
		says(t, save("-1"), "Choose a reminder time")
		if !strings.Contains(s.configText(), key+` = "15"`) {
			t.Fatal(s.configText())
		}
	}
}
