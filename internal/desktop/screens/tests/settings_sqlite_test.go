package screens_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func migratedSettings(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func migratedResource(t *testing.T, s *store.Store, uri string, wants ...string) string {
	t.Helper()
	a, b := sdk.NewInMemoryTransports()
	server := mcp.NewServer("test", mcp.SweepTools(s, ""))
	mcp.AddResources(server, mcp.Resources(s, ""))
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
	if uri == "rolecall://settings" {
		listed, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "list_sources", Arguments: map[string]any{}})
		if err != nil || listed.IsError || !strings.Contains(listed.Content[0].(*sdk.TextContent).Text, "by hand") {
			t.Fatalf("missing migrated Source: %v", err)
		}
	}
	result, err := client.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatal(err)
	}
	text := result.Contents[0].Text
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing %q", uri, want)
		}
	}
	return text
}

func TestMigratedSettings(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	const original = `{"tracks":["SWE","Cloud"],"search_area":{"places":["Melbourne"]},"sources":[{"name":"jobs","type":"manual","enabled":false,"notes":"by hand"}],"search_rules":{"max_applicants":{"custom":33},"expiry_warning_days":0},"visa":{"needs_sponsorship":false}}`
	put(t, filepath.Join(root, "workspace.json"), original)
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	rev, err := s.WorkspaceRevision()
	if err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"45"}}), "Saved · Skip ads older than: 45 days")
	reader := migratedSettings(t, root)
	migratedResource(t, reader, "rolecall://settings", "Cloud", "Melbourne", `"max_posting_age_days":45`, `"custom":33`, `"needs_sponsorship":false`)
	ws, err := reader.Settings()
	if err != nil || ws.Sources != 1 || ws.SourceList[0].On() || ws.SourceList[0].Notes != "by hand" || ws.Remote != "" || ws.Rules.ExpiryWarningDays != 0 {
		t.Fatalf("lost settings: %+v %v", ws, err)
	}
	if err := reader.Expect(rev).SetTracks(nil); !errors.Is(err, store.ErrWorkspaceChanged) {
		t.Fatal(err)
	}
	if kept, err := os.ReadFile(filepath.Join(root, "workspace.json")); err != nil || string(kept) != original {
		t.Fatal("edited legacy settings")
	}
}

func TestMigratedProfile(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	const original = "# Owner\r\n## Contact\r\n| Name | Jo |\r\n## Experience\r\nBuilt bridges\r\n"
	path := filepath.Join(root, "profile")
	put(t, filepath.Join(path, "master-profile.md"), original)
	put(t, filepath.Join(path, "writing-preferences.md"), "Use plain language")
	put(t, filepath.Join(path, "form-answers.yml"), "work_rights:\n  needs_sponsorship: false\n")
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	doc, err := s.ReadMasterProfile()
	if err != nil || string(doc.Bytes()) != original {
		t.Fatal("lost Profile", err)
	}
	_, _, err = s.SetProfileContact(map[string]string{"Email": "jo@example.test"}, doc.Revision())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.SetProfileSection(1, "stale", doc.Revision()); !errors.Is(err, store.ErrProfileChanged) {
		t.Fatal(err)
	}
	edit, err := s.WriteProfileFile("projects.md", "Harbour", "")
	if err != nil {
		t.Fatal(err)
	}
	other := migratedSettings(t, root)
	migratedResource(t, other, "rolecall://profile", "jo@example.test", "Built bridges", "Use plain language", "Harbour")
	migratedResource(t, other, "rolecall://profile/form-answers", `"needs_sponsorship":false`)
	if err = other.PutProfileFileBack("projects.md", edit); err != nil {
		t.Fatal(err)
	}
	profile, err := s.Profile()
	if err != nil || profile.Contact["Email"] != "jo@example.test" || len(profile.Files) != 1 {
		t.Fatal("Profile read failed", err)
	}
	if restartFile(t, path, "master-profile.md") != original {
		t.Fatal("edited legacy Profile")
	}
}

func TestMigratedRoleAliases(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	const roles = `{"version":1,"roles":[{"id":"eng","category":"Software","priority":"primary","evidence":"work","gaps":"none","track":"SWE","titles":["Engineer","Developer"],"search_terms":["code"]}],"manual_search_sources":["local"]}`
	path := filepath.Join(root, "jobs", "roles.json")
	put(t, path, strings.Replace(roles, "SWE", "Missing", 1))
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("imported an unmatched role")
	}
	put(t, path, roles)
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	if err := s.SetTracks([]string{"Cloud", "SWE"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTracks([]string{"Cloud"}); err == nil {
		t.Fatal("removed referenced Track")
	}
	if _, err := s.RenameTrack("SWE", "Software Engineering"); err != nil {
		t.Fatal(err)
	}
	migratedResource(t, migratedSettings(t, root), "rolecall://search/roles", "Software Engineering", "Engineer", "Developer", "code", "local")
	if restartFile(t, root, "jobs/roles.json") != roles {
		t.Fatal("overwrote original roles")
	}
}

func TestMigratedOptionalSettings(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":[]}`)
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	if err := s.AddTrack("First"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartMasterProfile(map[string]string{"Name": "Owner"}); err != nil {
		t.Fatal(err)
	}
	migratedResource(t, migratedSettings(t, root), "rolecall://profile", "Owner")
}

func TestMigratedSettingsRejectInvalidInput(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"tracks":[],"tracks":["SWE"]}`, `{"sources":{"greenhouse":42}}`, `{"sources":[{"name":"bad","type":"unknown"}]}`, `{"tracks":[]} trailing`} {
		root := restartWorkspace(t)
		put(t, filepath.Join(root, "workspace.json"), raw)
		if err := store.MigrateSettingsSQLite(root); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestMigratedProfileIndependentOfLegacyFiles(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	path := filepath.Join(root, "profile", "master-profile.md")
	put(t, path, "## Experience\n"+strings.Repeat("Built bridges.\n", 20000))
	answers := filepath.Join(root, "profile", "form-answers.yml")
	put(t, answers, "identity: {legal_first: Jo, legal_last: Smith}\n")
	importWorkspace(t, root)
	put(t, path, "legacy")
	put(t, answers, "identity: {legal_first: Other}\n")
	put(t, filepath.Join(root, "profile", "projects.md"), "later")
	s := migratedSettings(t, root)
	profile, err := s.Profile()
	if err != nil || len(profile.Files) != 0 || len(profile.Sections) != 1 || profile.Sections[0].Heading != "Experience" {
		t.Fatal("read from legacy Profile", err)
	}
	migratedResource(t, s, "rolecall://profile/form-answers", "Jo", "Smith")
}

func TestPauseTrackFromDesktop(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	const on, off = `aria-checked="true" aria-label="Search for SWE roles"`, `aria-checked="false" aria-label="Search for SWE roles"`
	says(t, d.get("/settings?page=tracks"), on, "Searching")
	paused := d.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"true"}})
	says(t, paused, off, "Paused")
	// Undo puts the search back as it was, whichever way it was switched.
	says(t, d.post("/undo?n="+undoSeq(t, paused), nil), "Undone ·")
	says(t, d.get("/settings?page=tracks"), on)
	d.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"true"}})
	says(t, d.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"false"}}), on)
}

func TestSharedTracksAcrossMigrations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		first, second func(string) error
	}{
		{"applications first", store.MigrateApplications, store.MigrateSettingsSQLite},
		{"settings first", store.MigrateSettingsSQLite, store.MigrateApplications},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := restartWorkspace(t)
			put(t, filepath.Join(root, "workspace.json"), `{"tracks":["Cloud","SWE"]}`)
			if err := tc.first(root); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var id int64
			if err := db.QueryRow("SELECT id FROM tracks WHERE name='SWE' AND position=1").Scan(&id); err != nil {
				t.Fatal(err)
			}
			if err := tc.second(root); err != nil {
				t.Fatal(err)
			}
			// Stamp it as the import does, so a writer opens it.
			if _, err := db.Exec("ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=2"); err != nil {
				t.Fatal(err)
			}
			settings := migratedSettings(t, root)
			if err := settings.SetTracks([]string{"SWE", "Cloud"}); err != nil {
				t.Fatal(err)
			}
			var got int64
			if err := db.QueryRow(`SELECT a.track_id FROM applications a JOIN tracks t ON t.id=a.track_id
				WHERE t.name='SWE' AND t.position=0 AND a.folder=?`, "jobs/"+restartID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != id {
				t.Fatalf("SWE Track ID changed from %d to %d", id, got)
			}
			checkWorkspaceRestart(t, func(t *testing.T) *store.Store { return migratedStore(t, root) })
		})
	}
}

func TestEditTrackRolesFromDesktop(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, d.post("/settings/track/add", url.Values{"name": {"Data"}}), "Added Track Data")
	says(t, d.get("/settings/track/role?name=Data"), "Search terms")
	role := url.Values{"name": {"Data"}, "role_id": {"analytics"}, "category": {"Analytics"},
		"titles": {"Analyst\nInsights Analyst"}, "terms": {"data analyst\ninsights analyst"}, "priority": {"primary"},
		"evidence": {"Reporting"}, "gaps": {"None"}}
	says(t, d.post("/settings/track/role", role), "Saved role analytics")
	role.Set("role_id", "engineering")
	role.Set("titles", "Data Engineer")
	role.Set("terms", "data engineer")
	says(t, d.post("/settings/track/role", role), "Saved role engineering")
	says(t, d.post("/settings/track/role", role), "use another Role ID")
	reader := migratedSettings(t, root)
	migratedResource(t, reader, "rolecall://search/roles", "Insights Analyst", "data analyst", "Data Engineer")
	page := d.get("/settings/track/role?name=Data&role_id=engineering")
	revision := regexp.MustCompile(`name="rev" value="([a-f0-9]+)"`).FindStringSubmatch(page)
	if revision == nil {
		t.Fatal("role editor did not include its revision")
	}
	role.Set("rev", revision[1])
	role.Set("titles", "Data Engineer\nData Platform Engineer")
	says(t, d.post("/settings/track/role", role), "Saved role engineering")
	role.Set("titles", "Stale alias")
	says(t, d.post("/settings/track/role", role), "reopen the editor")
	migratedResource(t, reader, "rolecall://search/roles", "Data Platform Engineer")
	role.Set("role_id", "removed")
	says(t, d.post("/settings/track/role", role), "no longer exists")
	d.post("/settings/track/state", url.Values{"name": {"Data"}, "paused": {"true"}})
	if out := migratedResource(t, reader, "rolecall://search/roles", `"roles":[]`); strings.Contains(out, "Data Platform Engineer") {
		t.Fatal("paused alias is in the discovery resource")
	}
	says(t, d.get("/settings?page=tracks&track=Data"), "Edit role Data Engineer", "Data Platform Engineer")
	says(t, d.post("/settings/track/remove", url.Values{"name": {"Data"}}), "target role")
	d.post("/settings/track/state", url.Values{"name": {"Data"}, "paused": {"false"}})
	migratedResource(t, reader, "rolecall://search/roles", "Data Platform Engineer")
}

func TestPausedTrackKeepsApplicationHistoryAcrossDesktopAndMCP(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE","Cloud"],"sources":[]}`)
	const document = "Resume for Fern Systems"
	put(t, filepath.Join(root, "jobs", restartID, "resume.md"), document)
	importWorkspace(t, root)
	desktop := signedInMover(t, startWithStore(t, migratedSettings(t, root)), root)
	mcpCall := restartClient(t, migratedSettings(t, root))
	history := func(wantTrack string) []store.StatusEntry {
		t.Helper()
		var got struct {
			Meta struct{ Track string }
			Log  []store.StatusEntry `json:"status_log"`
		}
		result := mcpCall("get_application", map[string]any{"id": restartID})
		if err := json.Unmarshal([]byte(result.Content[0].(*sdk.TextContent).Text), &got); err != nil {
			t.Fatal(err)
		}
		if got.Meta.Track != wantTrack {
			t.Fatalf("Track is %q, want %q", got.Meta.Track, wantTrack)
		}
		return got.Log
	}
	mcpCall("move_application", map[string]any{"id": restartID, "status": "Dismissed"})
	mcpCall("move_application", map[string]any{"id": restartID, "status": "Lead"})
	before := history("SWE")
	if len(before) != 3 || before[1].Status != "Dismissed" {
		t.Fatalf("missing prior history: %+v", before)
	}
	says(t, desktop.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"true"}}), "Paused")
	says(t, desktop.get("/leads?app=SWE%2Ffern"), "Fern Systems", "SWE", "Lead")
	says(t, desktop.post("/settings/track/rename", url.Values{"old": {"SWE"}, "name": {"Engineering"}, "confirm": {"1"}}), "Engineering", "Paused")
	if !slices.Equal(before, history("Engineering")) {
		t.Fatal("rename changed history")
	}
	says(t, desktop.edit("fern").set("track", "Cloud").save(), "Saved")
	if !slices.Equal(before, history("Cloud")) {
		t.Fatal("Desktop reassignment changed history")
	}
	mcpCall("update_application", map[string]any{"id": restartID, "fields": map[string]any{"track": "Engineering"}})
	if !slices.Equal(before, history("Engineering")) {
		t.Fatal("MCP reassignment changed history")
	}
	says(t, desktop.get("/leads?app=SWE%2Ffern"), "Fern Systems", "Engineering", "Lead")
	if got := restartFile(t, root, "jobs/"+restartID+"/resume.md"); got != document {
		t.Fatalf("reassignment changed the Document: %q", got)
	}
	if got := restartFile(t, root, restartMeta); !strings.Contains(got, "track: SWE") {
		t.Fatal("updated legacy metadata after migration")
	}
}

func TestCombinedWorkspaceUpgradesHistory(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	master := filepath.Join(root, "profile", "master-profile.md")
	put(t, master, "## Experience\nBuilt bridges\n")
	importWorkspace(t, root)
	put(t, master, "retired file")
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A version-1 database from before the ladder may lack any of these (ADR-0018).
	if _, err := db.Exec(`DROP TABLE document_versions; DROP TABLE application_assessments;
 DROP TABLE application_event_revisions; DROP TABLE application_events;
 ALTER TABLE applications DROP COLUMN cover_letter_requirement; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s := migratedSettings(t, root)
		h, err := s.ProfileHistory("document")
		if err != nil {
			t.Error(err)
		}
		count := 0
		for _, v := range h {
			if v.Document == "master-profile.md" && v.Text == "## Experience\nBuilt bridges\n" {
				count++
			}
		}
		if count != 1 {
			t.Errorf("got %d imported master versions, want one", count)
		}
		folder := filepath.Join(root, "jobs", restartID)
		if _, err := s.Rescan(folder); err != nil {
			t.Error(err)
		}
		if _, err := s.DocumentHistory(folder, "resume.md"); err != nil {
			t.Error(err)
		}
	}
}
