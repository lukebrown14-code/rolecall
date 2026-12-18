package web_test

import (
	"net/url"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestTrackPositioningFromDesktop(t *testing.T) {
	root := restartWorkspace(t)
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, d.get("/settings?group=Tracking"), "Edit positioning")
	path := "/settings/track/positioning"
	says(t, d.post(path, url.Values{"name": {"SWE"}, "rev": {"0"}, "emphasis": {"Infrastructure delivery"}, "tone": {"Plain"}, "restrictions": {"No team size claims"}}), "Saved positioning")
	says(t, d.get(path+"?name=SWE"), "Infrastructure delivery", "Plain", "No team size claims")
	says(t, d.post(path, url.Values{"name": {"SWE"}, "rev": {"0"}, "emphasis": {"Stale edit"}}), "positioning changed")
}
