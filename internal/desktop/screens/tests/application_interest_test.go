package screens_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func assessmentWorkspace(t *testing.T) (signed, *sdk.ClientSession) {
	t.Helper()
	root := workspaceWith(t,
		record{"SWE/fern", draftMeta + "fit: Strong\n", map[string]string{"jd.md": "Platform role\n", "fit.md": "Original reasoning\n"}},
		record{"SWE/orbit", draftMeta, map[string]string{"jd.md": "Another platform role\n"}},
		record{"SWE/good", draftMeta + "fit: Good\n", nil},
		record{"SWE/marginal", draftMeta + "fit: Marginal\n", nil},
		record{"SWE/poor", draftMeta + "fit: Poor\n", nil},
	)
	writeFile(t, root+"/workspace.json", `{"tracks":["SWE"]}`)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	run := startWithStore(t, s)
	mcpStore, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mcpStore.Close() })
	clientSide, serverSide := sdk.NewInMemoryTransports()
	testenv.AllowGuardrails(t, mcpStore)
	server, err := mcp.NewServer("test", mcp.Tools(mcpStore, func() int { return 14 })).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return signed{run, run.signIn()}, client
}

func assessmentCall(t *testing.T, client *sdk.ClientSession, name string, arguments map[string]any) string {
	t.Helper()
	result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil || result.IsError {
		t.Fatalf("%s: %+v, %v", name, result, err)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func expectAssessmentText(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, fragment := range want {
		if !strings.Contains(got, fragment) {
			t.Errorf("missing %q", fragment)
		}
	}
}

func TestLegacyFitAssessmentSurvivesMigration(t *testing.T) {
	t.Parallel()
	desktop, client := assessmentWorkspace(t)
	expectAssessmentText(t, desktop.get("/drafts?app=SWE%2Ffern&tab=fit", ""),
		"Fit · High", "Strong", "Original reasoning", "Predicted Interest", "Unassessed")
	expectAssessmentText(t, desktop.get("/drafts?app=SWE%2Forbit&tab=fit", ""), "Fit · Unassessed")
	got := assessmentCall(t, client, "get_application", map[string]any{"id": "SWE/fern"})
	expectAssessmentText(t, got, `"fit":"Strong"`, `"fit_level":"High"`, `"effective_interest":"Unassessed"`)
	expectAssessmentText(t, assessmentCall(t, client, "read_application_file",
		map[string]any{"id": "SWE/fern", "file": "fit"}), "Original reasoning")
	for _, example := range []struct{ id, verdict, level string }{
		{"SWE/good", "Good", "Medium"},
		{"SWE/marginal", "Marginal", "Low"},
		{"SWE/poor", "Poor", "Low"},
	} {
		got := assessmentCall(t, client, "get_application", map[string]any{"id": example.id})
		expectAssessmentText(t, got, `"fit":"`+example.verdict+`"`, `"fit_level":"`+example.level+`"`)
	}
}

func assessmentRevision(t *testing.T, client *sdk.ClientSession, id string) string {
	t.Helper()
	var result struct{ Revision string }
	body := assessmentCall(t, client, "get_application", map[string]any{"id": id})
	if err := json.Unmarshal([]byte(body), &result); err != nil || result.Revision == "" {
		t.Fatal("missing revision", err)
	}
	return result.Revision
}

func TestFitAndInterestStayIndependentAcrossDesktopAndMCP(t *testing.T) {
	t.Parallel()
	desktop, client := assessmentWorkspace(t)
	id := map[string]any{"id": "SWE/fern"}
	assessmentCall(t, client, "set_role_assessment", map[string]any{
		"id": "SWE/fern", "expected_revision": assessmentRevision(t, client, "SWE/fern"), "fit_level": "High", "fit_evidence": "Operated a production platform",
		"transferable_skills": "Linux operations", "gaps": "No Rust yet",
		"uncertainty": "Team size unknown", "predicted_interest": "Low",
		"interest_reasoning": "Owner prefers application development",
	})
	const fitTab = "/drafts?app=SWE%2Ffern&tab=fit"
	page := desktop.get(fitTab, "")
	expectAssessmentText(t, page, "Fit · High", "Operated a production platform", "Linux operations",
		"No Rust yet", "Team size unknown", "Owner prefers application development")
	legacy := between(t, page, `<details class="legacy-fit" id="legacy-fit">`, `</details>`)
	says(t, legacy, "Earlier assessment", "Earlier verdict · Strong", "Original reasoning")
	silent(t, strings.Replace(page, legacy, "", 1), "Earlier verdict · Strong", "Original reasoning")
	expectAssessmentText(t, assessmentCall(t, client, "get_application", id),
		`"fit":"Strong"`, `"fit_level":"High"`, `"fit_evidence":"Operated a production platform"`,
		`"predicted_interest":"Low"`, `"effective_interest":"Low"`)

	action := address(t, page, "hx-post", "/record/interest")
	says(t, between(t, page, `id="interest-form"`, "</form>"), `name="app" value="SWE/fern"`)
	// Posted as the page holds it, so a first Interest can be saved.
	_, was, _ := strings.Cut(page, `name="was" value="`)
	was, _, _ = strings.Cut(was, `"`)
	desktop.form(action, url.Values{"app": {"SWE/fern"}, "owner_interest": {"Medium"}, "was": {was}})
	expectAssessmentText(t, desktop.get(fitTab, ""), "Owner Interest · Medium", "Predicted Interest · Low")
	stale := desktop.form(action, url.Values{"app": {"SWE/fern"}, "owner_interest": {"Low"}, "was": {""}})
	expectAssessmentText(t, stale, "Owner Interest changed", "Owner Interest · Medium")
	expectAssessmentText(t, assessmentCall(t, client, "get_application", id),
		`"predicted_interest":"Low"`, `"owner_interest":"Medium"`, `"effective_interest":"Medium"`)

	assessmentCall(t, client, "set_role_assessment", map[string]any{
		"id": "SWE/fern", "expected_revision": assessmentRevision(t, client, "SWE/fern"), "fit_level": "High", "fit_evidence": "Operated a production platform",
		"predicted_interest": "High",
	})
	expectAssessmentText(t, desktop.get(fitTab, ""), "Owner Interest · Medium", "Predicted Interest · High")
	desktop.form(action, url.Values{"app": {"SWE/fern"}, "owner_interest": {""}, "was": {"Medium"}})
	expectAssessmentText(t, assessmentCall(t, client, "get_application", id),
		`"owner_interest":"Unassessed"`, `"effective_interest":"High"`)
}

func TestInterestCanBeAssessedWhileFitStaysUnassessed(t *testing.T) {
	t.Parallel()
	desktop, client := assessmentWorkspace(t)
	assessmentCall(t, client, "set_role_assessment", map[string]any{
		"id": "SWE/orbit", "expected_revision": assessmentRevision(t, client, "SWE/orbit"), "predicted_interest": "Low", "uncertainty": "Requirements are unclear",
	})
	expectAssessmentText(t, desktop.get("/drafts?app=SWE%2Forbit&tab=fit", ""),
		"Fit · Unassessed", "Requirements are unclear", "Predicted Interest · Low")
	expectAssessmentText(t, assessmentCall(t, client, "get_application", map[string]any{"id": "SWE/orbit"}),
		`"fit_level":"Unassessed"`, `"effective_interest":"Low"`)
}

func TestPipelineAcrossDesktopAndMCP(t *testing.T) {
	t.Parallel()
	desktop, client := assessmentWorkspace(t)
	assessmentCall(t, client, "move_application", map[string]any{"id": "SWE/fern", "status": "Shortlisted"})
	page := desktop.get("/pipeline?view=shortlisted&fit=High", "")
	expectAssessmentText(t, page, `id="row-SWE/fern"`, `data-status="Shortlisted">Shortlisted</span>`)
	expectAssessmentText(t, desktop.get("/move?app=SWE%2Ffern", ""), ">Draft</span>", ">Interview</span>")
	assessmentCall(t, client, "move_application", map[string]any{"id": "SWE/fern", "status": "Accepted"})
	expectAssessmentText(t, desktop.get("/pipeline?view=accepted", ""), `id="row-SWE/fern"`, `data-status="Accepted">Accepted</span>`)
	expectAssessmentText(t, assessmentCall(t, client, "get_application", map[string]any{"id": "SWE/fern"}), `"status":"Draft"`, `"status":"Shortlisted"`, `"status":"Accepted"`)
}

func TestReassessmentRequiresCurrentRevision(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	put(t, root+"/jobs/"+restartID+"/jd.md", "Build tools")
	first, second := preferenceClient(t, root), preferenceClient(t, root)
	read := func() string { return first("get_application", map[string]any{"id": restartID}, false) }
	var original struct{ Revision string }
	if err := json.Unmarshal([]byte(read()), &original); err != nil || original.Revision == "" {
		t.Fatal(err)
	}
	args := map[string]any{"id": restartID, "expected_revision": original.Revision, "fit_level": "High", "fit_evidence": "Current evidence"}
	second("set_role_assessment", args, false)
	args["fit_evidence"] = "Obsolete evidence"
	says(t, first("set_role_assessment", args, true), "changed")
	args["expected_revision"] = ""
	first("set_role_assessment", args, true)
	delete(args, "expected_revision")
	first("set_role_assessment", args, true)
	says(t, read(), "Current evidence")
}

func TestReassessmentRejectsReplacedFullAd(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	s := openProduction(t, root)
	folder := root + "/jobs/" + restartID
	if err := s.ReplaceJD(folder, "Build tools", "full"); err != nil {
		t.Fatal(err)
	}
	client := preferenceClient(t, root)
	var original struct{ Revision string }
	if err := json.Unmarshal([]byte(client("get_application", map[string]any{"id": restartID}, false)), &original); err != nil || original.Revision == "" {
		t.Fatal("missing revision")
	}
	if err := s.ReplaceJD(folder, "Manage a team", "full"); err != nil {
		t.Fatal(err)
	}
	says(t, client("set_role_assessment", map[string]any{"id": restartID, "expected_revision": original.Revision, "fit_level": "High", "fit_evidence": "Build tools"}, true), "changed")
}
