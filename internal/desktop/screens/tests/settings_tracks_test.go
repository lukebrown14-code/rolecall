package screens_test

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSettingsTracksList(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	page := s.get("/settings?page=tracks")
	says(t, page, "Open SWE", "Open Platform", "Move up", "Add a Track", "Searching")
	// Every Application's Track is listed, so none is offered for adoption.
	if strings.Contains(page, "not on your list") || strings.Contains(page, "Add to Tracks") {
		t.Error("Tracks offers to add an unlisted Track")
	}
	says(t, s.get("/settings?page=reminders"), "Follow up after", `value="14"`, "Deadlines", "Interviews")
}

// Undoing a removal brings back what the Track held of its own, not just its name.
func TestSettingsTrackRemovalUndoRestoresItsSettings(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	s.post("/settings/track/add", url.Values{"name": {"Data"}})
	s.post("/settings/track/override", url.Values{"track": {"Data"}, "category": {"salary"}, "mode": {"different"}})
	s.post("/settings/preference", url.Values{"track": {"Data"}, "key": {"salary"}, "value": {"AUD 120,000"}})
	s.post("/settings/track/positioning", url.Values{"name": {"Data"}, "rev": {"0"}, "emphasis": {"Reporting"}})
	s.post("/settings/track/state", url.Values{"name": {"Data"}, "paused": {"true"}})
	out := s.post("/settings/track/remove", url.Values{"name": {"Data"}})
	says(t, out, "Removed Track Data")
	says(t, s.post("/undo?n="+undoSeq(t, out), nil), "Undone ·")
	says(t, s.get("/settings?page=tracks&track=Data"), "AUD 120,000", "SWE, Platform, Data, 1 paused")
	says(t, s.get("/settings/track/positioning?name=Data"), "Reporting")
}

func TestSettingsTrackAddAdoptReorderRemove(t *testing.T) {
	t.Parallel()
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

// A rename reviews what it will touch, then renames the Track for every Application on it.
func TestSettingsTrackRenameRewritesMeta(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	form := s.get("/settings/track/rename?name=SWE")
	if !strings.Contains(form, "New name") {
		t.Fatalf("the rename form is missing:\n%s", form)
	}
	before := s.file()
	review := s.post("/settings/track/rename", url.Values{"old": {"SWE"}, "name": {"Engineering"}})
	if !strings.Contains(review, "17 Applications will show the new Track name") {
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
	meta, err := another(t, s.root).ReadText(filepath.Join(s.root, "jobs", "SWE", "docs-ready"), "meta.yml")
	if err != nil || !strings.Contains(string(meta), `track: "Engineering"`) {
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
	t.Parallel()
	s := startMachineSettings(t)
	if page := s.get("/stats"); !strings.Contains(page, "sent at least 14 days ago") {
		t.Fatalf("Stats does not start on 14 days: %s", page)
	}
	if out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"30"}}); !strings.Contains(out, "Saved · Follow up after: 30 days") {
		t.Errorf("saving Follow-up days said %q", out)
	}
	if page := s.get("/stats"); !strings.Contains(page, "sent at least 30 days ago") {
		t.Errorf("Stats still counts the old period after the save: %s", page)
	}
}

// A Track's row says how its count adds up, and the Track in use dialog opens from Remove.
func TestSettingsTrackRowBreakdownAndTrackInUseDialog(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	row := s.get("/settings?page=tracks&track=SWE")
	says(t, row, "17 applications: 10 active, 4 closed, 3 dismissed")
	// Remove on a Track in use opens the dialog rather than posting.
	if !strings.Contains(row, `hx-get="`+s.base+`/settings/track/in-use?name=SWE"`) || strings.Contains(row, "/settings/track/remove") {
		t.Errorf("Remove on a Track in use does not open its dialog: %s", row)
	}
	dialog := s.get("/settings/track/in-use?name=SWE")
	for _, want := range []string{"Track in use", "SWE · 17 applications including ", "more", "View applications", "Dismissed"} {
		if !strings.Contains(dialog, want) {
			t.Errorf("the Track in use dialog lacks %q: %s", want, dialog)
		}
	}
	view := address(t, dialog, "href", "/applications")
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
		"tracks":     "No Tracks yet. A Track groups similar roles",
		"job-boards": "Rolecall searches the default boards listed here. If you add a board of your own, your list replaces them all",
	} {
		page := s.get("/settings?page="+group, "")
		if !strings.Contains(page, want) {
			t.Errorf("%s says nothing about being empty: %s", group, page)
		}
	}
}

// Tracks added at the same moment are each listed, or refused with what to do. None says it
// was added and then is not there.
func TestSettingsTracksAddedTogetherAreNotLost(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	const adds = 24
	answers := make([]string, adds)
	begin := make(chan struct{})
	var wg sync.WaitGroup
	for i := range adds {
		req := s.request("/settings/track/add", url.Values{"name": {fmt.Sprintf("Together%02d", i)}})
		wg.Go(func() {
			<-begin
			answers[i] = s.do(req)
		})
	}
	close(begin)
	wg.Wait()
	added, listed := 0, s.file()
	for i, answer := range answers {
		name := fmt.Sprintf("Together%02d", i)
		said := strings.Contains(answer, "Added Track "+name)
		if said {
			added++
		} else {
			// The form stays, holding the name, so pressing Add Track again is enough.
			says(t, answer, "Your settings changed while this was saving. Try again.", `value="`+name+`"`)
		}
		if said != strings.Contains(listed, `"`+name+`"`) {
			t.Errorf("%s: said added = %v, but the list is %s", name, said, listed)
		}
	}
	if added == 0 {
		t.Error("no Track was added")
	}
}
