package screens_test

import (
	"database/sql"
	"encoding/base64"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOnboardingReview(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "")
	const raw = "Experience\r\n- Led 17 builds\r\n"
	page := signed{d.run, d.cookie}.upload(d.base+"/profile/onboarding/import?revision=0", "original.txt", []byte(raw))
	says(t, page, "Review extracted facts", "Led 17 builds", "original.txt")
	if strings.Contains(d.get("/profile?view=evidence"), "17 builds") {
		t.Fatal("unreviewed fact published")
	}
	confirm := url.Values{"action": {"confirm"}, "revision": {"1"}, "text": {"Led 12 builds"}}
	says(t, d.post("/profile/onboarding", confirm), "Saved")
	says(t, d.post("/profile/onboarding", confirm), "Refresh")
	says(t, d.get("/profile?view=evidence"), "Led 12 builds", "original.txt")
	migratedResource(t, s, "rolecall://profile", "Led 12 builds")
	if d.get("/profile/onboarding/source?id=1") != raw {
		t.Fatal("lost original")
	}
}

func onboardingCall(t *testing.T, s *store.Store, args map[string]any, refused bool) string {
	t.Helper()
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

	result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "profile_onboarding", Arguments: args})
	if err != nil || result.IsError != refused {
		t.Fatalf("onboarding: %+v %v", result, err)
	}
	return result.Content[0].(*sdk.TextContent).Text
}

func TestOnboardingManualResume(t *testing.T) {
	t.Parallel()
	d, _ := evidenceWorkspace(t, "")
	says(t, d.get("/profile?view=onboarding"), "Start manually", "employer")
	says(t, d.post("/profile/onboarding", url.Values{"action": {"answer"}, "revision": {"0"}, "text": {"Engineer at Fern, 2020–2024"}}), "responsibilities")
	s := migratedSettings(t, d.root)
	status := onboardingCall(t, s, map[string]any{"action": "status"}, false)
	says(t, status, "responsibilities")
	if strings.Contains(status, "employer") {
		t.Fatal("repeated question")
	}
	answer := map[string]any{"action": "answer", "revision": 1, "text": "Managed the fleet"}
	onboardingCall(t, s, answer, true)
	answer["confirmed"] = true
	says(t, onboardingCall(t, s, answer, false), "outcome")
	says(t, d.get("/profile?view=evidence"), "Engineer at Fern", "Managed the fleet", "Harness")
	says(t, d.get("/profile?view=onboarding"), "outcome")
}

func TestOnboardingIncompleteResume(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "")
	original := "Role: Developer at Fern, 2021–2023\nResponsibilities: Maintained site"
	args := map[string]any{"action": "import", "revision": 0, "name": "early.md", "original": base64.StdEncoding.EncodeToString([]byte(original))}
	says(t, onboardingCall(t, s, args, false), "Maintained site")
	confirm := map[string]any{"action": "confirm", "revision": 1, "text": "Role: Developer at Fern, 2021–2022\nResponsibilities: Maintained site"}
	onboardingCall(t, s, confirm, true)
	says(t, d.get("/profile?view=onboarding"), "2021–2023")
	confirm["confirmed"] = true
	says(t, onboardingCall(t, s, confirm, false), "outcome")
	page := d.get("/profile?view=evidence")
	says(t, page, "2021–2022", "Maintained site")
	if strings.Contains(page, "2021–2023") {
		t.Fatal("unverified dates")
	}
}

func TestOnboardingPDF(t *testing.T) {
	d, _ := evidenceWorkspace(t, "")
	tools := testenv.FakeBuildTools(t)
	tools.PDFText("Built roads")
	page := signed{d.run, d.cookie}.upload(d.base+"/profile/onboarding/import?revision=0", "original.pdf", []byte("%PDF"))
	says(t, page, "Built roads")
}

func TestOnboardingAnswerCoversMultipleTopics(t *testing.T) {
	t.Parallel()
	d, _ := evidenceWorkspace(t, "")
	page := d.post("/profile/onboarding", url.Values{"action": {"answer"}, "revision": {"0"}, "text": {"Engineer at Fern, 2021–2023\nResponsibilities: Maintained site\nOutcome: "}})
	says(t, page, "What outcome")
}

func TestOnboardingEarlierProfileDatabase(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Simulate a Workspace from before onboarding (version 1) on this disposable copy.
	if _, err = db.Exec("ALTER TABLE onboarding RENAME TO unused_onboarding; ALTER TABLE resume_sources RENAME TO unused_sources; ALTER TABLE interview_answers RENAME TO unused_answers; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	s := migratedSettings(t, root)
	says(t, onboardingCall(t, s, map[string]any{"action": "status"}, false), "employer")
}

func TestOnboardingUnreadableOriginal(t *testing.T) {
	d, s := evidenceWorkspace(t, "")
	t.Setenv("PATH", t.TempDir())
	page := signed{d.run, d.cookie}.upload(d.base+"/profile/onboarding/import?revision=0", "scan.pdf", []byte("%PDF scan"))
	says(t, page, "No readable text extracted", "Paste facts")
	args := map[string]any{"action": "discard", "confirmed": true, "revision": 1}
	says(t, onboardingCall(t, s, args, false), "employer")
	if d.get("/profile/onboarding/source?id=1") != "%PDF scan" {
		t.Fatal("discard removed original")
	}
}
