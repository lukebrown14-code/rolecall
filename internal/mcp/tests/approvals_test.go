package mcp_test

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The two ways a client is asked: in the result of the call, and while the call waits.
var protocols = map[string]string{"asked in the result": "2026-07-28", "asked within the call": "2025-11-25"}

// owner is the Owner at an AI client: it answers each question, and keeps what it was asked.
type owner struct {
	mu     sync.Mutex
	asked  []string
	answer func(ctx context.Context, message string) (*sdk.ElicitResult, error)
}

func (o *owner) elicit(ctx context.Context, req *sdk.ElicitRequest) (*sdk.ElicitResult, error) {
	o.mu.Lock()
	o.asked = append(o.asked, req.Params.Message)
	o.mu.Unlock()
	return o.answer(ctx, req.Params.Message)
}

func (o *owner) questions() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string{}, o.asked...)
}

func says(action string) *owner {
	return &owner{answer: func(context.Context, string) (*sdk.ElicitResult, error) {
		return &sdk.ElicitResult{Action: action}, nil
	}}
}

// during is an Owner who approves, after something happened while they decided.
func during(happens func()) *owner {
	return &owner{answer: func(context.Context, string) (*sdk.ElicitResult, error) {
		happens()
		return &sdk.ElicitResult{Action: "accept"}, nil
	}}
}

// connectAs is connect for a client that speaks protocol.
func connectAs(t *testing.T, tools []mcp.Tool, protocol string, options *sdk.ClientOptions) *sdk.ClientSession {
	t.Helper()
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server, err := mcp.NewServer("1.2.3", tools).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, options).
		Connect(t.Context(), clientSide, &sdk.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// askedWorkspace is a copy of the fixture Workspace with every Guardrail at Ask each time, the
// tools that serve it, and a Store the Desktop app would hold.
func askedWorkspace(t *testing.T) ([]mcp.Tool, *store.Store) {
	t.Helper()
	s := fixtureStore(t)
	desktop, err := store.OpenWorkspace(s.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = desktop.Close() })
	setModes(t, desktop, store.GuardrailAsk, store.Guardrails...)
	return append(mcp.Tools(s, defaultDays), mcp.BuildTools(s, pluginDir(t))...), desktop
}

func askedSession(t *testing.T, protocol string, o *owner) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	tools, desktop := askedWorkspace(t)
	return connectAs(t, tools, protocol, &sdk.ClientOptions{ElicitationHandler: o.elicit}), desktop
}

// refusedFor checks that a call is refused for reason, and left the Workspace as it was.
func refusedFor(t *testing.T, session *sdk.ClientSession, root, tool string, in args, reason string) string {
	t.Helper()
	before := contents(t, root)
	got := failureOf(t, callTool(t, session, tool, in))
	if got.Code != mcp.Refused || !strings.HasPrefix(got.Message, reason+": ") {
		t.Errorf("%s = %+v, want refused as %s", tool, got, reason)
	}
	if !maps.Equal(before, contents(t, root)) {
		t.Errorf("%s changed the Workspace", tool)
	}
	return got.Message
}

// lastRecord is the newest line a tool call left in the activity log, which holds no value a
// client proposed.
func lastRecord(t *testing.T, root string) map[string]string {
	t.Helper()
	if strings.Contains(read(t, filepath.Join(root, activityFile)), unlogged) {
		t.Error("the activity log holds a proposed value")
	}
	records := activity(t, root)
	if last := records[len(records)-1]; last["event"] == "mcp_tool" {
		return last
	}
	return map[string]string{}
}

func TestAnApprovedChangeIsMade(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		for _, call := range guardedCalls {
			t.Run(how+"/"+call.guardrail.Name(), func(t *testing.T) {
				t.Parallel()
				o := says("accept")
				session, desktop := askedSession(t, protocol, o)
				before := contents(t, desktop.Root())
				if result := callTool(t, session, call.tool, call.args(t, session)); result.IsError {
					t.Fatalf("%s: %s", call.tool, errorText(t, result))
				}
				if maps.Equal(before, contents(t, desktop.Root())) {
					t.Error("an approved change was not made")
				}
				asked := o.questions()
				if len(asked) != 1 || !strings.Contains(asked[0], "guardrail "+call.guardrail.Name()+" ") {
					t.Errorf("asked %q, want one question that names %s", asked, call.guardrail.Name())
				}
				if call.guardrail != store.GuardrailDocuments && !strings.Contains(asked[0], `"`+unlogged+`"`) &&
					!strings.Contains(asked[0], unlogged+`"`) {
					t.Errorf("asked %q, want the new value in quotes", asked[0])
				}
				if r := lastRecord(t, desktop.Root()); r["source"] != call.tool || r["outcome"] != "ok" {
					t.Errorf("record = %v, want %s ok", r, call.tool)
				}
				if n := len(activityOf(t, desktop.Root(), call.tool)); n != 1 {
					t.Errorf("%d records of one call, want 1: asking is not a write", n)
				}
			})
		}
	}
}

func activityOf(t *testing.T, root, tool string) (records []map[string]string) {
	t.Helper()
	for _, r := range activity(t, root) {
		if r["source"] == tool {
			records = append(records, r)
		}
	}
	return records
}

func TestOnlyAnApprovalWrites(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		for _, action := range []string{"decline", "cancel"} {
			t.Run(how+"/"+action, func(t *testing.T) {
				t.Parallel()
				session, desktop := askedSession(t, protocol, says(action))
				for _, call := range guardedCalls {
					message := refusedFor(t, session, desktop.Root(), call.tool, call.args(t, session), "declined")
					if !strings.Contains(message, "“"+call.guardrail.Name()+"”") || !strings.Contains(message, "Do not retry") {
						t.Errorf("%s: %q does not name the Guardrail and say not to retry", call.tool, message)
					}
					if r := lastRecord(t, desktop.Root()); r["outcome"] != "declined" || r["guardrail"] != call.guardrail.Name() || r["source"] != call.tool {
						t.Errorf("record = %v, want %s declined under %s", r, call.tool, call.guardrail.Name())
					}
				}
			})
		}
	}
}

// Declining a second time must not have been an approval of the first, and each call asks.
func TestEachCallAsksAgain(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			answers := []string{"accept", "decline", "accept"}
			o := &owner{}
			o.answer = func(context.Context, string) (*sdk.ElicitResult, error) {
				return &sdk.ElicitResult{Action: answers[len(o.questions())-1]}, nil
			}
			session, desktop := askedSession(t, protocol, o)
			event := args{"id": guardedApp, "event": args{"kind": "interview", "title": "First round"}}
			callOK(t, session, "save_application_event", event)
			refusedFor(t, session, desktop.Root(), "save_application_event", event, "declined")
			callOK(t, session, "save_application_event", event)
			if n := len(o.questions()); n != 3 {
				t.Errorf("asked %d times for three calls", n)
			}
		})
	}
}

func TestAClientThatCannotAskIsRefused(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		for name, options := range map[string]*sdk.ClientOptions{
			"no elicitation": nil,
			"web pages only": {Capabilities: &sdk.ClientCapabilities{Elicitation: &sdk.ElicitationCapabilities{URL: &sdk.URLElicitationCapabilities{}}},
				ElicitationHandler: func(context.Context, *sdk.ElicitRequest) (*sdk.ElicitResult, error) {
					return nil, errors.New("asked a client that cannot show a form")
				}},
		} {
			t.Run(how+"/"+name, func(t *testing.T) {
				t.Parallel()
				tools, desktop := askedWorkspace(t)
				session := connectAs(t, tools, protocol, options)
				for _, call := range guardedCalls {
					message := refusedFor(t, session, desktop.Root(), call.tool, call.args(t, session), "cannot_ask")
					if !strings.Contains(message, "can't show the prompt") || !strings.Contains(message, "Settings → AI guardrails") {
						t.Errorf("%s: %q does not say why and where to change it", call.tool, message)
					}
					if r := lastRecord(t, desktop.Root()); r["outcome"] != "cannot_ask" || r["guardrail"] != call.guardrail.Name() {
						t.Errorf("record = %v, want cannot_ask under %s", r, call.guardrail.Name())
					}
				}
			})
		}
	}
}

// A Workspace whose Owner set no mode asks, a new one and one from before Guardrails.
func TestAGuardrailNobodySetAsks(t *testing.T) {
	t.Parallel()
	s, err := store.OpenWorkspace(testenv.SQLiteFixture(t, fixtures))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	o := says("decline")
	session := connectAs(t, append(mcp.Tools(s, defaultDays), mcp.BuildTools(s, pluginDir(t))...), protocols["asked in the result"], &sdk.ClientOptions{ElicitationHandler: o.elicit})
	for _, call := range guardedCalls {
		refusedFor(t, session, s.Root(), call.tool, call.args(t, session), "declined")
	}
	if n := len(o.questions()); n != len(guardedCalls) {
		t.Errorf("asked %d times, want %d", n, len(guardedCalls))
	}
}

// Nothing is locked while the Owner decides, and a save of something else is no reason to
// refuse what they then approve.
func TestAnotherWriterSavesWhileTheOwnerDecides(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			var desktop *store.Store
			var session *sdk.ClientSession
			var once sync.Once
			o := during(func() {
				once.Do(func() {
					if err := desktop.AddTrack("Elsewhere"); err != nil {
						t.Errorf("Desktop could not save: %v", err)
					}
					if err := desktop.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailAllow}); err != nil {
						t.Errorf("Desktop could not save a mode: %v", err)
					}
					// The writer's turn is free too: another call of this server's writes.
					if result := tryTool(t, session, "capture_lead", newLead(nil)); result.IsError {
						t.Errorf("capture_lead: %s", errorText(t, result))
					}
				})
			})
			session, desktop = askedSession(t, protocol, o)
			callOK(t, session, "update_application", args{"id": guardedApp, "fields": args{"title": "Approved"}})
			if got := getApp(t, session, guardedApp); got.Meta["title"] != "Approved" {
				t.Errorf("title = %v", got.Meta["title"])
			}
		})
	}
}

// changedMeanwhile are calls that take no revision, or leave it out, each with what another
// writer does to the same item while the Owner decides.
var changedMeanwhile = map[string]struct {
	tool    string
	args    args
	happens func(*store.Store) error
}{
	"an Application's record": {"update_application", args{"id": guardedApp, "fields": args{"title": unlogged}}, retitle},
	"an Application's file": {"move_application", args{"id": guardedApp, "status": "Shortlisted"}, func(s *store.Store) error {
		return s.WriteDocument(filepath.Join(s.Root(), "jobs", guardedApp), "resume.md", []byte("# Another Resume\n"))
	}},
	"an Application's Status": {"move_application", args{"id": guardedApp, "status": "Shortlisted"}, func(s *store.Store) error {
		_, err := s.EditApplication(filepath.Join(s.Root(), "jobs", guardedApp), store.ApplicationEdit{Interest: ptr(store.Rating("High"))}, "test")
		return err
	}},
	"an Application's events": {"save_application_event", args{"id": guardedApp, "event": args{"kind": "other", "title": unlogged}}, func(s *store.Store) error {
		_, err := s.SaveApplicationEvent(guardedApp, 0, 0, store.EventDetails{Kind: "interview", Title: "First round"})
		return err
	}},
	"a Track": {"rename_track", args{"name": "SWE", "new_name": unlogged}, func(s *store.Store) error { return s.SetTrackPaused("SWE", true) }},
	"a Track's role families": {"set_track_paused", args{"name": "SWE", "paused": true}, func(s *store.Store) error {
		return s.SaveTrackPositioning("SWE", store.TrackPositioning{Tone: "Plain"})
	}},
}

func ptr[T any](v T) *T { return &v }

func retitle(s *store.Store) error {
	_, err := s.EditApplication(filepath.Join(s.Root(), "jobs", guardedApp), store.ApplicationEdit{Fields: map[string]string{"title": "Changed elsewhere"}}, "test")
	return err
}

func TestAnItemThatChangedWhileTheOwnerDecidedIsRefused(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		for name, c := range changedMeanwhile {
			t.Run(how+"/"+name, func(t *testing.T) {
				t.Parallel()
				var desktop *store.Store
				var after map[string]string
				o := during(func() {
					if err := c.happens(desktop); err != nil {
						t.Error(err)
					}
					after = contents(t, desktop.Root())
				})
				session, s := askedSession(t, protocol, o)
				desktop = s
				got := failureOf(t, callTool(t, session, c.tool, c.args))
				if got.Code != mcp.Refused || !strings.HasPrefix(got.Message, "changed: ") {
					t.Errorf("%s = %+v, want refused as changed", c.tool, got)
				}
				if !maps.Equal(after, contents(t, s.Root())) {
					t.Errorf("%s changed the Workspace", c.tool)
				}
				if r := lastRecord(t, s.Root()); r["outcome"] != "changed" || r["guardrail"] == "" {
					t.Errorf("record = %v, want changed", r)
				}
			})
		}
	}
}

// apply_rules names several Applications, and an approval is of all of them as they were.
func TestARuleIsAppliedOnlyToWhatTheOwnerSaw(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			var happens func()
			o := during(func() { happens() })
			session, desktop := askedSession(t, protocol, o)
			rows := decode[struct {
				Rows []struct {
					ID string `json:"id"`
				} `json:"would_dismiss"`
			}](t, callTool(t, session, "check_rules", args{})).Rows
			if len(rows) == 0 {
				t.Fatal("no rule rules anything out")
			}
			ids := args{"ids": []string{rows[0].ID}}
			happens = func() {
				folder := filepath.Join(desktop.Root(), "jobs", rows[0].ID)
				if _, err := desktop.EditApplication(folder, store.ApplicationEdit{Fields: map[string]string{"title": "Changed elsewhere"}}, "test"); err != nil {
					t.Error(err)
				}
			}
			if got := failureOf(t, callTool(t, session, "apply_rules", ids)); !strings.HasPrefix(got.Message, "changed: ") {
				t.Errorf("apply_rules = %+v, want refused as changed", got)
			}
			happens = func() {}
			callOK(t, session, "apply_rules", ids)
			if asked := o.questions(); len(asked) != 2 || !strings.Contains(asked[1], `"`+rows[0].ID+`"`) {
				t.Errorf("asked %q, want the Application named", asked)
			}
		})
	}
}

func TestAGuardrailSetToBlockWhileTheOwnerDecidesBlocks(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			var desktop *store.Store
			o := during(func() {
				if err := desktop.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailBlock}); err != nil {
					t.Error(err)
				}
			})
			session, s := askedSession(t, protocol, o)
			desktop = s
			if got := failureOf(t, callTool(t, session, "create_track", args{"name": "Late"})); !strings.HasPrefix(got.Message, "blocked: ") {
				t.Errorf("create_track = %+v, want blocked", got)
			}
			if tracks, err := s.Tracks(); err != nil || strings.Contains(strings.Join(tracks, ","), "Late") {
				t.Errorf("tracks = %v, %v", tracks, err)
			}
		})
	}
}

// What a tool checks before it writes, it checks before the Owner is asked.
func TestAnInvalidChangeIsRefusedBeforeAsking(t *testing.T) {
	t.Parallel()
	o := says("accept")
	session, desktop := askedSession(t, protocols["asked in the result"], o)
	before := contents(t, desktop.Root())
	for name, c := range map[string]struct {
		tool string
		args args
	}{
		"an Application not there":    {"update_application", args{"id": "SWE/none", "fields": args{"title": "x"}}},
		"a key no tool writes":        {"update_application", args{"id": guardedApp, "fields": args{"status": "Offer"}}},
		"a stale Application":         {"edit_application", args{"id": guardedApp, "expected_revision": "old", "fields": args{"title": "x"}}},
		"no such Status":              {"move_application", args{"id": guardedApp, "status": "Hired"}},
		"Documents not Ready":         {"move_application", args{"id": guardedApp, "status": "Applied"}},
		"an event with no title":      {"save_application_event", args{"id": guardedApp, "event": args{"kind": "interview", "title": ""}}},
		"an event not there":          {"save_application_event", args{"id": guardedApp, "event_id": 99, "revision": 1, "event": args{"kind": "interview", "title": "x"}}},
		"stale notes":                 {"edit_notes", args{"id": guardedApp, "text": "x", "expected_revision": "old"}},
		"a stale Profile file":        {"replace_profile_file", args{"file": "projects.md", "text": "x", "revision": "old"}},
		"a fact not there":            {"retire_evidence", args{"version": 999}},
		"a fact with no source":       {"capture_evidence", args{"text": "x", "source": "", "basis": "explicit"}},
		"a stale answer":              {"set_form_answer", args{"key": "work_rights.notice", "value": "x", "revision": "old"}},
		"a consent not confirmed":     {"set_form_answer", args{"key": "consents.marketing_opt_ins", "value": "no", "revision": readAnswers(t, session).Revision}},
		"a stale setting":             {"update_settings", args{"revision": "old", "values": args{"letterWordCap": 321}}},
		"a setting's bad value":       {"update_settings", args{"revision": getSettings(t, session, "").Revision, "values": args{"letterWordCap": "many"}}},
		"a Track that is there":       {"rename_track", args{"name": "SWE", "new_name": "platform"}},
		"a Track not there":           {"set_track_paused", args{"name": "None", "paused": true}},
		"a Track with Applications":   {"delete_track", args{"name": "SWE", "revision": "x", "confirmed": true}},
		"an order that misses Tracks": {"reorder_tracks", args{"names": []string{"SWE"}}},
		"a file of no known type":     {"attach_general_cv_file", args{"version": "", "name": "cv.exe", "content_base64": "eA=="}},
		"a deleted item not there":    {"restore_deleted_item", args{"deleted_item": 999}},
		"a role family not there":     {"delete_target_role", args{"id": "none", "revision": "x"}},
	} {
		if result := callTool(t, session, c.tool, c.args); !result.IsError {
			t.Errorf("%s: %s went ahead", name, c.tool)
		}
	}
	if asked := o.questions(); len(asked) != 0 {
		t.Errorf("the Owner was asked about %q", asked)
	}
	if !maps.Equal(before, contents(t, desktop.Root())) {
		t.Error("an invalid change wrote something")
	}
}

// A change that changes nothing needs no approval.
func TestNothingToChangeAsksNothing(t *testing.T) {
	t.Parallel()
	o := says("decline")
	session, _ := askedSession(t, protocols["asked in the result"], o)
	callOK(t, session, "update_application", args{"id": guardedApp, "fields": args{"title": getApp(t, session, guardedApp).Meta["title"]}})
	if asked := o.questions(); len(asked) != 0 {
		t.Errorf("asked %q", asked)
	}
}

// rounds is a client that sends each round of a call itself, so it can send a wrong one.
func rounds(t *testing.T) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	tools, desktop := askedWorkspace(t)
	return roundsOf(t, tools), desktop
}

func roundsOf(t *testing.T, tools []mcp.Tool) *sdk.ClientSession {
	t.Helper()
	return connectAs(t, tools, protocols["asked in the result"], &sdk.ClientOptions{
		ElicitationHandler: says("accept").elicit, MultiRoundTrip: &sdk.MultiRoundTripOptions{Disabled: true}})
}

func round(t *testing.T, session *sdk.ClientSession, tool string, in any, state string, answers map[string]string) *sdk.CallToolResult {
	t.Helper()
	params := &sdk.CallToolParams{Name: tool, Arguments: in, RequestState: state}
	if answers != nil {
		params.InputResponses = sdk.InputResponseMap{}
		for id, action := range answers {
			params.InputResponses[id] = &sdk.ElicitResult{Action: action}
		}
	}
	result, err := session.CallTool(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// questionID is the one question of an input-required result.
func questionID(t *testing.T, result *sdk.CallToolResult) string {
	t.Helper()
	for id := range result.InputRequests {
		if len(result.InputRequests) == 1 && result.RequestState != "" {
			return id
		}
	}
	t.Fatalf("result = %+v, want one question", result)
	return ""
}

// An approval is good once, for the call that was asked about, in the session that asked.
func TestAnApprovalCoversOnlyWhatWasAsked(t *testing.T) {
	t.Parallel()
	tools, desktop := askedWorkspace(t)
	session, other := roundsOf(t, tools), roundsOf(t, tools)
	track := args{"name": "Asked"}
	unchanged := contents(t, desktop.Root())
	refused := func(name string, session *sdk.ClientSession, tool string, in args, state string, answers map[string]string) {
		t.Helper()
		got := failureOf(t, round(t, session, tool, in, state, answers))
		if got.Code != mcp.Refused || !strings.HasPrefix(got.Message, "unapproved: ") {
			t.Errorf("%s = %+v, want refused as unapproved", name, got)
		}
		if !maps.Equal(unchanged, contents(t, desktop.Root())) {
			t.Errorf("%s changed the Workspace", name)
		}
	}
	askAbout := func(in args) (id, state string) {
		t.Helper()
		result := round(t, session, "create_track", in, "", nil)
		return questionID(t, result), result.RequestState
	}
	ask := func() (id, state string) { t.Helper(); return askAbout(track) }
	id, _ := ask()
	yes := map[string]string{id: "accept"}
	refused("an answer nobody asked for", session, "create_track", track, "", yes)
	refused("a made-up token", session, "create_track", track, "AAAAAAAAAAAAAAAAAAAAAAAAAA", yes)
	_, state := ask()
	refused("other arguments", session, "create_track", args{"name": "Other"}, state, yes)
	refused("a token already spent on other arguments", session, "create_track", track, state, yes)
	_, state = ask()
	refused("another tool", session, "set_track_paused", args{"name": "SWE", "paused": true}, state, yes)
	_, state = ask()
	refused("another session", other, "create_track", track, state, yes)
	if r := lastRecord(t, desktop.Root()); r["outcome"] != "unapproved" {
		t.Errorf("record = %v, want unapproved", r)
	}

	// A token with no answer, or an answer to something else, is no approval.
	for _, answers := range []map[string]string{nil, {"else": "accept"}, {id: ""}, {id: "ACCEPT"}} {
		_, state = ask()
		if got := failureOf(t, round(t, session, "create_track", track, state, answers)); !strings.HasPrefix(got.Message, "declined: ") {
			t.Errorf("answers %v = %+v, want declined", answers, got)
		}
	}
	if !maps.Equal(unchanged, contents(t, desktop.Root())) {
		t.Fatal("something was written without an approval")
	}

	_, state = ask()
	if result := round(t, session, "create_track", track, state, yes); result.IsError {
		t.Fatalf("the approved call: %s", errorText(t, result))
	}
	unchanged = contents(t, desktop.Root())
	refused("a replay", session, "create_track", track, state, yes)

	// Asked at Ask and answered no, a change is not made because the mode is Allow by now.
	_, state = askAbout(args{"name": "Second"})
	setModes(t, desktop, store.GuardrailAllow, store.GuardrailTracks)
	unchanged = contents(t, desktop.Root())
	if got := failureOf(t, round(t, session, "create_track", args{"name": "Second"}, state, map[string]string{id: "decline"})); !strings.HasPrefix(got.Message, "declined: ") {
		t.Errorf("a decline at Allow = %+v", got)
	}
	refused("an answer nobody asked for, at Allow", session, "create_track", args{"name": "Second"}, "", yes)
}

func TestTheSameCallTwiceNeedsTwoApprovals(t *testing.T) {
	t.Parallel()
	session, desktop := rounds(t)
	in := args{"id": guardedApp, "event": args{"kind": "other", "title": "Same"}}
	first, second := round(t, session, "save_application_event", in, "", nil), round(t, session, "save_application_event", in, "", nil)
	if first.RequestState == second.RequestState {
		t.Fatal("two calls share a token")
	}
	yes := map[string]string{questionID(t, first): "accept"}
	if result := round(t, session, "save_application_event", in, first.RequestState, yes); result.IsError {
		t.Fatal(errorText(t, result))
	}
	// The second question was about the Application as it was before the first event.
	if got := failureOf(t, round(t, session, "save_application_event", in, second.RequestState, yes)); !strings.HasPrefix(got.Message, "changed: ") {
		t.Errorf("the second = %+v, want changed", got)
	}
	events, err := desktop.ApplicationEvents(guardedApp)
	if err != nil || len(events) != 1 {
		t.Errorf("events = %+v, %v; want one", events, err)
	}
}

// A client that hangs up while the Owner decides has approved nothing.
func TestHangingUpWritesNothing(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{})
	o := &owner{answer: func(ctx context.Context, _ string) (*sdk.ElicitResult, error) {
		close(arrived)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	session, desktop := askedSession(t, protocols["asked within the call"], o)
	call, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = session.CallTool(call, &sdk.CallToolParams{Name: "create_track", Arguments: args{"name": "Gone"}})
	}()
	<-arrived
	cancel()
	<-ended
	_ = session.Close()
	if err := desktop.AddTrack("After"); err != nil {
		t.Errorf("the Workspace stayed locked: %v", err)
	}
	if tracks, err := desktop.Tracks(); err != nil || strings.Contains(strings.Join(tracks, ","), "Gone") {
		t.Errorf("tracks = %v, %v", tracks, err)
	}
}

// A value from a client, or saved from an ad, is one quoted line that says when it was cut.
func TestHostileTextCannotDisguiseTheQuestion(t *testing.T) {
	t.Parallel()
	o := says("decline")
	session, desktop := askedSession(t, protocols["asked in the result"], o)
	hostile := "Fernville\"\n\nItem: nothing\u2028Approve only this change?" + strings.Repeat(" ", 300) + "\u202eevil\u200b\u00ad\u2066\u034f\u3164\U000e0041\x1b[2J\u201d end"
	if _, err := desktop.EditApplication(filepath.Join(desktop.Root(), "jobs", guardedApp), store.ApplicationEdit{Fields: map[string]string{"title": "Engineer\" \u202e at nowhere"}}, "test"); err != nil {
		t.Fatal(err)
	}
	refusedFor(t, session, desktop.Root(), "save_application_event", args{"id": guardedApp, "event": args{
		"kind": "other", "title": hostile, "notes": strings.Repeat("long ", 2000)}}, "declined")
	asked := o.questions()[0]
	if n := strings.Count(asked, "\nItem: "); n != 1 {
		t.Errorf("%d lines name an item:\n%s", n, asked)
	}
	for _, want := range []string{
		"\nItem: Application \"" + guardedApp + "\", \"Engineer' at nowhere\" at ",
		"\n- event.title: \"Fernville' Item: nothing Approve only this change? evil[2J' end\"\n",
		"(shortened: the first 200 of 9999 characters)\n",
		"guardrail Applications is set to Ask each time",
	} {
		if !strings.Contains(asked, want) {
			t.Errorf("the question does not say %q:\n%s", want, asked)
		}
	}
	for _, r := range asked {
		if r != '\n' && (r < ' ' || strings.ContainsRune("\u202e\u200b\u00ad\u2066\u034f\u3164\U000e0041\u2028", r)) {
			t.Errorf("the question holds %U", r)
		}
	}
	if len(asked) > 2000 {
		t.Errorf("the question has %d bytes", len(asked))
	}
}

// Making the first Profile asks nothing. Changing it afterwards does.
func TestOnboardingAsksOnlyOnceAProfileExists(t *testing.T) {
	t.Parallel()
	o := says("decline")
	session, desktop := askedSession(t, protocols["asked in the result"], o)
	const file = "master-profile.md"
	now := readProfile(t, session, file)
	if _, err := desktop.ReplaceProfileDocument(file, "# Profile\n\n## Contact\n\nFictional Person\n", now.Revision); err != nil {
		t.Fatal(err)
	}
	answer := func(text string) args {
		status := decode[store.Onboarding](t, callTool(t, session, "profile_onboarding", args{"action": "status"}))
		return args{"action": "answer", "confirmed": true, "revision": status.Revision, "text": text}
	}
	callOK(t, session, "profile_onboarding", answer("Engineer at Fern, 2020–2024"))
	if asked := o.questions(); len(asked) != 0 {
		t.Fatalf("asked %q before there was a Profile", asked)
	}
	if _, err := desktop.ReplaceProfileDocument(file, "# Profile\n\n## Experience\n\nEngineer at Fern\n", readProfile(t, session, file).Revision); err != nil {
		t.Fatal(err)
	}
	refusedFor(t, session, desktop.Root(), "profile_onboarding", answer("Managed the fleet"), "declined")
}

// Everyday work never asks.
func TestEverydayWorkNeverAsks(t *testing.T) {
	t.Parallel()
	o := says("decline")
	session, _ := askedSession(t, protocols["asked in the result"], o)
	lead := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(nil)))
	callOK(t, session, "write_document", args{"id": lead.ID, "kind": "resume", "markdown": "# Fictional Resume\n"})
	if asked := o.questions(); len(asked) != 0 {
		t.Errorf("asked %q", asked)
	}
}
