package screens

import (
	"testing"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// All rows of a group must come from the same config read. A hand edit
// during a request should take effect the next time the group is opened.
func TestSettingsGroupReadsMachineOnce(t *testing.T) {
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
	for _, group := range []string{groupAppearance, groupTracking} {
		reads = 0
		page, err := a.buildSettings(group)
		if err != nil {
			t.Fatal(err)
		}
		if page.Error != nil || len(page.Rows) == 0 || reads != 1 {
			t.Errorf("%s: %d rows, %d reads, error %+v", group, len(page.Rows), reads, page.Error)
		}
	}
}
