package screens_test

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func openProduction(t *testing.T, root string) *store.Store {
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

func TestCutoverRestart(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	meta := restartFile(t, root, restartMeta)
	const original = `{"tracks":["SWE"],"sources":[{"type":"manual","name":"jobs","notes":"by hand"}]}`
	put(t, filepath.Join(root, "workspace.json"), original)
	put(t, filepath.Join(root, "profile/master-profile.md"), "## Experience\nBuilt bridges\n")
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"45"}}), "Saved · Skip ads older than: 45 days")
	checkWorkspaceRestart(t, func(t *testing.T) *store.Store { return openProduction(t, root) })
	reader := openProduction(t, root)
	migratedResource(t, reader, "rolecall://settings", `"max_posting_age_days":45`)
	migratedResource(t, reader, "rolecall://profile", "Built bridges")
	if restartFile(t, root, restartMeta) != meta || restartFile(t, root, "workspace.json") != original {
		t.Fatal("overwrote the legacy records")
	}
	if restartFile(t, root, filepath.Join(".rolecall-original", restartMeta)) != meta {
		t.Fatal("missing recovery copy")
	}
}

func TestCutoverHeadless(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	original := restartFile(t, root, restartMeta)
	cmd := exec.CommandContext(t.Context(), build(t), "mcp", "--dir", root)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	testenv.AllowGuardrails(t, openProduction(t, root))
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	live := startLiveWithStore(t, openProduction(t, root))
	stream := live.stream()
	stream.next("refresh")
	edit := m.edit("fern").set("title", "Old draft")
	result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "update_application", Arguments: map[string]any{"id": restartID, "fields": map[string]any{"title": "Principal"}}})
	if err != nil || result.IsError {
		t.Fatalf("headless edit: %v %v", result, err)
	}
	if e := stream.next("refresh"); e.data != "{}" {
		t.Fatal("refresh leaked data")
	}
	says(t, edit.save(), "Principal", "Save anyway", "Reload")
	says(t, m.get("/leads"), "Principal")
	get := func() (record struct {
		Revision string                 `json:"revision"`
		Meta     struct{ Title string } `json:"meta"`
	}) {
		t.Helper()
		res, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_application", Arguments: map[string]any{"id": restartID}})
		if err != nil || res.IsError {
			t.Fatalf("headless read: %v %v", res, err)
		}
		if err := json.Unmarshal([]byte(res.Content[0].(*sdk.TextContent).Text), &record); err != nil {
			t.Fatal(err)
		}
		return record
	}
	record := get()
	if record.Revision == "" || record.Meta.Title != "Principal" {
		t.Fatalf("missing current revision: %+v", record)
	}
	says(t, m.edit("fern").set("title", "Senior").save(), "Saved")
	result, err = client.CallTool(t.Context(), &sdk.CallToolParams{Name: "update_application", Arguments: map[string]any{"id": restartID, "expected_revision": record.Revision, "fields": map[string]any{"title": "Stale"}}})
	if err != nil || !result.IsError || !strings.Contains(result.Content[0].(*sdk.TextContent).Text, "refused") {
		t.Fatalf("stale MCP edit: %v %v", result, err)
	}
	if got := get(); got.Meta.Title != "Senior" || got.Revision == record.Revision {
		t.Fatalf("lost Desktop edit: %+v", got)
	}
	if restartFile(t, root, restartMeta) != original {
		t.Fatal("headless server wrote legacy metadata")
	}
}

func TestCutoverRetry(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	original := restartFile(t, root, restartMeta)
	// Settings succeeded on the private copy when Application import fails.
	bad := "fit: Excellent\n" + original
	put(t, filepath.Join(root, restartMeta), bad)
	if _, err := store.OpenWorkspace(root); err == nil || !strings.Contains(err.Error(), "retry") || !strings.Contains(err.Error(), filepath.Join(root, restartMeta)) {
		t.Fatalf("failure should name the file to repair and how to retry: %v", err)
	}
	if restartFile(t, root, restartMeta) != bad {
		t.Fatal("changed the malformed original")
	}
	if _, err := os.Stat(filepath.Join(root, "rolecall.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("published an incomplete database: %v", err)
	}
	put(t, filepath.Join(root, restartMeta), original)
	writeFile(t, filepath.Join(root, "jobs", restartID, "sent/manifest.yml"), "files:\n  - {path: resume.md, bytes: 10}\n")
	if _, err := store.OpenWorkspace(root); err == nil || !strings.Contains(err.Error(), "resume.md") {
		t.Fatalf("accepted broken sent reference: %v", err)
	}
	writeFile(t, filepath.Join(root, "jobs", restartID, "sent/resume.md"), "sent bytes")
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	says(t, m.get("/leads"), "Fern Systems")
	if restartFile(t, root, ".rolecall-original/jobs/SWE/fern/sent/resume.md") != "sent bytes" {
		t.Fatal("missing sent recovery copy")
	}
}

func TestCutoverInterrupted(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	legacy, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacy.Close() })
	// A crash during the private import leaves an untrusted partial copy.
	writeFile(t, filepath.Join(root, ".rolecall-import-123/rolecall.sqlite"), "partial")
	db := openProduction(t, root)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Reproduce the on-disk boundary between the two atomic renames.
	live := filepath.Join(root, "rolecall.sqlite")
	staged := filepath.Join(root, ".rolecall-original/rolecall.sqlite")
	if err := os.Rename(live, staged); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(root); err == nil {
		t.Fatal("read legacy data from an interrupted cutover")
	}
	reopened := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, reopened), root)
	says(t, m.get("/leads"), "Fern Systems")
	if err := legacy.Patch(filepath.Join(root, "jobs", restartID), map[string]string{"title": "Old writer"}); err == nil {
		t.Fatal("pre-migration writer changed the original")
	}
	// Windows renames no database that is held open.
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(live, filepath.Join(root, "missing.sqlite")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenWorkspace(root); err == nil {
		t.Fatal("silently recreated a lost database")
	}
}

func TestCutoverBuildInputs(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	ws := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, ws), root)
	says(t, m.edit("fern").set("title", "Senior").save(), "Saved")
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"45"}}), "Saved · Skip ads older than: 45 days")
	for name, want := range map[string]string{restartMeta: "Senior", "workspace.json": `"max_posting_age_days":45`} {
		got, err := ws.ReadBuildFile(filepath.Join(root, name))
		if err != nil || !strings.Contains(string(got), want) {
			t.Errorf("build checked obsolete %s: %v", name, err)
		}
	}
}

func TestCutoverProfileRefresh(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	live := startLiveWithStore(t, openProduction(t, root))
	stream := live.stream()
	stream.next("refresh")
	page := body(t, live.get("/profile?view=evidence"))
	if !strings.Contains(page, "data-rolecall-profile") || !strings.Contains(page, `hx-trigger="rolecall:refresh"`) {
		t.Fatal("Profile cannot refresh after a commit")
	}
	restartClient(t, openProduction(t, root))("capture_evidence", map[string]any{"text": "Led 12 projects", "source": "Owner interview", "basis": "explicit", "application": restartID})
	stream.next("refresh")
	says(t, body(t, live.get("/profile?view=evidence")), "Led 12 projects")
}

func TestCutoverOldFormAfterRevert(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	old := m.edit("fern").set("title", "Draft")
	call := restartClient(t, openProduction(t, root))
	for _, title := range []string{"Principal", "Engineer"} {
		call("update_application", map[string]any{"id": restartID, "fields": map[string]string{"title": title}})
	}
	says(t, old.save(), "Application changed since you opened this", "Save anyway")
}

func TestCutoverDoesNotReplaceLostStarterDatabase(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "rolecall.sqlite")
	if err := os.Rename(path, path+".missing"); err != nil {
		t.Fatal(err)
	}
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("replaced a lost database with an empty import")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("database after open: %v", err)
	}
}

func TestProductionWorkspaceCapabilities(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"starter", "migration", "upgrade"} {
		t.Run(kind, func(t *testing.T) {
			var root string
			if kind == "starter" {
				root = t.TempDir()
				if err := store.InitializeStarterWorkspace(root); err != nil {
					t.Fatal(err)
				}
			} else {
				root = restartWorkspace(t)
			}
			if kind == "upgrade" {
				s, err := store.OpenWorkspace(root)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("ALTER TABLE applications DROP COLUMN cover_letter_requirement; DROP TABLE application_event_revisions; DROP TABLE application_events; DROP TABLE application_assessments; DROP TABLE paused_tracks; DROP TABLE track_positioning; DROP TABLE document_versions; DROP TABLE IF EXISTS interview_answers; DROP TABLE IF EXISTS onboarding; DROP TABLE IF EXISTS resume_sources; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1")
				if err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			s := openProduction(t, root)
			if state, err := s.Onboarding(); err != nil || state.Question == "" {
				t.Errorf("onboarding: %+v %v", state, err)
			}
			if _, err := s.PausedTracks(); err != nil {
				t.Error(err)
			}
			if kind != "starter" {
				if _, err := s.TrackPositioning("SWE"); err != nil {
					t.Error(err)
				}
				if _, err := s.DocumentHistory(filepath.Join(root, "jobs", restartID), "jd.md"); err != nil {
					t.Error(err)
				}
				if _, err := s.ApplicationEvents(restartID); err != nil {
					t.Error(err)
				}
				if _, err := s.Rescan(filepath.Join(root, "jobs", restartID)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestCutoverDocumentSettingsSharedWithHarness(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	const original = `{"tracks":["SWE"],"templatePreset":"large_text"}`
	put(t, filepath.Join(root, "workspace.json"), original)
	cmd := exec.CommandContext(t.Context(), build(t), "mcp", "--dir", root)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	testenv.AllowGuardrails(t, openProduction(t, root))

	read := func() (settings struct {
		Preset   string `json:"preset"`
		Target   int    `json:"resume_page_target"`
		Revision string `json:"revision"`
	}) {
		t.Helper()
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_template_settings", Arguments: map[string]any{}})
		if err != nil || result.IsError {
			t.Fatalf("read document settings: %v %v", result, err)
		}
		if err := json.Unmarshal([]byte(result.Content[0].(*sdk.TextContent).Text), &settings); err != nil {
			t.Fatal(err)
		}
		return settings
	}
	before := read()
	if before.Target != 2 || before.Preset != "large_text" {
		t.Fatalf("settings after migration: %+v", before)
	}
	m := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	says(t, desktop.post("/settings/gate", url.Values{"key": {"resume-length"}, "resumePageTarget": {"3"}}), "Saved · Resume length: 3 pages at most")
	after := read()
	if after.Target != 3 || after.Revision == before.Revision {
		t.Fatalf("Harness missed Desktop change: %+v", after)
	}
	reset := func(revision string) *sdk.CallToolResult {
		t.Helper()
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{
			Name: "set_template_preset", Arguments: map[string]any{"preset": "default", "expected_revision": revision},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	stale := reset(before.Revision)
	if !stale.IsError {
		t.Fatal("accepted a stale settings revision")
	}
	says(t, stale.Content[0].(*sdk.TextContent).Text, "refused")
	if result := reset(after.Revision); result.IsError {
		t.Fatalf("reset failed: %v", result.Content)
	}
	reopened, err := openProduction(t, root).Settings()
	if err != nil || reopened.Err != nil || reopened.ResumePageTarget != 3 || reopened.TemplatePreset != "default" || restartFile(t, root, "workspace.json") != original {
		t.Fatalf("settings after reopening: %+v %v", reopened, err)
	}
}

// Exercise both first import and writer startup on a database predating
// Track preferences and Interview preparation.
func productionWorkspaces(t *testing.T, check func(*testing.T, string, bool)) {
	for _, name := range []string{"fresh", "upgrade"} {
		t.Run(name, func(t *testing.T) {
			check(t, restartWorkspace(t), name == "upgrade")
		})
	}
}

// downgradeWorkspace gives an imported Workspace an earlier pre-ladder shape: its tables
// as an older build left them, and version 1.
func downgradeWorkspace(t *testing.T, root string) {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DROP TABLE interview_preparation; DROP TABLE search_preferences; DROP TABLE skipped_ads; DROP TABLE discovery_thresholds; DROP TABLE browser_submissions; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1")
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}
