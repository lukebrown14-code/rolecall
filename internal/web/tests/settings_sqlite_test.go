package web_test

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func migratedSettings(t *testing.T, root string) *store.Store {
	t.Helper()
	s, closeDB, err := store.OpenSettingsSQLite(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeDB(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func migratedResource(t *testing.T, s *store.Store, uri string, wants ...string) {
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
	for _, want := range wants {
		if !strings.Contains(result.Contents[0].Text, want) {
			t.Errorf("%s missing %q", uri, want)
		}
	}
}

func TestMigratedSettings(t *testing.T) {
	root := restartWorkspace(t)
	const original = `{"tracks":["SWE","Cloud"],"search_area":{"places":["Melbourne"]},"sources":[{"name":"jobs","type":"manual","enabled":false,"notes":"by hand"}],"search_rules":{"max_applicants":{"custom":33},"expiry_warning_days":0},"visa":{"needs_sponsorship":false}}`
	put(t, filepath.Join(root, "workspace.json"), original)
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
	s := migratedSettings(t, root)
	rev, err := s.WorkspaceRevision()
	if err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"45"}}), "Saved Max posting age: 45 days")
	reader := migratedSettings(t, root)
	migratedResource(t, reader, "rolecall://settings", "Cloud", "Melbourne", `"max_posting_age_days":45`, `"custom":33`, `"needs_sponsorship":false`)
	ws, err := reader.Settings()
	if err != nil || ws.Sources != 1 || ws.SourceList[0].On() || ws.SourceList[0].Notes != "by hand" || ws.Remote != "" || ws.Rules.ExpiryWarningDays != 0 {
		t.Fatalf("lost settings: %+v %v", ws, err)
	}
	if err := reader.Expect(rev).SetTracks(nil); !errors.Is(err, store.ErrWorkspaceChanged) {
		t.Fatal(err)
	}
	if desktop.file() != original {
		t.Fatal("edited legacy settings")
	}
}

func TestMigratedProfile(t *testing.T) {
	root := restartWorkspace(t)
	const original = "# Owner\r\n## Contact\r\n| Name | Jo |\r\n## Experience\r\nBuilt bridges\r\n"
	path := filepath.Join(root, "profile")
	put(t, filepath.Join(path, "master-profile.md"), original)
	put(t, filepath.Join(path, "writing-preferences.md"), "Use plain language")
	put(t, filepath.Join(path, "form-answers.yml"), "work_rights:\n  needs_sponsorship: false\n")
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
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
	root := restartWorkspace(t)
	const roles = `{"version":1,"roles":[{"id":"eng","category":"Software","priority":"primary","evidence":"work","gaps":"none","track":"SWE","titles":["Engineer","Developer"],"search_terms":["code"]}],"manual_search_sources":["local"]}`
	path := filepath.Join(root, "jobs", "roles.json")
	put(t, path, strings.Replace(roles, "SWE", "Missing", 1))
	if err := store.MigrateSettingsSQLite(root); err == nil {
		t.Fatal("accepted unmatched role")
	}
	if _, closeDB, err := store.OpenSettingsSQLite(root); err == nil {
		closeDB()
		t.Fatal("opened incomplete import")
	}
	put(t, path, roles)
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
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
	root := t.TempDir()
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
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
	for _, raw := range []string{`{"tracks":[],"tracks":["SWE"]}`, `{"sources":{"greenhouse":42}}`, `{"sources":[{"name":"bad","type":"unknown"}]}`, `{"tracks":[]} trailing`} {
		root := restartWorkspace(t)
		put(t, filepath.Join(root, "workspace.json"), raw)
		if err := store.MigrateSettingsSQLite(root); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestMigratedProfileIndependentOfLegacyFiles(t *testing.T) {
	root := restartWorkspace(t)
	path := filepath.Join(root, "profile", "master-profile.md")
	put(t, path, "## Experience\n"+strings.Repeat("Built bridges.\n", 20000))
	answers := filepath.Join(root, "profile", "form-answers.yml")
	put(t, answers, "identity: {legal_first: Jo, legal_last: Smith}\n")
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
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
	root := restartWorkspace(t)
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, d.get("/settings?group=Tracking"), "Pause search")
	says(t, d.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"true"}}), "Resume search")
	says(t, d.get("/settings?group=Tracking"), "Paused")
	says(t, d.post("/settings/track/state", url.Values{"name": {"SWE"}, "paused": {"false"}}), "Pause search")
}

func TestSharedTracksAcrossMigrations(t *testing.T) {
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
			db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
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
