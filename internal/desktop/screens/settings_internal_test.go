package screens

import (
	"testing"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The directory and every row of a page must come from the same config read. A hand edit
// during a request should take effect the next time the page is opened.
func TestSettingsPageReadsMachineOnce(t *testing.T) {
	ws, err := store.OpenWorkspace(testenv.SQLiteFixture(t, "../../../fixtures/workspace"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	reads := 0
	a := app{workspace: ws, machine: &Machine{Read: func() (configfile.Config, error) {
		reads++
		return configfile.Config{Theme: configfile.ThemeLight, FollowUpDays: 14}, nil
	}}}
	for _, name := range []string{pageAppearance, pageReminders, pageFiles} {
		reads = 0
		page, err := a.buildSettings(settingsView{Page: name})
		if err != nil {
			t.Fatal(err)
		}
		if page.Error != nil || len(page.Settings) == 0 || reads != 1 {
			t.Errorf("%s: %d settings, %d reads, error %+v", name, len(page.Settings), reads, page.Error)
		}
	}
}
