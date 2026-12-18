package web_test

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	documentbuild "github.com/lukebrown14-code/rolecall/internal/build"
	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func evidenceWorkspace(t *testing.T) (*settings, *store.Store) {
	t.Helper()
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "profile", "master-profile.md"), "## Experience\nBuilt bridges\n")
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, migratedSettings(t, root)), root)
	return &settings{run: m.run, root: root, cookie: m.cookie, token: m.token}, migratedSettings(t, root)
}

func TestEvidenceCapture(t *testing.T) {
	d, s := evidenceWorkspace(t)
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
	for _, basis := range []string{"inferred", "job_ad", "explicit", "confirmed"} {
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "capture_evidence", Arguments: map[string]any{"text": "Led 12 projects", "source": "Owner interview", "basis": basis, "application": "SWE/fern"}})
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
	d, s := evidenceWorkspace(t)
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
	gates := documentbuild.Gates{Profile: documentbuild.Profile{Evidence: data}}
	if len(gates.FactErrors("Built 14 homes.", false)) != 0 || len(gates.FactErrors("Cut costs by 89%.", false)) == 0 {
		t.Fatal("Document gate did not isolate professional evidence")
	}
}

func TestProfileDocumentHistory(t *testing.T) {
	d, s := evidenceWorkspace(t)
	doc, err := s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	says(t, d.post("/profile/section?section=0", url.Values{"was": {doc.Revision()}, "text": {"Designed bridges"}}), "Experience saved")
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
