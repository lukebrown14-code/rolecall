package mcp_test

import (
	"encoding/base64"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// guardedSession serves every tool on a copy of the fixture Workspace. owner is a Store the
// Desktop app would hold: another one on the same Workspace.
func guardedSession(t *testing.T) (session *sdk.ClientSession, owner *store.Store) {
	t.Helper()
	session, s := settingsSession(t)
	owner, err := store.OpenWorkspace(s.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	return session, owner
}

// setModes is the Owner setting each Guardrail named to mode, in Desktop.
func setModes(t *testing.T, owner *store.Store, mode store.GuardrailMode, guardrails ...store.Guardrail) {
	t.Helper()
	modes := map[store.Guardrail]store.GuardrailMode{}
	for _, g := range guardrails {
		modes[g] = mode
	}
	if err := owner.SetGuardrailModes(modes); err != nil {
		t.Fatal(err)
	}
}

// contents is every file of the Workspace, the database included, but the activity log and
// the database's shared memory, which a read changes too.
func contents(t *testing.T, root string) map[string]string {
	t.Helper()
	files := snapshot(t, root)
	maps.DeleteFunc(files, func(path, _ string) bool {
		return strings.HasSuffix(path, activityFile) || strings.HasSuffix(path, "-shm")
	})
	return files
}

// blockedBy checks that guardrail refuses a call in words that name it and where to change it,
// and that the call left the Workspace as it was.
func blockedBy(t *testing.T, session *sdk.ClientSession, root, tool string, args map[string]any, guardrail store.Guardrail) {
	t.Helper()
	before := contents(t, root)
	got := failureOf(t, callTool(t, session, tool, args))
	if got.Code != mcp.Refused || !strings.HasPrefix(got.Message, "blocked: ") ||
		!strings.Contains(got.Message, "“"+guardrail.Name()+"”") || !strings.Contains(got.Message, "Settings → AI guardrails") {
		t.Errorf("%s = %+v, want blocked by %s, naming Settings → AI guardrails", tool, got, guardrail.Name())
	}
	if !maps.Equal(before, contents(t, root)) {
		t.Errorf("%s changed the Workspace while blocked", tool)
	}
}

const guardedApp = "SWE/lead-blurb"

// guardedCalls has, for each Guardrail, a call that succeeds on the fixture Workspace when it
// is allowed. unlogged is in each one's values, so no record of a call may hold it.
const unlogged = "Fictional-value-4821"

type args = map[string]any

var guardedCalls = []struct {
	guardrail store.Guardrail
	tool      string
	args      func(t *testing.T, session *sdk.ClientSession) args
}{
	{store.GuardrailProfile, "replace_profile_file", func(t *testing.T, session *sdk.ClientSession) args {
		return args{"file": "projects.md", "revision": readProfile(t, session, "projects.md").Revision, "text": "# Projects\n\n" + unlogged + "\n"}
	}},
	{store.GuardrailFormAnswers, "set_form_answer", func(t *testing.T, session *sdk.ClientSession) args {
		return args{"key": "work_rights.notice", "value": unlogged, "revision": readAnswers(t, session).Revision}
	}},
	{store.GuardrailApplications, "edit_application", func(t *testing.T, session *sdk.ClientSession) args {
		return args{"id": guardedApp, "expected_revision": getApp(t, session, guardedApp).Revision, "fields": args{"location": unlogged}}
	}},
	{store.GuardrailDocuments, "attach_general_cv_file", func(*testing.T, *sdk.ClientSession) args {
		return args{"version": "", "name": "general.txt", "content_base64": base64.StdEncoding.EncodeToString([]byte(unlogged))}
	}},
	{store.GuardrailTracks, "create_track", func(*testing.T, *sdk.ClientSession) args { return args{"name": unlogged} }},
	{store.GuardrailSettings, "update_settings", func(t *testing.T, session *sdk.ClientSession) args {
		return args{"revision": getSettings(t, session, "").Revision, "values": args{"blockers": []string{unlogged}}}
	}},
}

// One session stays open while the Owner changes the mode in Desktop, and each next call
// follows it. The other five Guardrails are always the opposite, so a tool that followed the
// wrong one would fail.
func TestEveryGuardrailBlocksAndAllows(t *testing.T) {
	t.Parallel()
	for _, call := range guardedCalls {
		t.Run(call.guardrail.Name(), func(t *testing.T) {
			t.Parallel()
			session, owner := guardedSession(t)
			others := slices.DeleteFunc(slices.Clone(store.Guardrails), func(g store.Guardrail) bool { return g == call.guardrail })
			setModes(t, owner, store.GuardrailAllow, others...)
			setModes(t, owner, store.GuardrailBlock, call.guardrail)
			blockedBy(t, session, owner.Root(), call.tool, call.args(t, session), call.guardrail)

			setModes(t, owner, store.GuardrailBlock, others...)
			setModes(t, owner, store.GuardrailAllow, call.guardrail)
			if result := callTool(t, session, call.tool, call.args(t, session)); result.IsError {
				t.Errorf("%s at Allow: %s", call.tool, errorText(t, result))
			}

			records := activity(t, owner.Root())
			record := records[slices.IndexFunc(records, func(r map[string]string) bool { return r["event"] == "mcp_tool" })]
			if record["source"] != call.tool || record["guardrail"] != call.guardrail.Name() || record["outcome"] != "blocked" {
				t.Errorf("the blocked call's record = %+v", record)
			}
			if strings.Contains(read(t, filepath.Join(owner.Root(), activityFile)), unlogged) {
				t.Error("the activity log holds a proposed value")
			}
		})
	}
}

// The mode is read in the turn that writes: a call already waiting for the Workspace when the
// Owner blocks it is refused.
func TestACallWaitingToWriteFollowsTheModeSetMeanwhile(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	done := make(chan *sdk.CallToolResult, 1)
	err := owner.Exclusively(t.Context(), func(held *store.Store) error {
		go func() {
			result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "create_track", Arguments: args{"name": "Late"}})
			if err != nil {
				t.Error(err)
			}
			done <- result
		}()
		return held.SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailBlock})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := failureOf(t, <-done); got.Code != mcp.Refused {
		t.Errorf("create_track = %+v, want refused", got)
	}
}

// Everyday work goes on with every Guardrail at Block.
func TestEverydayWorkSucceedsAtBlock(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	setModes(t, owner, store.GuardrailBlock, store.Guardrails...)
	lead := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(nil)))
	for tool, in := range map[string]args{
		"update_jd":        {"id": lead.ID, "jd_markdown": "# Backend Engineer\n\nBuild more services.", "jd_completeness": "full"},
		"write_document":   {"id": lead.ID, "kind": "resume", "markdown": "# Fictional Resume\n"},
		"write_cv":         {"name": "general", "markdown": "# Fictional CV\n"},
		"record_feedback":  {"note": "Fictional note"},
		"document_history": {"id": lead.ID, "file": "resume"},
	} {
		if result := callTool(t, session, tool, in); result.IsError {
			t.Errorf("%s: %s", tool, errorText(t, result))
		}
	}
	if result := callTool(t, session, "set_fit", args{"id": lead.ID, "fit": "Good", "reasoning_markdown": "Fictional."}); result.IsError {
		t.Errorf("set_fit: %s", errorText(t, result))
	}
}

// A build may still move a Lead to Draft.
func TestABuildSucceedsAtBlock(t *testing.T) {
	session, root, _ := buildSession(t)
	owner, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	setModes(t, owner, store.GuardrailBlock, store.Guardrails...)
	if result := callTool(t, session, "build_documents", args{"id": "SWE/acme"}); result.IsError {
		t.Fatalf("build_documents: %s", errorText(t, result))
	}
	a, err := owner.Rescan(filepath.Join(root, "jobs", "SWE", "acme"))
	if err != nil || a.Status != store.StatusDraft {
		t.Errorf("after the build = %+v, %v; want a Draft", a, err)
	}
}

func TestBrowserSubmissionKeepsItsOwnApprovalAtBlock(t *testing.T) {
	t.Parallel()
	s, _ := browserWorkspace(t)
	setModes(t, s, store.GuardrailBlock, store.Guardrails...)
	session := connect(t, mcp.Tools(s, defaultDays))
	in := args{"id": "SWE/fern", "action": "prepare"}
	packet, _ := callTool(t, session, "browser_submission", in).StructuredContent.(map[string]any)
	if packet["attempt"] == nil {
		t.Fatalf("prepare = %+v, want an attempt", packet)
	}
	in["action"], in["attempt"] = "approve", packet["attempt"]
	if got := failureOf(t, callTool(t, session, "browser_submission", in)); strings.Contains(got.Message, "guardrail") {
		t.Errorf("approve without approval = %+v, want its own refusal", got)
	}
	in["approved"] = true
	if result := callTool(t, session, "browser_submission", in); result.IsError {
		t.Errorf("approve with approval: %s", errorText(t, result))
	}
}

// Onboarding makes the first Profile whatever the mode, and is a Profile change after that.
// No other Profile tool is exempt.
func TestOnboardingIsGuardedOnceAProfileExists(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	const file = "master-profile.md"
	now := readProfile(t, session, file)
	if _, err := owner.ReplaceProfileDocument(file, "# Profile\n\n## Contact\n\nFictional Person\n", now.Revision); err != nil {
		t.Fatal(err)
	}
	setModes(t, owner, store.GuardrailBlock, store.GuardrailProfile)
	blockedBy(t, session, owner.Root(), "replace_profile_file",
		args{"file": file, "text": "# Profile\n", "revision": readProfile(t, session, file).Revision}, store.GuardrailProfile)

	status := func() store.Onboarding {
		t.Helper()
		return decode[store.Onboarding](t, callTool(t, session, "profile_onboarding", args{"action": "status"}))
	}
	answer := func(text string) args {
		return args{"action": "answer", "confirmed": true, "revision": status().Revision, "text": text}
	}
	decode[store.Onboarding](t, callTool(t, session, "profile_onboarding", answer("Engineer at Fern, 2020–2024")))

	if _, err := owner.ReplaceProfileDocument(file, "# Profile\n\n## Experience\n\nEngineer at Fern\n", readProfile(t, session, file).Revision); err != nil {
		t.Fatal(err)
	}
	if !status().HasProfile {
		t.Fatal("the Workspace has no Profile")
	}
	blockedBy(t, session, owner.Root(), "profile_onboarding", answer("Managed the fleet"), store.GuardrailProfile)
}

// A restore is held to the Guardrail of what it restores, and one of nothing changes nothing.
func TestRestoresFollowTheGuardrailOfWhatTheyRestore(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	decode[map[string]any](t, callTool(t, session, "write_cv", args{"name": "general", "markdown": "# Fictional CV\n"}))
	cv := deleted(t, session, "delete_cv", args{"name": "general", "revision": readCVText(t, session, "general").Revision})
	setAnswer(t, session, "work_rights.notice", "Two weeks")
	setAnswer(t, session, "work_rights.notice", "Four weeks")
	versions := decode[profileHistoryOut](t, callTool(t, session, "profile_history", args{"file": "form-answers.yml"})).Versions
	if len(versions) < 2 {
		t.Fatalf("form answer versions = %+v", versions)
	}
	answers := args{"file": "form-answers.yml", "was": versions[0].Version, "version": versions[1].Version}

	setModes(t, owner, store.GuardrailAllow, store.Guardrails...)
	setModes(t, owner, store.GuardrailBlock, store.GuardrailDocuments, store.GuardrailFormAnswers)
	blockedBy(t, session, owner.Root(), "restore_deleted_item", args{"deleted_item": cv}, store.GuardrailDocuments)
	blockedBy(t, session, owner.Root(), "restore_profile_version", answers, store.GuardrailFormAnswers)
	refusedWith(t, session, "restore_deleted_item", args{"deleted_item": 9999}, mcp.NotFound)

	setModes(t, owner, store.GuardrailBlock, store.Guardrails...)
	setModes(t, owner, store.GuardrailAllow, store.GuardrailDocuments, store.GuardrailFormAnswers)
	restoreItem(t, session, cv, "")
	if result := callTool(t, session, "restore_profile_version", answers); result.IsError {
		t.Errorf("restore_profile_version at Allow: %s", errorText(t, result))
	}
}

// Allow lets a change through to the tool's own checks and does not relax them.
func TestAllowKeepsTheOtherProtections(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	setModes(t, owner, store.GuardrailAllow, store.Guardrails...)
	stale := func(tool string, in args) {
		t.Helper()
		before := contents(t, owner.Root())
		if got := failureOf(t, callTool(t, session, tool, in)); got.Code != mcp.Refused || strings.Contains(got.Message, "guardrail") {
			t.Errorf("%s = %+v, want its own refusal", tool, got)
		}
		if !maps.Equal(before, contents(t, owner.Root())) {
			t.Errorf("%s changed the Workspace", tool)
		}
	}
	stale("edit_application", args{"id": guardedApp, "expected_revision": "old", "fields": args{"location": "Fernville"}})
	stale("update_settings", args{"revision": "old", "values": args{"letterWordCap": 321}})
	stale("update_settings", args{"revision": getSettings(t, session, "").Revision, "values": args{"sources": nil}}) // no confirmed: true
	stale("set_form_answer", args{"key": "consents.marketing_opt_ins", "value": "no", "revision": readAnswers(t, session).Revision})

	was := readProfile(t, session, "projects.md")
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_file", args{"file": "projects.md", "revision": was.Revision, "text": "# Projects\n"}))
	if history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", args{"file": "projects.md"})); len(history.Versions) < 2 {
		t.Errorf("history = %+v, want the text replaced kept", history.Versions)
	}
}

// ai_guardrails is the Owner's alone (ADR-0024): get_settings gives the modes apart from the
// settings, and no settings or restore tool can reach them.
func TestNoToolCanChangeAGuardrail(t *testing.T) {
	t.Parallel()
	const key = "ai_guardrails"
	session, owner := guardedSession(t)
	setModes(t, owner, store.GuardrailAllow, store.GuardrailSettings, store.GuardrailApplications)
	setModes(t, owner, store.GuardrailBlock, store.GuardrailProfile)

	read := decode[struct {
		Values     map[string]any    `json:"values"`
		Writable   []string          `json:"writable"`
		Guardrails map[string]string `json:"guardrails"`
	}](t, callTool(t, session, "get_settings", args{}))
	if len(read.Guardrails) != len(store.Guardrails) || read.Guardrails["Profile"] != "block" || read.Guardrails["Applications"] != "allow" {
		t.Errorf("guardrails = %v, want all six by name", read.Guardrails)
	}
	if _, shown := read.Values[key]; shown || slices.Contains(read.Writable, key) {
		t.Errorf("get_settings gives %s as a setting", key)
	}
	history, err := owner.SettingHistory()
	if err != nil || slices.ContainsFunc(history, func(v store.SettingVersion) bool { return v.Key == key }) {
		t.Errorf("settings history = %+v, %v; want no %s", history, err, key)
	}

	allow := args{"profile": "allow"}
	for _, value := range []any{allow, nil} {
		refusedWith(t, session, "update_settings", args{"revision": getSettings(t, session, "").Revision, "confirmed": true, "values": args{key: value}}, mcp.Refused)
	}
	refusedWith(t, session, "get_settings", args{"history": key}, mcp.Refused)
	refusedWith(t, session, "restore_setting", args{"revision": getSettings(t, session, "").Revision, "version": 9999, "confirmed": true}, mcp.NotFound)
	refusedWith(t, session, "edit_application", args{"id": guardedApp, "expected_revision": getApp(t, session, guardedApp).Revision, "fields": args{key: "allow"}}, mcp.Refused)
	if modes, err := owner.GuardrailModes(); err != nil || modes[store.GuardrailProfile] != store.GuardrailBlock {
		t.Errorf("modes = %v, %v; want Profile still at Block", modes, err)
	}
}

// Nothing can ask yet, so a Workspace holding Ask refuses the change rather than allowing it.
func TestAskIsRefusedUntilItCanAsk(t *testing.T) {
	t.Parallel()
	session, owner := guardedSession(t)
	setModes(t, owner, store.GuardrailAsk, store.GuardrailTracks)
	before := contents(t, owner.Root())
	got := failureOf(t, callTool(t, session, "create_track", args{"name": "Asked"}))
	if got.Code != mcp.Refused || !strings.HasPrefix(got.Message, "cannot_ask: ") || !strings.Contains(got.Message, "“Tracks”") {
		t.Errorf("create_track at Ask = %+v", got)
	}
	if !maps.Equal(before, contents(t, owner.Root())) {
		t.Error("create_track changed the Workspace")
	}
}

// A tool nobody classified is refused when it is called, whatever the modes.
func TestAnUnclassifiedWritingToolIsRefused(t *testing.T) {
	t.Parallel()
	for _, effect := range []mcp.Effect{mcp.Additive, mcp.SendsWeb} {
		if got := callFailing(t, echoTool("mystery_writer", effect, nil), "mystery_writer", echoInput{Word: "x"}); got.Code != mcp.Refused {
			t.Errorf("mystery_writer = %+v, want refused", got)
		}
	}
	// One of the guarded tools, served without the check, is refused too.
	if got := callFailing(t, echoTool("create_track", mcp.Additive, nil), "create_track", echoInput{Word: "x"}); got.Code != mcp.Refused {
		t.Errorf("an unchecked create_track = %+v, want refused", got)
	}
}
