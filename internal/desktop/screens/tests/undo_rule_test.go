package screens_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (r *settings) undo(answer string) string {
	r.t.Helper()
	return r.post("/undo?n="+undoSeq(r.t, answer), nil)
}

// manual is a Source searched by hand.
func manual(name, address string) store.Source {
	return store.Source{Name: name, Type: store.SourceManual, URL: address, Access: "unknown"}
}

// prefer saves some search preferences for a Track, or for every one.
func prefer(track string, change func(now store.SearchPreferenceValues) store.SearchPreferenceValues) func(*store.Store) error {
	return func(s *store.Store) error {
		now, err := s.SearchPreferences(track)
		if err != nil {
			return err
		}
		return s.SaveSearchPreferences(track, now.Revision, change(now.Effective), nil)
	}
}

func salary(track, text string) func(*store.Store) error {
	return prefer(track, func(store.SearchPreferenceValues) store.SearchPreferenceValues {
		return store.SearchPreferenceValues{Salary: &text}
	})
}

func boards(track string, names ...string) func(*store.Store) error {
	return prefer(track, func(store.SearchPreferenceValues) store.SearchPreferenceValues {
		return store.SearchPreferenceValues{Sources: &names}
	})
}

// noCriteria has a Track hold search criteria of its own that say nothing.
func noCriteria(track string) func(*store.Store) error {
	return prefer(track, func(store.SearchPreferenceValues) store.SearchPreferenceValues {
		return store.SearchPreferenceValues{Search: &store.SearchCriteria{}}
	})
}

func words(change func(*store.SearchCriteria)) func(*store.Store) error {
	return prefer("", func(now store.SearchPreferenceValues) store.SearchPreferenceValues {
		change(now.Search)
		return store.SearchPreferenceValues{Search: now.Search}
	})
}

func thresholds(change func(*store.DiscoveryThresholds)) func(*store.Store) error {
	return prefer("", func(now store.SearchPreferenceValues) store.SearchPreferenceValues {
		change(now.Thresholds)
		return store.SearchPreferenceValues{Thresholds: now.Thresholds}
	})
}

func area(remote string, places ...string) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetSearchArea(places, remote) }
}

// remote and place change one part of the Search area, whatever the other then holds.
func remote(policy string) func(*store.Store) error {
	return func(s *store.Store) error {
		ws, err := s.Settings()
		return each(func(*store.Store) error { return err }, area(policy, ws.Places...))(s)
	}
}

func place(name string) func(*store.Store) error {
	return func(s *store.Store) error {
		ws, err := s.Settings()
		return each(func(*store.Store) error { return err }, area(ws.Remote, append(ws.Places, name)...))(s)
	}
}

func addTrack(name string) func(*store.Store) error {
	return func(s *store.Store) error { return s.AddTrack(name) }
}

func gate(key, text string) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetGate(key, text) }
}

func rule(key, text string) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetSearchRule(key, text) }
}

func limit(name string, most int) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetApplicantCap(name, most) }
}

func pause(name string, paused bool) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetTrackPaused(name, paused) }
}

func tracks(names ...string) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetTracks(names) }
}

func rename(name, to string) func(*store.Store) error {
	return func(s *store.Store) error { _, err := s.RenameTrack(name, to); return err }
}

func addSource(src store.Source) func(*store.Store) error {
	return func(s *store.Store) error { return s.AddSource(src) }
}

func editSource(name string, src store.Source) func(*store.Store) error {
	return func(s *store.Store) error { return s.UpdateSource(name, src) }
}

func dropSource(name string) func(*store.Store) error {
	return func(s *store.Store) error { return s.RemoveSource(name) }
}

func turn(name string, on bool) func(*store.Store) error {
	return func(s *store.Store) error { return s.SetSourceEnabled(name, on) }
}

func each(steps ...func(*store.Store) error) func(*store.Store) error {
	return func(s *store.Store) error {
		for _, step := range steps {
			if err := step(s); err != nil {
				return err
			}
		}
		return nil
	}
}

// writes are another writer's changes, by what they do.
type writes map[string]func(*store.Store) error

// undoRows are the Undos of Settings but config.toml's. beside is a change Undo must keep
// while it takes back its own, and over are the changes that must stop it.
var undoRows = map[string]struct {
	first        func(*store.Store) error
	path         string
	form         url.Values
	beside, over writes
	says         string
}{
	"preferred place": {
		first: area(store.RemoteNo, "Sydney", "Perth"), path: "/settings/search/preferred", form: url.Values{"preferred_place": {"Perth"}},
		beside: writes{"remote": remote(store.RemoteAnywhere)},
		over: writes{"another": func(s *store.Store) error { return s.SetPreferredPlace("Sydney") },
			"place removed": area(store.RemoteNo, "Sydney")},
	},
	"place added": {
		first: area(store.RemoteNo, "Sydney"), path: "/settings/preference", form: url.Values{"key": {"places"}, "add": {"Perth"}},
		beside: writes{"remote": remote(store.RemoteAnywhere)},
		over: writes{"made preferred": func(s *store.Store) error { return s.SetPreferredPlace("Perth") },
			"another place": place("Hobart")},
	},
	"remote roles": {
		first: area(store.RemoteNo, "Sydney"), path: "/settings/preference", form: url.Values{"key": {"remote"}, "value": {store.RemoteInCountry}},
		beside: writes{"places": place("Perth")},
		over:   writes{"another": remote(store.RemoteAnywhere)},
	},
	"resume length": {
		path: "/settings/gate", form: url.Values{"key": {"resume-length"}, store.GateResumePages: {"5"}},
		beside: writes{"another gate": gate(store.GateLetterCap, "900")}, over: writes{"another": gate(store.GateResumePages, "4")},
	},
	"letter length": {
		first: func(s *store.Store) error {
			return s.SetGates(map[string]string{store.GateLetterMin: "200", store.GateLetterCap: "300"})
		},
		path: "/settings/gate", form: url.Values{"key": {"letter-length"}, store.GateLetterMin: {"200"}, store.GateLetterCap: {"600"}},
		beside: writes{"other end": gate(store.GateLetterMin, "250")}, over: writes{"other end past the old value": gate(store.GateLetterMin, "450")},
	},
	"search rule": {
		path: "/settings/rule", form: url.Values{"key": {"rule-max_posting_age_days"}, "value": {"11"}},
		beside: writes{"another rule": rule(store.RuleMaxContract, "7")}, over: writes{"another": rule(store.RuleMaxPostingAge, "20")},
	},
	"visa": {
		first: func(s *store.Store) error { return s.SetVisa(store.VisaNeedsSponsorship, "") },
		path:  "/settings/rule", form: url.Values{"key": {"visa-needs_sponsorship"}, "value": {"false"}},
		beside: writes{"contract": func(s *store.Store) error { return s.SetVisa(store.VisaMaxContract, "6") }},
		over:   writes{"another": func(s *store.Store) error { return s.SetVisa(store.VisaNeedsSponsorship, "true") }},
	},
	"unclear age": {
		path: "/settings/age", form: url.Values{"label": {"2mo ago"}, "value": {store.LabelKeep}},
		beside: writes{"another age": func(s *store.Store) error { return s.SetAgeLabel("3mo ago", store.LabelKeep) }},
		over:   writes{"another": func(s *store.Store) error { return s.SetAgeLabel("2mo ago", store.LabelDiscard) }},
	},
	"applicant limit": {
		path: "/settings/source/limit", form: url.Values{"name": {"linkedin"}, "value": {"50"}},
		beside: writes{"another board": limit("greenhouse", 9)}, over: writes{"another": limit("linkedin", 70)},
	},
	"board turned off": {
		path: "/settings/source/toggle", form: url.Values{"name": {"linkedin"}, "value": {"off"}},
		beside: writes{"its address": func(s *store.Store) error {
			ws, err := s.Settings()
			i := slices.IndexFunc(ws.SourceList, func(src store.Source) bool { return src.Name == "linkedin" })
			src := ws.SourceList[i]
			src.URL = "https://example.test/theirs"
			return each(func(*store.Store) error { return err }, editSource("linkedin", src))(s)
		}},
		over: writes{"replaced": each(dropSource("linkedin"), addSource(manual("linkedin", "")), turn("linkedin", false)),
			"renamed": editSource("linkedin", manual("linkedin-au", ""))},
		says: "Check it on the Job boards page",
	},
	"board address": {
		first: addSource(manual("Jora", "https://example.test/old")), path: "/settings/source/save",
		form:   url.Values{"old": {"Jora"}, "name": {"Jora"}, "type": {"manual"}, "url": {"https://example.test/new"}, "access": {"unknown"}},
		beside: writes{"turned off": turn("Jora", false)},
		over: writes{"another": editSource("Jora", manual("Jora", "https://example.test/theirs")),
			"replaced": each(dropSource("Jora"), addSource(manual("Jora", "https://example.test/new")))},
		says: "Check it on the Job boards page",
	},
	"board renamed": {
		path: "/settings/source/save", form: url.Values{"old": {"linkedin"}, "name": {"linkedin-au"}, "type": {"browser"}, "access": {"works"}},
		beside: writes{"another board": addSource(manual("theirs", ""))},
		over: writes{"turned off": turn("linkedin-au", false), "old name taken": addSource(manual("LinkedIn", "")),
			"limited": limit("linkedin-au", 5)},
		says: "Check it on the Job boards page",
	},
	"board added": {
		path: "/settings/source/save", form: url.Values{"old": {""}, "name": {"Jora"}, "type": {"manual"}, "access": {"unknown"}},
		beside: writes{"another board": addSource(manual("theirs", ""))},
		over: writes{"edited": editSource("Jora", manual("Jora", "https://example.test")), "limited": limit("Jora", 5),
			"searched": boards("SWE", "Jora"), "replaced": each(dropSource("Jora"), addSource(manual("Jora", "")))},
		says: "Check it on the Job boards page",
	},
	"board removed": {
		path: "/settings/source/remove", form: url.Values{"name": {"linkedin"}},
		beside: writes{"another board": addSource(manual("theirs", ""))},
		over: writes{"added again": addSource(manual("LinkedIn", "")),
			"added and removed": each(addSource(manual("linkedin", "")), dropSource("linkedin"))},
		says: "Check it on the Job boards page",
	},
	"board removed, its name in another case": {
		first: addSource(manual("ΟΔΟΣ", "")), path: "/settings/source/remove", form: url.Values{"name": {"ΟΔΟΣ"}},
		over: writes{"added again": addSource(manual("οδος", ""))}, says: "Check it on the Job boards page",
	},
	"board added back to its limit": {
		first: each(limit("linkedin", 50), dropSource("linkedin")), path: "/settings/source/save",
		form:   url.Values{"old": {""}, "name": {"linkedin"}, "type": {"manual"}, "access": {"unknown"}},
		beside: writes{"another board": addSource(manual("theirs", ""))},
		over:   writes{"limited": limit("linkedin", 9)},
		says:   "an applicant limit for linkedin, which would not be on your list",
	},
	"board added back to a search": {
		first: each(addSource(manual("Jora", "")), boards("SWE", "Jora", "linkedin"), dropSource("Jora")), path: "/settings/source/save",
		form:   url.Values{"old": {""}, "name": {"Jora"}, "type": {"manual"}, "access": {"unknown"}},
		beside: writes{"salary": salary("SWE", "AUD 90,000")},
		over:   writes{"searched": boards("SWE", "Jora")},
		says:   "the Track SWE searching Jora, which would not be on your list",
	},
	"Track added": {
		path: "/settings/track/add", form: url.Values{"name": {"Data"}},
		beside: writes{"another Track": addTrack("Theirs"), "order": func(s *store.Store) error {
			names, err := s.Tracks()
			slices.Reverse(names)
			return each(func(*store.Store) error { return err }, tracks(names...))(s)
		}},
		over: writes{"paused": pause("Data", true), "an Application": func(s *store.Store) error {
			_, err := s.Create(store.CreateFields{Title: "Analyst", Company: "Birch", Track: "Data"}, time.Now())
			return err
		}, "salary": salary("Data", "AUD 90,000"),
			"written for": func(s *store.Store) error {
				return s.SaveTrackPositioning("Data", store.TrackPositioning{Emphasis: "Reporting"})
			},
			"renamed": rename("Data", "Analytics"), "renamed and added": each(rename("Data", "Analytics"), tracks("SWE", "Platform", "Analytics", "Data")),
			"replaced": each(tracks("SWE", "Platform"), tracks("SWE", "Platform", "Data"))},
		says: "Check it on the Tracks page",
	},
	"Track removed": {
		first: each(tracks("SWE", "Data", "Platform"), pause("Data", true), salary("Data", "AUD 90,000"), func(s *store.Store) error {
			_, err := s.DiscoverySkip(store.SkippedAd{Track: "Data", URL: "https://example.test/jobs/1", Company: "Example", Title: "Analyst", Reason: "Too junior"}, "")
			return err
		}, func(s *store.Store) error {
			return s.SaveTrackPositioning("Data", store.TrackPositioning{Emphasis: "Reporting"})
		}),
		path: "/settings/track/remove", form: url.Values{"name": {"Data"}},
		beside: writes{"another Track": addTrack("Theirs")},
		over:   writes{"added again": each(addTrack("data"), salary("data", "AUD 1"))},
		says:   "is on your list again",
	},
	"Track removed that searched a removed board": {
		first: each(tracks("SWE", "Data", "Platform"), addSource(manual("Jora", "")), boards("Data", "Jora"), dropSource("Jora")),
		path:  "/settings/track/remove", form: url.Values{"name": {"Data"}},
		beside: writes{"another Track": addTrack("Theirs")},
	},
	"Track removed before its board": {
		first: each(tracks("SWE", "Data", "Platform"), addSource(manual("Jora", "")), boards("Data", "Jora")),
		path:  "/settings/track/remove", form: url.Values{"name": {"Data"}},
		over: writes{"board removed": dropSource("Jora")}, says: "the Track Data searching Jora, which would not be on your list",
	},
	"Track moved": {
		first: tracks("SWE", "Platform", "Data"), path: "/settings/track/move", form: url.Values{"name": {"Data"}},
		beside: writes{"paused": pause("Data", true)},
		over: writes{"another Track": addTrack("Theirs"),
			"replaced": each(tracks("SWE", "Platform"), tracks("SWE", "Data", "Platform"))},
		says: "Use Move up",
	},
	"Track paused": {
		first: tracks("SWE", "Platform", "Data"), path: "/settings/track/state", form: url.Values{"name": {"Data"}, "paused": {"true"}},
		beside: writes{"renamed": rename("Data", "Analytics"), "salary": salary("Data", "AUD 90,000")},
		over: writes{"resumed": pause("Data", false),
			"replaced": each(tracks("SWE", "Platform"), tracks("SWE", "Platform", "Data"), pause("Data", true))},
		says: "Pause or resume it on the Tracks page",
	},
	"salary": {
		path: "/settings/preference", form: url.Values{"key": {"salary"}, "value": {"AUD 100,000"}},
		beside: writes{"a Track's": salary("SWE", "AUD 90,000")}, over: writes{"another": salary("", "AUD 200,000")},
	},
	"must have": {
		path: "/settings/preference", form: url.Values{"key": {"required"}, "value": {"Remote"}},
		beside: writes{"avoid": words(func(v *store.SearchCriteria) { v.Avoid = "Travel" })},
		over:   writes{"another": words(func(v *store.SearchCriteria) { v.Required = "Visa" })},
	},
	"lowest Interest": {
		path: "/settings/preference", form: url.Values{"key": {"interest"}, "value": {"High"}},
		beside: writes{"Fit": thresholds(func(v *store.DiscoveryThresholds) { v.MinimumFit = store.RatingLow })},
		over:   writes{"another": thresholds(func(v *store.DiscoveryThresholds) { v.MinimumInterest = store.RatingLow })},
	},
	"boards to search": {
		first: boards("", "linkedin", "greenhouse"),
		path:  "/settings/preference", form: url.Values{"key": {"sources"}, "remove": {"greenhouse"}},
		beside: writes{"salary": salary("", "AUD 90,000")},
		over:   writes{"another": boards("", "greenhouse"), "board removed": dropSource("greenhouse")},
	},
	"a Track's own salary": {
		first: tracks("SWE", "Platform", "Data"), path: "/settings/preference", form: url.Values{"track": {"Data"}, "key": {"salary"}, "value": {"AUD 80,000"}},
		beside: writes{"paused": pause("Data", true), "every Track's": salary("", "AUD 90,000")},
		over: writes{"another": salary("Data", "AUD 1"),
			"replaced": each(tracks("SWE", "Platform"), tracks("SWE", "Platform", "Data"), salary("Data", "AUD 80,000"))},
	},
	"a Track made different": {
		path: "/settings/track/override", form: url.Values{"track": {"SWE"}, "category": {"search"}, "mode": {"different"}},
		beside: writes{"every Track's": words(func(v *store.SearchCriteria) { v.Avoid = "Travel" })},
		over: writes{"its own": prefer("SWE", func(store.SearchPreferenceValues) store.SearchPreferenceValues {
			return store.SearchPreferenceValues{Search: &store.SearchCriteria{Avoid: "Travel"}}
		})},
	},
	"a Track made the same": {
		first: salary("SWE", "AUD 80,000"),
		path:  "/settings/track/override", form: url.Values{"track": {"SWE"}, "category": {"salary"}, "mode": {"same"}},
		beside: writes{"every Track's": salary("", "AUD 90,000")}, over: writes{"its own": salary("SWE", "AUD 1")},
	},
	"a Track made the same from nothing": {
		first: noCriteria("SWE"),
		path:  "/settings/track/override", form: url.Values{"track": {"SWE"}, "category": {"search"}, "mode": {"same"}},
		beside: writes{"every Track's": words(func(v *store.SearchCriteria) { v.Avoid = "Travel" })},
	},
	"a Track's first criteria": {
		first: noCriteria("SWE"),
		path:  "/settings/preference", form: url.Values{"track": {"SWE"}, "key": {"required"}, "value": {"Remote"}},
		beside: writes{"every Track's": words(func(v *store.SearchCriteria) { v.Avoid = "Travel" })},
		over: writes{"made the same": func(s *store.Store) error {
			now, err := s.SearchPreferences("SWE")
			if err != nil {
				return err
			}
			return s.SaveSearchPreferences("SWE", now.Revision, store.SearchPreferenceValues{}, []string{store.PreferenceSearch})
		}},
	},
}

const (
	otherWriterEnv = "ROLECALL_TEST_WRITER"
	otherWriterDir = "ROLECALL_TEST_WRITER_DIR"
)

// otherProcess makes one of undoRows' writes, named "row/beside/what", and exits.
func otherProcess(name string) {
	parts := strings.Split(name, "/")
	row := undoRows[parts[0]]
	s, err := store.OpenWorkspace(os.Getenv(otherWriterDir))
	if err == nil {
		err = map[string]writes{"beside": row.beside, "over": row.over}[parts[1]][parts[2]](s)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// allSettings is what every setting of the Workspace now says.
func allSettings(t *testing.T, s *store.Store) string {
	t.Helper()
	ws, err := s.Settings()
	must(t, err)
	must(t, ws.Err)
	ws.Path = ""
	paused, err := s.PausedTracks()
	must(t, err)
	all := []any{ws, paused}
	for _, track := range append([]string{""}, ws.Tracks...) {
		prefs, err := s.SearchPreferences(track)
		must(t, err)
		prefs.Revision = ""
		all = append(all, prefs)
		if track != "" {
			p, err := s.TrackPositioning(track)
			must(t, err)
			p.Revision = 0
			reason, err := s.DiscoverySkip(store.SkippedAd{Track: track, URL: "https://example.test/jobs/1", Company: "Example", Title: "Analyst", Reason: ""}, "")
			must(t, err)
			all = append(all, p, reason)
		}
	}
	text, err := json.MarshalIndent(all, "", " ")
	must(t, err)
	return string(text)
}

// alone is a Workspace that only another writer has changed.
func alone(t *testing.T, changes ...func(*store.Store) error) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	must(t, testenv.PrepareSQLiteFixture(root, fixture))
	s := another(t, root)
	must(t, each(changes...)(s))
	return allSettings(t, s)
}

// wantSettings compares two results of allSettings, showing the lines around a difference.
func wantSettings(t *testing.T, got, want string) {
	t.Helper()
	a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			t.Fatalf("after Undo:\n%s\nwant:\n%s", strings.Join(a[max(0, i-4):min(len(a), i+6)], "\n"), strings.Join(b[max(0, i-4):min(len(b), i+6)], "\n"))
		}
	}
	if len(a) != len(b) {
		t.Fatalf("after Undo there are %d lines of settings, want %d", len(a), len(b))
	}
}

// Every change is made by a second Store in this process, and the first of each kind by
// another process too.
func TestEveryUndoFollowsTheRule(t *testing.T) {
	for name, row := range undoRows {
		first := row.first
		if first == nil {
			first = each()
		}
		for kind, changes := range map[string]writes{"beside": row.beside, "over": row.over} {
			for i, what := range slices.Sorted(maps.Keys(changes)) {
				id := strings.Join([]string{name, kind, what}, "/")
				check := func(t *testing.T, change func(root string)) {
					t.Parallel()
					s := settingsStart(t)
					other := another(t, s.root)
					must(t, first(other))
					out := s.post(row.path, row.form)
					change(s.root)
					if kind == "over" {
						want := allSettings(t, other)
						says(t, s.undo(out), "nothing was", row.says)
						wantSettings(t, allSettings(t, other), want)
						return
					}
					says(t, s.undo(out), "Undone ·")
					wantSettings(t, allSettings(t, other), alone(t, first, changes[what]))
				}
				t.Run(id, func(t *testing.T) {
					check(t, func(root string) { must(t, changes[what](another(t, root))) })
				})
				if i == 0 {
					t.Run(id+" from another process", func(t *testing.T) {
						check(t, func(root string) {
							cmd := exec.Command(os.Args[0])
							cmd.Env = append(os.Environ(), otherWriterEnv+"="+id, otherWriterDir+"="+root)
							if said, err := cmd.CombinedOutput(); err != nil {
								t.Fatalf("the other process: %v\n%s", err, said)
							}
						})
					})
				}
			}
		}
	}
}

// The other writer is `rolecall mcp`, as an AI client runs it.
func TestUndoTrackAddAfterAnMCPRename(t *testing.T) {
	bin := build(t)
	s := startMachineSettings(t)
	other := another(t, s.root)
	out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
	must(t, other.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailAllow}))
	cmd := exec.Command(bin, "mcp", "--dir", s.root)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &sdk.CommandTransport{Command: cmd}, nil)
	must(t, err)
	defer func() { _ = session.Close() }()
	for _, call := range []*sdk.CallToolParams{
		{Name: "rename_track", Arguments: map[string]any{"name": "Data", "new_name": "Analytics"}},
		{Name: "create_track", Arguments: map[string]any{"name": "Data"}},
	} {
		res, err := session.CallTool(t.Context(), call)
		must(t, err)
		if res.IsError {
			t.Fatalf("%s: %v", call.Name, res.Content[0].(*sdk.TextContent).Text)
		}
	}
	want := allSettings(t, other)
	says(t, s.undo(out), "Check it on the Tracks page")
	wantSettings(t, allSettings(t, other), want)
}

// The form cannot save criteria that are a JSON null, but a Track that holds them holds its own.
func TestUndoOfTheSamePutsBackNullCriteria(t *testing.T) {
	for name, beside := range map[string]func(*store.Store) error{
		"alone": each(), "beside every Track's": words(func(v *store.SearchCriteria) { v.Avoid = "Travel" }), "beside its own": salary("SWE", "AUD 1"),
	} {
		t.Run(name, func(t *testing.T) {
			s := settingsStart(t)
			other := another(t, s.root)
			must(t, noCriteria("SWE")(other))
			db, err := sql.Open("sqlite", filepath.Join(s.root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
			must(t, err)
			defer func() { _ = db.Close() }()
			_, err = db.Exec("UPDATE search_preferences SET value='null' WHERE category='search' AND track_id IS NOT NULL")
			must(t, err)
			out := s.post("/settings/track/override", url.Values{"track": {"SWE"}, "category": {"search"}, "mode": {"same"}})
			must(t, beside(other))
			says(t, s.undo(out), "Undone ·")
			var value sql.NullString
			must(t, db.QueryRow("SELECT value FROM search_preferences WHERE category='search' AND track_id IS NOT NULL").Scan(&value))
			if value.String != "null" {
				t.Errorf("SWE's criteria = %+v, want the null it held", value)
			}
		})
	}
}

// A change to what already holds would have an Undo that only takes back another's change.
func TestSettingsUnchangedOffersNoUndo(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, each(pause("SWE", true), gate(store.GateResumePages, "3"), rule(store.RuleMaxPostingAge, "20"))(other))
	for path, form := range map[string]url.Values{
		"/settings/track/state":   {"name": {"SWE"}, "paused": {"true"}},
		"/settings/source/toggle": {"name": {"linkedin"}, "value": {"on"}},
		"/settings/gate":          {"key": {"resume-length"}, store.GateResumePages: {"3"}},
		"/settings/rule":          {"key": {"rule-max_posting_age_days"}, "value": {"20"}},
		"/settings/config":        {"key": {"follow_up_days"}, "value": {"14"}},
	} {
		if answer := s.post(path, form); strings.Contains(answer, "/undo?n=") {
			t.Errorf("%s changed nothing and offers Undo:\n%s", path, answer)
		}
	}
}
