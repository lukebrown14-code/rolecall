package screens_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func evidenceWorkspace(t *testing.T, answers string) (*settings, *store.Store) {
	t.Helper()
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "profile", "master-profile.md"), "## Experience\nBuilt bridges\n")
	if answers != "" {
		put(t, filepath.Join(root, "profile", "form-answers.yml"), answers)
	}
	importWorkspace(t, root)
	m := signedInMover(t, startWithStore(t, migratedSettings(t, root)), root)
	return &settings{run: m.run, root: root, cookie: m.cookie, token: m.token}, migratedSettings(t, root)
}

func TestEvidenceCapture(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "")
	a, b := sdk.NewInMemoryTransports()
	testenv.AllowGuardrails(t, s)
	server := mcp.NewServer("test", mcp.Tools(s, func() int { return 7 }))
	session, err := server.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, basis := range []string{"inferred", "job_ad", "explicit", "confirmed"} {
		text := "Led 12 projects"
		if basis == "confirmed" {
			text = "Trained 5 teammates"
		}
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "capture_evidence", Arguments: map[string]any{"text": text, "source": "Owner interview", "basis": basis, "application": "SWE/fern"}})
		if err != nil || result.IsError != (basis != "explicit" && basis != "confirmed") {
			t.Fatalf("%s: %+v %v", basis, result, err)
		}
	}
	says(t, d.get("/profile?view=evidence"), "Led 12 projects", "Owner interview", "Harness", "SWE/fern", "confirmed")
	migratedResource(t, s, "rolecall://profile", "Led 12 projects")
	if _, err := s.ReadBuildFile(filepath.Join(d.root, "profile", "projects.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("evidence must not become trusted project links")
	}
}

func TestEvidenceOwnerHistory(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "")
	const route = "/profile/history"
	for kind, text := range map[string]string{"private": "Family budget 89%", "evidence": "Built 14 homes"} {
		says(t, d.post(route, url.Values{"kind": {kind}, "action": {"add"}, "text": {text}, "source": {"Diary"}}), text)
	}
	current := func() string {
		page := d.get("/profile?view=evidence")
		if strings.Contains(page, "Family budget 89%") {
			t.Fatal("private context in evidence")
		}
		match := regexp.MustCompile(`name="was" value="([0-9]+)"`).FindStringSubmatch(page)
		if match == nil {
			t.Fatal("missing revision")
		}
		return match[1]
	}
	first := current()
	private := regexp.MustCompile(`name="was" value="([0-9]+)"`).FindStringSubmatch(d.get("/profile?view=private"))
	if private == nil {
		t.Fatal("no private revision")
	}

	change := url.Values{"kind": {"evidence"}, "action": {"edit"}, "was": {first}, "text": {"Built 17 homes"}, "source": {"Report"}}
	says(t, d.post(route, change), "Built 17 homes", "Built 14 homes", "Compare")
	says(t, d.post(route, change), "Refresh")
	second := current()
	says(t, d.post(route, url.Values{"kind": {"evidence"}, "action": {"restore"}, "was": {second}, "restore": {private[1]}}), "Refresh")
	says(t, d.post(route, url.Values{"kind": {"evidence"}, "action": {"remove"}, "was": {second}}), "Removed")
	if facts, err := s.DocumentEvidence(); err != nil || facts != "" {
		t.Fatal("removed fact in Documents", err)
	}
	third := current()
	says(t, d.post(route, url.Values{"kind": {"evidence"}, "action": {"restore"}, "was": {third}, "restore": {first}}), "Built 14 homes", "Built 17 homes", "Removed", "Restored")
	if current() == first {
		t.Fatal("rewound history")
	}
	data, err := s.DocumentEvidence()
	if err != nil || data != "Built 14 homes" {
		t.Fatal("incorrect Document input", err)
	}
	gates := documents.Gates{Profile: documents.Profile{Evidence: data}}
	if len(gates.FactErrors("Built 14 homes.", false, "")) != 0 || len(gates.FactErrors("Cut costs by 89%.", false, "")) == 0 {
		t.Fatal("Document gate did not isolate professional evidence")
	}
}

// editorWas is what a Profile editor was drawn with, which its save sends back.
func editorWas(t *testing.T, page string) string {
	t.Helper()
	return hiddenValue(t, page, "was")
}

func TestProfileDocumentHistory(t *testing.T) {
	t.Parallel()
	d, _ := evidenceWorkspace(t, "")
	says(t, d.post("/profile/section?section=Experience", url.Values{"was": {editorWas(t, d.get("/profile?section=Experience&edit=1"))}, "text": {"Designed bridges"}}), "Experience saved")
	page := d.get("/profile?view=document")
	match := regexp.MustCompile(`(?s)name="was" value="([0-9]+)".*?name="restore" value="([0-9]+)"`).FindStringSubmatch(page)
	if match == nil {
		t.Fatal("no restore action")
	}
	says(t, page, "Compare", "Designed bridges", "Built bridges", "Import")
	says(t, d.post("/profile/history", url.Values{"action": {"restore"}, "kind": {"document"}, "was": {match[1]}, "restore": {match[2]}}), "Designed bridges", "Restored version", "Built bridges")
	restored, err := migratedSettings(t, d.root).ReadMasterProfile()
	if err != nil || string(restored.Bytes()) != "## Experience\nBuilt bridges\n" {
		t.Fatal("failed to restore original", err)
	}
}

func TestProfileHistoryPreviewIsBoundedAndEscaped(t *testing.T) {
	t.Parallel()
	d, _ := evidenceWorkspace(t, "")
	const tail = "End of the full revision"
	source := "### Selected facts\n\n**Built bridges**\n\n<img src=x onerror=alert(1)>\n\n[Unsafe](javascript:alert(1))\n\n" +
		strings.Repeat("Another short detail.\n\n", 30) + tail
	says(t, d.post("/profile/section?section=Experience", url.Values{"was": {editorWas(t, d.get("/profile?section=Experience&edit=1"))}, "text": {source}}), "Experience saved")
	page := d.get("/profile?view=document")
	preview := between(t, page, `<div class="version-preview">`, `<details class="version-source">`)
	raw := between(t, page, `<pre class="version-text">`, "</pre>")
	says(t, preview, `class="prose" hx-disable`, "<strong>Built bridges</strong>", "&lt;img", "Unsafe", "Preview of the beginning")
	silent(t, preview, "<img", "href=\"javascript:", tail)
	says(t, raw, "**Built bridges**", "&lt;img", tail)
	silent(t, raw, "<img", "<strong>")
}

func TestConversationCaptureAndDesktopReversal(t *testing.T) {
	t.Parallel()
	testConversationCapture(t, "")
}

func TestConversationCapturePreservesPreviousAnswers(t *testing.T) {
	t.Parallel()
	testConversationCapture(t, "schema: 1\nflexible_work: # Owner left this open\nwork_rights: {notice: Four weeks, needs_sponsorship: false}\nconsents: {privacy_statement: decline}\n")
}

func testConversationCapture(t *testing.T, original string) {
	t.Helper()
	d, s := evidenceWorkspace(t, original)
	a, b := sdk.NewInMemoryTransports()
	testenv.AllowGuardrails(t, s)
	server := mcp.NewServer("test", mcp.Tools(s, func() int { return 7 }))
	session, err := server.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(tool, text, basis string, extra map[string]any, want string) {
		t.Helper()
		args := map[string]any{"text": text, "basis": basis, "source": "Owner conversation", "application": "SWE/fern"}
		for key, value := range extra {
			args[key] = value
		}
		res, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError != (want == "") {
			t.Fatalf("%s: %+v %v", tool, res, err)
		}
		body, err := json.Marshal(res.StructuredContent)
		if err != nil || (want != "" && !strings.Contains(string(body), want)) {
			t.Fatalf("expected %q in %s (%v)", want, body, err)
		}
	}
	revision := func(view string) int64 {
		t.Helper()
		m := regexp.MustCompile(`name="was" value="([0-9]+)"`).FindStringSubmatch(d.get("/profile?view=" + view))
		if m == nil {
			t.Fatal("missing current version")
		}
		id, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	restore := func(view string, prior int64) string {
		t.Helper()
		return d.post("/profile/history", url.Values{"kind": {view}, "action": {"restore"}, "was": {fmt.Sprint(revision(view))}, "restore": {fmt.Sprint(prior)}})
	}
	call("capture_evidence", "Led 12 projects", "explicit", nil, "Added")
	first := revision("evidence")
	call("capture_evidence", "Led 12 projects", "explicit", nil, "Already recorded")
	if revision("evidence") != first {
		t.Fatal("repeat changed the revision")
	}
	call("correct_evidence", "Led 13 projects", "inferred", map[string]any{"was": first}, "")
	call("correct_evidence", "Led 13 projects", "explicit", map[string]any{"was": first}, "Corrected")
	call("correct_evidence", "Led 14 projects", "explicit", map[string]any{"was": first}, "")
	says(t, restore("evidence", first), "Led 12 projects", "Led 13 projects", "Restored")
	call("capture_evidence", "Led 13 projects", "explicit", nil, "")
	listed, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "list_evidence", Arguments: map[string]any{}})
	if err != nil || listed.IsError {
		t.Fatalf("list current evidence: %+v %v", listed, err)
	}
	body := listed.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(body, "Led 12 projects") || strings.Contains(body, "Led 13 projects") {
		t.Fatalf("list includes the wrong versions: %s", body)
	}
	migratedResource(t, s, "rolecall://profile", "Led 12 projects")

	if original != "" {
		answer := map[string]any{"key": "flexible_work"}
		call("capture_form_answer", "Hybrid", "explicit", answer, "Added")
		migratedResource(t, s, "rolecall://profile/form-answers", "Hybrid", "Four weeks", `"needs_sponsorship":false`, "decline")
		page := d.get("/profile?view=answers")
		says(t, page, "Owner conversation", "SWE/fern", "Added reusable answer")
		match := regexp.MustCompile(`name="restore" value="([0-9]+)"`).FindStringSubmatch(page)
		if match == nil {
			t.Fatal("missing original answers in Desktop history")
		}
		baseline, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		says(t, restore("answers", baseline), "Restored")
		doc, err := s.ReadBuildFile(filepath.Join(d.root, "profile", "form-answers.yml"))
		if err != nil || string(doc) != original {
			t.Fatalf("restore changed previous answers: %q (%v)", doc, err)
		}
		return
	}
	answer := map[string]any{"key": "work_rights.notice"}
	call("capture_form_answer", "Four weeks", "private", answer, "")
	call("capture_form_answer", "accept", "explicit", map[string]any{"key": "consents.privacy_statement"}, "")
	call("capture_form_answer", "Four weeks", "explicit", answer, "Added")
	initialAnswer := revision("answers")
	call("capture_form_answer", "Four weeks", "explicit", answer, "Already recorded")
	call("capture_form_answer", "Two weeks", "explicit", answer, "")
	answer["previous"] = "Four weeks"
	call("correct_form_answer", "Two weeks", "explicit", answer, "Corrected")
	migratedResource(t, s, "rolecall://profile/form-answers", "Two weeks")
	says(t, restore("answers", initialAnswer), "Four weeks", "Two weeks", "Restored")
	migratedResource(t, s, "rolecall://profile/form-answers", "Four weeks")
	page := d.get("/profile?view=answers")
	restores := regexp.MustCompile(`name="restore" value="([0-9]+)"`).FindAllStringSubmatch(page, -1)
	if len(restores) != 3 {
		t.Fatalf("want three answer versions to restore, including the initial absence, got %v", restores)
	}
	baseline, err := strconv.ParseInt(restores[2][1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	says(t, restore("answers", baseline), "Removed", "Four weeks", "Two weeks")
	if _, err := s.FormAnswers(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reversing first capture should restore absence: %v", err)
	}
	question := map[string]any{"key": "questions.drivers_licence"}
	call("capture_form_answer", "Yes", "explicit", map[string]any{"key": "questions.bad key"}, "")
	call("capture_form_answer", "Yes", "explicit", question, "Added")
	migratedResource(t, s, "rolecall://profile/form-answers", `"drivers_licence":"Yes"`)
	question["previous"] = "Yes"
	call("correct_form_answer", "No", "explicit", question, "Corrected")
	migratedResource(t, s, "rolecall://profile/form-answers", `"drivers_licence":"No"`)
	says(t, d.post("/profile/history", url.Values{"kind": {"evidence"}, "action": {"remove"}, "was": {fmt.Sprint(revision("evidence"))}}), "Removed")
	call("capture_evidence", "Led 12 projects", "explicit", nil, "")
	if facts, err := s.DocumentEvidence(); err != nil || facts != "" {
		t.Fatalf("unexpected Document evidence %q, %v", facts, err)
	}
}
