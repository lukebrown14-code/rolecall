package screens_test

import (
	"net/url"
	"testing"
)

func TestTrackPositioningFromDesktop(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, d.get("/settings?page=tracks&track=SWE"), "How to present you", "Nothing written yet")
	path := "/settings/track/positioning"
	says(t, d.post(path, url.Values{"name": {"SWE"}, "rev": {"0"}, "emphasis": {"Infrastructure delivery"}, "tone": {"Plain"}, "restrictions": {"No team size claims"}}), "Saved how to present you for SWE")
	says(t, d.get(path+"?name=SWE"), "Infrastructure delivery", "Plain", "No team size claims")
	says(t, d.post(path, url.Values{"name": {"SWE"}, "rev": {"0"}, "emphasis": {"Stale edit"}}), "positioning changed")
}
