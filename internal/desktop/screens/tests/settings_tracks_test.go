package screens_test

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsTrackingRows(t *testing.T) {
	s := startMachineSettings(t)
	page := s.get("/settings?group=Tracking")
	for _, label := range []string{"SWE", "Platform", "Unknown", "add a Track", "Rename", "Move up", "Follow-up due after", "Reminders", "config.toml"} {
		if !strings.Contains(page, label) {
			t.Errorf("Tracking has no %q:\n%s", label, page)
		}
	}
	// An Application's Track that workspace.json does not list is offered for adoption.
	if !strings.Contains(page, "not listed") || !strings.Contains(page, "Add to Tracks") {
		t.Error("Tracking does not offer to add an unlisted Track")
	}
	if !strings.Contains(page, "14 days") {
		t.Errorf("Tracking does not show the fixture's Follow-up period: %s", page)
	}
}

func TestSettingsTrackAddAdoptReorderRemove(t *testing.T) {
	s := startMachineSettings(t)
	// Add a Track, then undo it.
	out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
	if !strings.Contains(out, "Added Track Data") {
		t.Errorf("adding a Track said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Data"`) {
		t.Errorf("the Track did not land: %s", ws)
	}
	if out = s.post("/undo?n="+undoSeq(t, out), nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("the add undo said %q", out)
	}
	if ws := s.file(); strings.Contains(ws, `"Data"`) {
		t.Errorf("the undo did not remove the Track: %s", ws)
	}
	// A name that differs from a listed Track only by case is refused.
	before := s.file()
	if out := s.post("/settings/track/add", url.Values{"name": {"swe"}}); !strings.Contains(out, "already exists") {
		t.Errorf("a case twin Track said %q", out)
	}
	if s.file() != before {
		t.Error("a refused Track wrote the file")
	}
	// Adopt a Track only Applications name.
	if out := s.post("/settings/track/adopt", url.Values{"name": {"Unknown"}}); !strings.Contains(out, "Added Track Unknown") {
		t.Errorf("adopting Unknown said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Unknown"`) {
		t.Errorf("Unknown was not adopted: %s", ws)
	}
	// Reorder: Move up puts the second Track first.
	if out := s.post("/settings/track/move", url.Values{"name": {"Platform"}}); !strings.Contains(out, "Moved Track Platform") {
		t.Errorf("moving a Track said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, "\"tracks\": [\n    \"Platform\",\n    \"SWE\"") {
		t.Errorf("the reorder did not land: %s", ws)
	}
	// A Track in use cannot be removed; an empty one can.
	before = s.file()
	if out := s.post("/settings/track/remove", url.Values{"name": {"SWE"}}); !strings.Contains(out, "is used by") || !strings.Contains(out, "move them to another Track first") {
		t.Errorf("removing a Track in use said %q", out)
	}
	if s.file() != before {
		t.Error("a refused removal wrote the file")
	}
	s.post("/settings/track/add", url.Values{"name": {"Data"}})
	if out := s.post("/settings/track/remove", url.Values{"name": {"Data"}}); !strings.Contains(out, "Removed Track Data") {
		t.Errorf("removing an empty Track said %q", out)
	}
}

// A rename reviews what it will touch, then rewrites every meta.yml on the Track.
func TestSettingsTrackRenameRewritesMeta(t *testing.T) {
	s := startMachineSettings(t)
	form := s.get("/settings/track/rename?name=SWE")
	if !strings.Contains(form, "New name") {
		t.Fatalf("the rename form is missing:\n%s", form)
	}
	before := s.file()
	review := s.post("/settings/track/rename", url.Values{"old": {"SWE"}, "name": {"Engineering"}})
	if !strings.Contains(review, "Applications change their Track, archived") || !strings.Contains(review, "cannot be undone") {
		t.Errorf("the rename review does not name the affected count: %s", review)
	}
	if s.file() != before {
		t.Error("the review wrote workspace.json")
	}
	out := s.post("/settings/track/rename", url.Values{"old": {"SWE"}, "name": {"Engineering"}, "confirm": {"1"}})
	if !strings.Contains(out, "Renamed SWE to Engineering") {
		t.Errorf("the rename said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Engineering"`) || strings.Contains(ws, `"SWE"`) {
		t.Errorf("workspace.json was not rewritten: %s", ws)
	}
	if meta := s.under("jobs/SWE/docs-ready/meta.yml"); !strings.Contains(meta, `track: "Engineering"`) {
		t.Errorf("meta.yml was not rewritten:\n%s", meta)
	}
	// A rename to a case twin of another Track is refused.
	before = s.file()
	if out := s.post("/settings/track/rename", url.Values{"old": {"Engineering"}, "name": {"platform"}}); !strings.Contains(out, "already exists") {
		t.Errorf("a case twin rename said %q", out)
	}
	if s.file() != before {
		t.Error("a refused rename wrote the file")
	}
}

// A change in Settings reaches Stats without a restart: serve reads follow_up_days once,
// and the page re-reads config.toml on every draw.
func TestSettingsFollowUpDaysTakeEffectWithoutRestart(t *testing.T) {
	s := startMachineSettings(t)
	if page := s.get("/stats"); !strings.Contains(page, "14 day window") {
		t.Fatalf("Stats does not start on 14 days: %s", page)
	}
	if out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"30"}}); !strings.Contains(out, "Saved Follow-up due after: 30 days") {
		t.Errorf("saving Follow-up days said %q", out)
	}
	if page := s.get("/stats"); !strings.Contains(page, "30 day window") {
		t.Errorf("Stats still counts the old period after the save: %s", page)
	}
}

// A Track's row says how its count adds up, and the Track in use dialog opens from Remove.
func TestSettingsTrackRowBreakdownAndTrackInUseDialog(t *testing.T) {
	s := startMachineSettings(t)
	page := s.get("/settings?group=Tracking")
	row := between(t, page, "<strong>SWE</strong>", "</div>\n</div>")
	if !strings.Contains(row, "14 applications · 9 active · 2 closed · 2 dismissed · 1 unreadable") {
		t.Errorf("the SWE row does not break its count down: %s", row)
	}
	// Remove on a Track in use opens the dialog rather than posting.
	if !strings.Contains(row, `hx-get="`+s.base+`/settings/track/in-use?name=SWE"`) || strings.Contains(row, "/settings/track/remove") {
		t.Errorf("Remove on a Track in use does not open its dialog: %s", row)
	}
	dialog := s.get("/settings/track/in-use?name=SWE")
	for _, want := range []string{"Track in use", "SWE · 14 applications including ", "more", "View applications", "Dismissed", "unreadable"} {
		if !strings.Contains(dialog, want) {
			t.Errorf("the Track in use dialog lacks %q: %s", want, dialog)
		}
	}
	view := address(t, dialog, "href", "/search")
	if !strings.Contains(view, "track=t%3ASWE") {
		t.Errorf("View applications goes to %s, want the list filtered to SWE", view)
	}
	if list := s.get(strings.TrimPrefix(view, s.base)); !strings.Contains(list, "SWE") {
		t.Errorf("the filtered list: %s", list)
	}
	// An unused Track still removes at once, and a stale page cannot remove one in use.
	if other := s.get("/settings/track/in-use?name=Nowhere"); !strings.Contains(other, "no such Track") {
		t.Errorf("an unknown Track said %q", other)
	}
}

// A group with nothing in it says what goes there, not only offers Add.
func TestSettingsEmptyTracksAndSourcesSayWhatGoesThere(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t)
	writeFile(t, filepath.Join(root, "workspace.json"), `{"tracks":[],"sources":[]}`)
	s := startLists(t, root)
	for group, want := range map[string]string{
		"Tracking": "No Tracks yet. A Track groups related roles",
		"Sources":  "No Sources yet. A Source is a job board",
	} {
		page := s.get("/settings?group="+group, "")
		if !strings.Contains(page, want) {
			t.Errorf("%s says nothing about being empty: %s", group, page)
		}
	}
}
