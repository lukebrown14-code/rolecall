package screens_test

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Each test makes a change in Settings, has another writer change the same Workspace, then
// presses Undo (or the other way round, for a change that changes nothing).

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func settingsOf(t *testing.T, s *store.Store) store.WorkspaceSettings {
	t.Helper()
	ws, err := s.Settings()
	must(t, err)
	must(t, ws.Err)
	return ws
}

func sourceNames(t *testing.T, s *store.Store) []string {
	t.Helper()
	var names []string
	for _, src := range settingsOf(t, s).SourceList {
		names = append(names, src.Name)
	}
	return names
}

func (r *machineSettingsRun) undo(answer string) string {
	r.t.Helper()
	return r.post("/undo?n="+undoSeq(r.t, answer), nil)
}

func noUndo(t *testing.T, answer string) {
	t.Helper()
	if strings.Contains(answer, "/undo?n=") {
		t.Errorf("a change that changed nothing offers Undo:\n%s", answer)
	}
}

func wantTracks(t *testing.T, s *store.Store, want ...string) {
	t.Helper()
	got, err := s.Tracks()
	must(t, err)
	if !slices.Equal(got, want) {
		t.Errorf("Tracks = %q, want %q", got, want)
	}
}

func TestUndoTrackAddKeepsAnothersTrack(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
	must(t, other.AddTrack("Theirs"))
	says(t, s.undo(out), "Undone ·")
	wantTracks(t, other, "SWE", "Platform", "Theirs")
}

func TestUndoTrackAddLeavesATrackSinceWrittenFor(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
	must(t, other.SaveTrackPositioning("Data", store.TrackPositioning{Emphasis: "Reporting"}))
	says(t, s.undo(out), "Remove it on its own page")
	wantTracks(t, other, "SWE", "Platform", "Data")
}

func TestUndoTrackRemovalKeepsAnothersTrack(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.SetTracks([]string{"SWE", "Data", "Platform"}))
	must(t, other.SaveTrackPositioning("Data", store.TrackPositioning{Emphasis: "Reporting"}))
	_, err := other.DiscoverySkip("Data", "https://example.test/jobs/1", "Example", "Analyst", "", "Too junior")
	must(t, err)
	out := s.post("/settings/track/remove", url.Values{"name": {"Data"}})
	must(t, other.AddTrack("Theirs"))
	says(t, s.undo(out), "Undone ·")
	wantTracks(t, other, "SWE", "Data", "Platform", "Theirs")
	p, err := other.TrackPositioning("Data")
	must(t, err)
	reason, err := other.DiscoverySkip("Data", "https://example.test/jobs/1", "Example", "Analyst", "", "")
	must(t, err)
	if p.Emphasis != "Reporting" || reason != "Too junior" {
		t.Errorf("the Track came back with emphasis %q and skipped ad %q", p.Emphasis, reason)
	}
}

func TestUndoTrackRemovalLeavesATrackAddedAgain(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.AddTrack("Data"))
	out := s.post("/settings/track/remove", url.Values{"name": {"Data"}})
	must(t, other.AddTrack("Data"))
	must(t, other.SaveTrackPositioning("Data", store.TrackPositioning{Emphasis: "Theirs"}))
	says(t, s.undo(out), "is on your list again")
	p, err := other.TrackPositioning("Data")
	must(t, err)
	if p.Emphasis != "Theirs" {
		t.Errorf("Undo wrote over the other writer's Track: %q", p.Emphasis)
	}
}

func TestUndoTrackMoveRefusesAChangedList(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	out := s.post("/settings/track/move", url.Values{"name": {"Platform"}})
	must(t, other.AddTrack("Theirs"))
	says(t, s.undo(out), "Use Move up")
	wantTracks(t, other, "Platform", "SWE", "Theirs")
}

func TestUndoSourceRemovalKeepsAnothersSource(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	before := sourceNames(t, other)
	out := s.post("/settings/source/remove", url.Values{"name": {before[0]}})
	must(t, other.AddSource(store.Source{Name: "theirs", Type: store.SourceManual}))
	says(t, s.undo(out), "Undone ·")
	if got, want := sourceNames(t, other), append(before, "theirs"); !slices.Equal(got, want) {
		t.Errorf("Sources = %q, want %q", got, want)
	}
}

func TestUndoSourceAddLeavesAnEditedSource(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	out := s.post("/settings/source/save", url.Values{"old": {""}, "name": {"Jora"}, "type": {"manual"}, "access": {"unknown"}})
	must(t, other.UpdateSource("Jora", store.Source{Name: "Jora", Type: store.SourceManual, URL: "https://example.test", Access: "unknown"}))
	says(t, s.undo(out), "has changed since")
	if !slices.Contains(sourceNames(t, other), "Jora") {
		t.Error("Undo removed a Source another writer had edited")
	}
}

// Each value has one Undo that must not write over what another writer set after it.
func TestUndoLeavesAValueChangedSince(t *testing.T) {
	cases := []struct {
		name, path string
		form       url.Values
		theirs     func(*store.Store) error
		read       func(*testing.T, *store.Store) any
	}{
		{"gate", "/settings/gate", url.Values{"key": {"resume-length"}, store.GateResumePages: {"3"}},
			func(s *store.Store) error { return s.SetGates(map[string]string{store.GateResumePages: "4"}) },
			func(t *testing.T, s *store.Store) any { return settingsOf(t, s).ResumePageTarget }},
		{"rule", "/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"10"}},
			func(s *store.Store) error { return s.SetSearchRule(store.RuleMaxPostingAge, "20") },
			func(t *testing.T, s *store.Store) any { return settingsOf(t, s).Rules.MaxPostingAgeDays }},
		{"age", "/settings/age", url.Values{"label": {"1mo ago"}, "value": {store.LabelKeep}},
			func(s *store.Store) error { return s.SetAgeLabel("1mo ago", store.LabelDiscard) },
			func(t *testing.T, s *store.Store) any { return settingsOf(t, s).Rules.AmbiguousAgeLabels["1mo ago"] }},
		{"applicant limit", "/settings/source/limit", url.Values{"name": {"linkedin"}, "value": {"50"}},
			func(s *store.Store) error { return s.SetApplicantCap("linkedin", 70) },
			func(t *testing.T, s *store.Store) any { return settingsOf(t, s).Rules.MaxApplicants["linkedin"] }},
		{"search preference", "/settings/preference", url.Values{"key": {"salary"}, "value": {"AUD 100,000"}},
			func(s *store.Store) error {
				now, err := s.SearchPreferences("")
				if err != nil {
					return err
				}
				theirs := "AUD 200,000"
				return s.SaveSearchPreferences("", now.Revision, store.SearchPreferenceValues{Salary: &theirs}, nil)
			},
			func(t *testing.T, s *store.Store) any {
				now, err := s.SearchPreferences("")
				must(t, err)
				return *now.Effective.Salary
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := startMachineSettings(t)
			other := another(t, s.root)
			out := s.post(c.path, c.form)
			must(t, c.theirs(other))
			want := c.read(t, other)
			says(t, s.undo(out), "has changed since")
			if got := c.read(t, other); got != want {
				t.Errorf("after Undo the value is %v, want the other writer's %v", got, want)
			}
		})
	}
}

func TestUndoConfigLeavesAHandEdit(t *testing.T) {
	s := startMachineSettings(t)
	out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"20"}})
	s.setConfig(strings.Replace(s.configText(), "follow_up_days = 20", "follow_up_days = 30", 1))
	says(t, s.undo(out), "has changed since")
	if !strings.Contains(s.configText(), "follow_up_days = 30") {
		t.Errorf("Undo wrote over a hand edit:\n%s", s.configText())
	}
}

// A change to what already holds would have an Undo that only takes back another's change.
func TestSettingsUnchangedOffersNoUndo(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.SetTrackPaused("SWE", true))
	noUndo(t, s.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"true"}}))
	must(t, other.SetSourceEnabled("linkedin", false))
	noUndo(t, s.post("/settings/source/toggle", url.Values{"name": {"linkedin"}, "value": {"off"}}))
	must(t, other.SetGates(map[string]string{store.GateResumePages: "3"}))
	noUndo(t, s.post("/settings/gate", url.Values{"key": {"resume-length"}, store.GateResumePages: {"3"}}))
	must(t, other.SetSearchRule(store.RuleMaxPostingAge, "20"))
	noUndo(t, s.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"20"}}))
	noUndo(t, s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"14"}}))
	first := s.post("/settings/preference", url.Values{"key": {"salary"}, "value": {"AUD 100,000"}})
	again := s.post("/settings/preference", url.Values{"key": {"salary"}, "value": {"AUD 100,000"}})
	// The answer redraws the page, where only the first save's Undo may still stand.
	if strings.Contains(again, "/undo?n=") && undoSeq(t, again) != undoSeq(t, first) {
		t.Errorf("saving the same preference offers a new Undo:\n%s", again)
	}
}
