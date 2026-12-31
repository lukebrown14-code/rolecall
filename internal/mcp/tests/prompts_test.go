package mcp_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type jsonRaw = json.RawMessage

// replacement is a call that replaces a whole record, category or list, on a Workspace that
// setup has given something to lose.
type replacement struct {
	tool  string
	setup func(t *testing.T, s *store.Store)
	args  func(t *testing.T, session *sdk.ClientSession, s *store.Store) args
	// want are lines of the question, in order. Cleared values come first.
	want []string
	// silent is what the question must not say.
	silent []string
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func appFolder(s *store.Store) string { return filepath.Join(s.Root(), "jobs", guardedApp) }

func hasEvent(t *testing.T, s *store.Store) {
	t.Helper()
	_, err := s.SaveApplicationEvent(guardedApp, 0, 0, store.EventDetails{Kind: "interview", Title: "First round", At: "2027-01-05T10:00",
		Contacts: "Ann Example", Notes: "Bring the fictional portfolio"})
	must(t, err)
}

func hasPreferences(t *testing.T, s *store.Store, track string) {
	t.Helper()
	now, err := s.SearchPreferences(track)
	must(t, err)
	salary := "AUD 150,000 a year"
	must(t, s.SaveSearchPreferences(track, now.Revision, store.SearchPreferenceValues{
		Salary: &salary, Search: &store.SearchCriteria{Required: "Go", Prefer: "Small teams", DealBreaker: "On call"}}, nil))
}

func hasPositioning(t *testing.T, s *store.Store) {
	t.Helper()
	must(t, s.SaveTrackPositioning("SWE", store.TrackPositioning{Emphasis: "Backend work", Tone: "Plain", Restrictions: "Never name Fern"}))
}

func hasProfileText(t *testing.T, s *store.Store, text string) {
	t.Helper()
	doc, err := s.ReadProfileDocument("projects.md")
	must(t, err)
	_, err = s.ReplaceProfileDocument("projects.md", text, doc.Revision())
	must(t, err)
}

func hasNotes(t *testing.T, s *store.Store, text string) {
	t.Helper()
	notes, err := s.ReadNotes(appFolder(s))
	must(t, err)
	_, _, err = s.EditNotes(appFolder(s), []byte(text), notes.Revision(), "test")
	must(t, err)
}

func hasFact(t *testing.T, s *store.Store) int64 {
	t.Helper()
	must(t, s.ChangeProfileRecord(store.ProfileChange{Action: "add", Kind: "evidence", Text: "Led four fictional engineers", Source: "Interview", Application: guardedApp}))
	facts, err := s.CurrentEvidence()
	must(t, err)
	return facts[0].ID
}

func hasRole(t *testing.T, s *store.Store) {
	t.Helper()
	must(t, s.SaveTargetRole(store.TargetRole{ID: "fictional", Track: "SWE", Category: "Engineering", Priority: "primary", Titles: []string{"Backend Engineer", "Go Developer"},
		SearchTerms: []string{"golang", "api"}, Evidence: "Fictional evidence", Gaps: "None"}))
}

// nothing is the setup of a call whose fixture already has something to lose.
func nothing(*testing.T, *store.Store) {}

func hasAttached(t *testing.T, s *store.Store) {
	t.Helper()
	slot, err := store.ApplicationSlot(filepath.Join(s.Root(), "jobs", writtenID), store.AttachedResume)
	must(t, err)
	file, err := store.ReadUpload("old.pdf", strings.NewReader("%PDF-1.4 fictional"))
	must(t, err)
	_, _, err = s.Attach(slot, file, "")
	must(t, err)
}

func roleRevision(t *testing.T, s *store.Store) store.Revision {
	t.Helper()
	roles, err := s.TargetRoles()
	must(t, err)
	return roles[slices.IndexFunc(roles, func(r store.TargetRole) bool { return r.ID == "fictional" })].Revision
}

func hasAnswer(t *testing.T, s *store.Store, value string) {
	t.Helper()
	doc, err := s.FormAnswersDocument()
	must(t, err)
	_, err = s.ChangeFormAnswer("work_rights.notice", &value, doc.Revision())
	must(t, err)
}

var longNotes = strings.Repeat("The same opening words. ", 40)

var replacements = map[string]replacement{
	"a deleted document": {
		tool: "delete_document", setup: nothing,
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"id": writtenID, "file": "resume", "was": documentVersions(t, session, writtenID, "resume").current()}
		},
		want: []string{"Application \"" + writtenID + "\""},
	},
	"an attached file, by another": {
		tool: "attach_file", setup: hasAttached,
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"id": writtenID, "document": "resume", "name": "new.pdf", "content_base64": "JVBERi0xLjQ=",
				"was": documentVersions(t, session, writtenID, "attached-resume").current()}
		},
		want: []string{"Application \"" + writtenID + "\"", `attached now: "old.pdf"`},
	},
	"an attached file, by none": {
		tool: "remove_attached_file", setup: hasAttached,
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"id": writtenID, "document": "resume", "was": documentVersions(t, session, writtenID, "attached-resume").current()}
		},
		want: []string{"Application \"" + writtenID + "\"", `attached now: "old.pdf"`},
	},
	"the order of the Tracks": {
		tool: "reorder_tracks", setup: nothing,
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			names, err := s.Tracks()
			must(t, err)
			slices.Reverse(names)
			return args{"names": names}
		},
		want: []string{"all Tracks", `order now: "SWE", "Platform"`},
	},
	"a deleted role family": {
		tool: "delete_target_role", setup: hasRole,
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			return args{"id": "fictional", "revision": roleRevision(t, s)}
		},
		want: []string{`role family "fictional"`, `track: "SWE"`, `titles: "Backend Engineer", "Go Developer"`},
	},
	"a deleted item, by putting it back": {
		tool: "restore_deleted_item", setup: func(t *testing.T, s *store.Store) {
			hasRole(t, s)
			_, err := s.DeleteTargetRole("fictional", roleRevision(t, s))
			must(t, err)
		},
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			items, err := s.DeletedItems()
			must(t, err)
			return args{"deleted_item": items[0].ID}
		},
		want: []string{`role family "fictional"`, "deleted: "},
	},
	"an event without its date, contacts and notes": {
		tool: "save_application_event", setup: hasEvent,
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			events, err := s.ApplicationEvents(guardedApp)
			must(t, err)
			return args{"id": guardedApp, "event_id": events[0].ID, "revision": events[0].Revision, "event": args{"kind": "interview", "title": "Second round", "place": "Online"}}
		},
		want: []string{`event "First round"`, `- event.at: cleared, was "2027-01-05T10:00"`, `- event.contacts: cleared, was "Ann Example"`,
			`- event.notes: cleared, was "Bring the fictional portfolio"`, `- event.title: "Second round", was "First round"`, `- event.place: "Online"`},
		silent: []string{"event.kind"},
	},
	"search preferences with one field": {
		tool: "save_search_preferences", setup: func(t *testing.T, s *store.Store) { hasPreferences(t, s, "") },
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			now, err := s.SearchPreferences("")
			must(t, err)
			return args{"revision": now.Revision, "confirmed": true, "values": args{"search": args{"required": "Rust"}}}
		},
		want:   []string{`- values.search.deal_breaker: cleared, was "On call"`, `- values.search.prefer: cleared, was "Small teams"`, `- values.search.required: "Rust", was "Go"`},
		silent: []string{"salary"},
	},
	"a Track's search preferences reset": {
		tool: "save_search_preferences", setup: func(t *testing.T, s *store.Store) { hasPreferences(t, s, "SWE") },
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			now, err := s.SearchPreferences("SWE")
			must(t, err)
			return args{"track": "SWE", "revision": now.Revision, "confirmed": true, "reset": []string{"salary", "search"}}
		},
		want: []string{`- salary: cleared, was "AUD 150,000 a year"`, `- search.deal_breaker: cleared, was "On call"`, `- search.required: cleared, was "Go"`, `- reset: "salary", "search"`},
	},
	"Workspace settings": {
		tool: "update_settings",
		setup: func(t *testing.T, s *store.Store) {
			must(t, s.SetSearchRule(store.RuleExcludeTitles, "Lead"))
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"revision": getSettings(t, session, "").Revision, "confirmed": true, "values": args{
				"blockers":      nil,
				"search_rules":  args{"max_posting_age_days": 14, "max_applicants": args{"linkedin": 100}, "ambiguous_age_labels": nil},
				"search_area":   args{"places": []string{"Fernville"}, "remote": "in-places"},
				"sources":       []any{args{"name": "linkedin", "type": "browser", "url": "https://www.linkedin.com/jobs/search/?keywords=engineer", "enabled": false}},
				"letterWordCap": 321,
			}}
		},
		want: []string{`- blockers: cleared, was `, `- search_area.places: removes "Australia"`, `- "search_rules.ambiguous_age_labels.1mo ago": cleared, was "discard"`,
			`- sources: removes "greenhouse", "company-careers"`,
			`- search_rules.max_posting_age_days: 14, was 30`, `- letterWordCap: 321`, `- search_area.places: adds "Fernville"`},
		silent: []string{"max_applicants", "max_contract_months", "exclude_titles", "search_area.remote", "sources.linkedin.url"},
	},
	"an earlier setting": {
		tool: "restore_setting", setup: func(t *testing.T, s *store.Store) {
			for _, places := range []string{`["Fernville"]`, `["Fernville","Orbit"]`} {
				_, revision, err := s.SettingValues()
				must(t, err)
				_, err = s.ChangeSettings(store.SettingsChange{Revision: revision, Values: map[string]jsonRaw{"search_area": jsonRaw(`{"places":` + places + `,"remote":"no"}`)}})
				must(t, err)
			}
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			now := getSettings(t, session, "search_area")
			return args{"revision": now.Revision, "version": now.History[1].Version}
		},
		want:   []string{`- search_area.places: removes "Orbit"`, `- from: `},
		silent: []string{"Fernville", "search_area.remote"},
	},
	"a Track's positioning": {
		tool: "save_track_positioning", setup: hasPositioning,
		args: func(*testing.T, *sdk.ClientSession, *store.Store) args {
			return args{"name": "SWE", "emphasis": "Platform work", "tone": "Plain", "restrictions": "", "revision": 1}
		},
		want:   []string{`- restrictions: cleared, was "Never name Fern"`, `- emphasis: "Platform work", was "Backend work"`},
		silent: []string{"- tone"},
	},
	"a suggestion for a Track with positioning": {
		tool: "apply_track_suggestion", setup: hasPositioning,
		args: func(*testing.T, *sdk.ClientSession, *store.Store) args {
			return args{"approved": true, "create_track": false, "positioning": args{"emphasis": "Platform work", "tone": "", "restrictions": "", "revision": 1},
				"role": args{"id": "platform", "track": "SWE", "category": "Engineering", "priority": "primary", "titles": []string{"Platform Engineer"},
					"search_terms": []string{"platform"}, "evidence": "Fictional", "gaps": "None"}}
		},
		want: []string{`- positioning.restrictions: cleared, was "Never name Fern"`, `- positioning.tone: cleared, was "Plain"`,
			`- positioning.emphasis: "Platform work", was "Backend work"`, `- role.titles: "Platform Engineer"`},
	},
	"a role family": {
		tool: "save_target_role", setup: hasRole,
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			roles, err := s.TargetRoles()
			must(t, err)
			return args{"id": "fictional", "track": "SWE", "category": "Engineering", "priority": "stretch", "titles": []string{"Backend Engineer", "Rust Developer"},
				"search_terms": []string{"golang", "api"}, "evidence": "Fictional evidence", "gaps": "None", "revision": roles[slices.IndexFunc(roles, func(r store.TargetRole) bool { return r.ID == "fictional" })].Revision}
		},
		want:   []string{`- titles: removes "Go Developer"`, `- priority: "stretch", was "primary"`, `- titles: adds "Rust Developer"`},
		silent: []string{"- search_terms", "- evidence"},
	},
	"a whole Profile file": {
		tool: "replace_profile_file", setup: func(t *testing.T, s *store.Store) {
			hasProfileText(t, s, "# Projects\n\nIntro.\n\n## Tide Tables\n\nPrints tides.\n\n## Fern Map\n\nMaps ferns.\n")
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"file": "projects.md", "revision": readProfile(t, session, "projects.md").Revision, "text": "# Projects\n\nIntro.\n\n## Tide Tables\n\nPrints fictional tides.\n\n## New One\n\nText.\n"}
		},
		want:   []string{`- section "Fern Map": cleared, was "Maps ferns."`, `- section "Tide Tables": "Prints fictional tides.", was "Prints tides."`, `- section "New One": "Text."`},
		silent: []string{"Intro"},
	},
	"a Profile section emptied": {
		tool: "replace_profile_section", setup: func(*testing.T, *store.Store) {},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"file": "projects.md", "revision": readProfile(t, session, "projects.md").Revision, "section": 0, "heading": "Tide Tables", "body": ""}
		},
		want: []string{`- body: cleared, was "A command-line tool that prints local tide times. Go, open source."`},
	},
	"an earlier Profile file": {
		tool: "restore_profile_version", setup: func(t *testing.T, s *store.Store) {
			hasProfileText(t, s, "# Projects\n\n## Tide Tables\n\nPrints tides.\n\n## Fern Map\n\nMaps ferns.\n")
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			versions := decode[profileHistoryOut](t, callTool(t, session, "profile_history", args{"file": "projects.md"})).Versions
			return args{"file": "projects.md", "was": versions[0].Version, "version": versions[1].Version}
		},
		want: []string{`- section "Fern Map": cleared, was "Maps ferns."`, `- section "Tide Tables": "A command-line tool`},
	},
	"earlier form answers": {
		tool: "restore_profile_version", setup: func(t *testing.T, s *store.Store) {
			hasAnswer(t, s, "Two weeks")
			hasAnswer(t, s, "Four weeks")
			name := "Alex"
			doc, err := s.FormAnswersDocument()
			must(t, err)
			_, err = s.ChangeFormAnswer("questions.nickname", &name, doc.Revision())
			must(t, err)
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			versions := decode[profileHistoryOut](t, callTool(t, session, "profile_history", args{"file": "form-answers.yml"})).Versions
			return args{"file": "form-answers.yml", "was": versions[0].Version, "version": versions[2].Version}
		},
		want: []string{`- questions.nickname: cleared, was "Alex"`, `- work_rights.notice: "Two weeks", was "Four weeks"`},
	},
	"a corrected fact without its Application": {
		tool: "correct_evidence", setup: func(t *testing.T, s *store.Store) { hasFact(t, s) },
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			facts, err := s.CurrentEvidence()
			must(t, err)
			return args{"was": facts[0].ID, "text": "Led five fictional engineers", "source": "Interview", "basis": "explicit"}
		},
		want: []string{`- application: cleared, was "` + guardedApp + `"`, `- text: "Led five fictional engineers", was "Led four fictional engineers"`},
	},
	"a form answer": {
		tool: "set_form_answer", setup: func(t *testing.T, s *store.Store) { hasAnswer(t, s, "Two weeks") },
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"key": "work_rights.notice", "value": "Four weeks", "revision": readAnswers(t, session).Revision}
		},
		want: []string{`- value: "Four weeks", was "Two weeks"`},
	},
	"a form answer removed": {
		tool: "remove_form_answer", setup: func(t *testing.T, s *store.Store) { hasAnswer(t, s, "Two weeks") },
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"key": "work_rights.notice", "revision": readAnswers(t, session).Revision}
		},
		want: []string{`- value: cleared, was "Two weeks"`},
	},
	"a corrected form answer": {
		tool: "correct_form_answer", setup: func(t *testing.T, s *store.Store) { hasAnswer(t, s, "Two weeks") },
		args: func(*testing.T, *sdk.ClientSession, *store.Store) args {
			return args{"key": "work_rights.notice", "previous": "Two weeks", "text": "Four weeks", "source": "Interview", "basis": "explicit"}
		},
		want: []string{`- text: "Four weeks", was "Two weeks"`},
	},
	"an Application's contacts and a value it sets by itself": {
		tool: "edit_application", setup: func(t *testing.T, s *store.Store) {
			people := []store.Contact{{Name: "Ann Example", Role: "Hiring manager"}, {Name: "Bo Example", Role: "Recruiter"}}
			_, err := s.EditApplication(appFolder(s), store.ApplicationEdit{Contacts: &people, NextStep: &store.NextStep{At: "2027-01-05", What: "Call Ann"},
				Fields: map[string]string{"location": "Fernville", "cover_letter_requirement": "required"}}, "test")
			must(t, err)
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"id": guardedApp, "expected_revision": getApp(t, session, guardedApp).Revision, "fields": args{
				"contacts": []any{args{"name": "Bo Example"}}, "next_step": args{"at": "2027-01-09"}, "location": nil, "resume_only": true, "title": "Engineer"}}
		},
		want: []string{`- contacts: removes "Ann Example"`, `- "contacts.Bo Example.role": cleared, was "Recruiter"`, `- location: cleared, was "Fernville"`, `- next_step.what: cleared, was "Call Ann"`,
			`- cover_letter_requirement: "omitted", was "required"`, `- next_step.at: "2027-01-09", was "2027-01-05"`, `- title: "Engineer", was "Backend Engineer (Level 3)"`},
	},
	"an Application's cleared date": {
		tool: "update_application", setup: func(t *testing.T, s *store.Store) {
			_, err := s.EditApplication(appFolder(s), store.ApplicationEdit{Fields: map[string]string{"closes": "2027-02-01"}}, "test")
			must(t, err)
		},
		args: func(*testing.T, *sdk.ClientSession, *store.Store) args {
			return args{"id": guardedApp, "fields": args{"closes": nil}}
		},
		want: []string{`- closes: cleared, was "2027-02-01"`},
	},
	"the Owner's Interest": {
		tool: "set_interest", setup: func(t *testing.T, s *store.Store) {
			_, err := s.EditApplication(appFolder(s), store.ApplicationEdit{Interest: ptr(store.Rating("High"))}, "test")
			must(t, err)
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"id": guardedApp, "expected_revision": getApp(t, session, guardedApp).Revision, "interest": ""}
		},
		want: []string{`- interest: cleared, was "High"`},
	},
	"the end of long notes": {
		tool: "edit_notes", setup: func(t *testing.T, s *store.Store) { hasNotes(t, s, longNotes+"Ask about the fictional bonus.\n") },
		args: func(t *testing.T, _ *sdk.ClientSession, s *store.Store) args {
			notes, err := s.ReadNotes(appFolder(s))
			must(t, err)
			return args{"id": guardedApp, "text": longNotes, "expected_revision": notes.Revision()}
		},
		want: []string{`- text: "…`, `was "…`, `Ask about the fictional bonus."`, "from where they differ"},
	},
	"an Application's earlier details": {
		tool: "restore_application_version", setup: func(t *testing.T, s *store.Store) {
			_, err := s.EditApplication(appFolder(s), store.ApplicationEdit{Fields: map[string]string{"location": "Fernville", "title": "Engineer"}}, "test")
			must(t, err)
		},
		args: func(t *testing.T, session *sdk.ClientSession, s *store.Store) args {
			changes, err := s.ApplicationChanges(appFolder(s))
			must(t, err)
			return args{"id": guardedApp, "version": changes[0].Version, "expected_revision": getApp(t, session, guardedApp).Revision}
		},
		want: []string{`- location: cleared, was "Fernville"`, `- from: `, `- title: "Backend Engineer (Level 3)", was "Engineer"`},
	},
	"an earlier Document": {
		tool: "restore_document_version", setup: func(t *testing.T, s *store.Store) {
			must(t, s.WriteDocument(appFolder(s), "gaps.md", []byte("Old fictional gaps\n")))
			must(t, s.WriteDocument(appFolder(s), "gaps.md", []byte("New fictional gaps\n")))
		},
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			versions := documentVersions(t, session, guardedApp, "gaps").Versions
			return args{"id": guardedApp, "file": "gaps", "was": versions[0].ID, "version": versions[1].ID}
		},
		want: []string{`- text: "Old fictional gaps", was "New fictional gaps"`},
	},
	"the Template": {
		tool: "set_template_preset", setup: func(t *testing.T, s *store.Store) { must(t, s.SetTemplatePreset("large_text")) },
		args: func(t *testing.T, session *sdk.ClientSession, _ *store.Store) args {
			return args{"preset": "default", "expected_revision": getSettings(t, session, "").Revision}
		},
		want: []string{`- preset: "default", was "large_text"`},
	},
}

// What a call replaces is in the question: each value it clears, by name, before anything
// else, and the old value of each it changes. What stays as it is, is not a change.
func TestTheQuestionSaysWhatIsLost(t *testing.T) {
	t.Parallel()
	for name, c := range replacements {
		t.Run(c.tool+"/"+name, func(t *testing.T) {
			t.Parallel()
			o := says("decline")
			session, desktop := askedSession(t, embedded, o)
			c.setup(t, desktop)
			refusedFor(t, session, desktop.Root(), c.tool, c.args(t, session, desktop), "declined")
			asked := o.questions()[0]
			at := 0
			for _, want := range c.want {
				i := strings.Index(asked[at:], want)
				if i < 0 {
					t.Fatalf("the question does not say %s, or says it out of order:\n%s", want, asked)
				}
				at += i
			}
			for _, not := range c.silent {
				if strings.Contains(asked, not) {
					t.Errorf("the question says %s, which does not change:\n%s", not, asked)
				}
			}
		})
	}
}

// When not every change fits, what is cleared is shown first and the rest is counted.
func TestAShortenedQuestionShowsWhatIsClearedFirst(t *testing.T) {
	t.Parallel()
	o := says("decline")
	session, desktop := askedSession(t, embedded, o)
	labels, next := []string{}, args{}
	for i := range 40 {
		labels = append(labels, fmt.Sprintf(`"zz%02d":"discard"`, i))
		next[fmt.Sprintf("aa%02d", i)] = "discard"
	}
	_, revision, err := desktop.SettingValues()
	must(t, err)
	_, err = desktop.ChangeSettings(store.SettingsChange{Revision: revision, Values: map[string]jsonRaw{
		"search_rules": jsonRaw(`{"ambiguous_age_labels":{` + strings.Join(labels[:12], ",") + `}}`)}})
	must(t, err)
	refusedFor(t, session, desktop.Root(), "update_settings", args{"revision": getSettings(t, session, "").Revision,
		"values": args{"search_rules": args{"ambiguous_age_labels": next}}}, "declined")
	asked := o.questions()[0]
	if n := strings.Count(asked, ": cleared, was "); n != 12 {
		t.Errorf("%d cleared values are shown, want all 12:\n%s", n, asked)
	}
	if strings.Index(asked, "zz11") > strings.Index(asked, "aa00") {
		t.Errorf("what is cleared does not come first:\n%s", asked)
	}
	if !strings.Contains(asked, "22 more changes are not shown here.") {
		t.Errorf("the question does not count what it leaves out:\n%s", asked)
	}
}
