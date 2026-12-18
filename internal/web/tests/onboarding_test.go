package web_test

import (
	"encoding/base64"
	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"net/url"
	"strings"
	"testing"
)

func TestOnboardingReview(t *testing.T) {
	d, s := evidenceWorkspace(t)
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
	d, _ := evidenceWorkspace(t)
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
	d, s := evidenceWorkspace(t)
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
	d, _ := evidenceWorkspace(t)
	tools := testenv.FakeBuildTools(t)
	tools.PDFText("Built roads")
	page := signed{d.run, d.cookie}.upload(d.base+"/profile/onboarding/import?revision=0", "original.pdf", []byte("%PDF"))
	says(t, page, "Built roads")
}
