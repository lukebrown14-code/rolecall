package web_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite"
)

const (
	restartID   = "SWE/fern"
	restartMeta = "jobs/SWE/fern/meta.yml"
)

func restartWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	return root
}

func restartFile(t *testing.T, root, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestWorkspaceRestart(t *testing.T) {
	root := restartWorkspace(t)
	original := restartFile(t, root, restartMeta)
	if _, err := store.PreviewLead(root, restartID, root); err == nil {
		t.Fatal("created preview in source")
	}
	checkPreviewRestart(t, root, t.TempDir())
	if got := restartFile(t, root, restartMeta); got != original {
		t.Fatal("original Lead changed")
	}
}

func TestFailedLeadPreview(t *testing.T) {
	root, parent := restartWorkspace(t), t.TempDir()
	meta := filepath.Join(root, restartMeta)
	original := restartFile(t, root, restartMeta)
	settings := restartFile(t, root, "workspace.json")
	unsupported := "custom: retained\n" + original
	put(t, meta, unsupported)
	if _, err := store.PreviewLead(root, restartID, parent); err == nil || !strings.Contains(err.Error(), "custom") {
		t.Fatalf("unsupported field: %v", err)
	}
	if got := restartFile(t, root, restartMeta); got != unsupported {
		t.Fatal("unsupported Lead changed")
	}
	invalid := strings.Replace(original, "Fern Systems", "", 1)
	put(t, meta, invalid)
	if dest, err := store.PreviewLead(root, restartID, parent); err == nil || dest != "" {
		t.Fatalf("invalid import returned %q, %v", dest, err)
	}
	if got := restartFile(t, root, restartMeta); got != invalid {
		t.Fatal("invalid Lead changed")
	}
	dirs, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 1 || !dirs[0].IsDir() {
		t.Fatalf("expected one incomplete preview, got %v", dirs)
	}
	if _, closeDB, err := store.OpenLeadPreview(filepath.Join(parent, dirs[0].Name())); err == nil {
		closeDB()
		t.Fatal("opened incomplete preview")
	}
	put(t, meta, original)
	checkPreviewRestart(t, root, parent)
	if restartFile(t, root, restartMeta) != original || restartFile(t, root, "workspace.json") != settings {
		t.Fatal("original Workspace files changed")
	}
}

func TestLeadPreviewHistoryProjection(t *testing.T) {
	root := restartWorkspace(t)
	original := restartFile(t, root, restartMeta)
	put(t, filepath.Join(root, restartMeta), original+
		"  - {status: Applied, at: 2026-09-25, approx: true}\n"+
		"  - {status: Applied, at: 2026-09-26T10:00:00Z}\n"+
		"  - {status: Lead, at: 2026-09-27T10:00:00Z}\n")
	dest, err := store.PreviewLead(root, restartID, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	yaml, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	sqlite, closeDB, err := store.OpenLeadPreview(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	firstApplied := store.StatusEntry{Status: store.StatusApplied, At: "2026-09-25", Approx: true}
	lastChange := store.StatusEntry{Status: store.StatusLead, At: "2026-09-27T10:00:00Z"}
	for _, ws := range []*store.Store{yaml, sqlite} {
		a, err := ws.Rescan(filepath.Join(ws.Root(), "jobs", restartID))
		if err != nil || a == nil || a.Malformed != nil {
			t.Fatalf("read %s: %v, %v", ws.Root(), a, err)
		}
		if a.Status != store.StatusLead || a.LastChange == nil || *a.LastChange != lastChange ||
			a.AppliedDate == nil || *a.AppliedDate != firstApplied {
			t.Errorf("%s history projection: status %s, last change %+v, applied date %+v", ws.Root(), a.Status, a.LastChange, a.AppliedDate)
		}
	}
}

func checkPreviewRestart(t *testing.T, root, parent string) {
	t.Helper()
	dest, err := store.PreviewLead(root, restartID, parent)
	if err != nil {
		t.Fatal(err)
	}
	checkWorkspaceRestart(t, func(t *testing.T) *store.Store {
		s, closeDB, err := store.OpenLeadPreview(dest)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := closeDB(); err != nil {
				t.Error(err)
			}
		})
		return s
	})
	if _, err := os.Lstat(filepath.Join(dest, restartMeta)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview metadata file: %v", err)
	}
}

func checkWorkspaceRestart(t *testing.T, open func(*testing.T) *store.Store) {
	desktop := func(t *testing.T) *mover {
		s := open(t)
		return signedInMover(t, startWithStore(t, s), s.Root())
	}
	t.Run("Desktop dismisses", func(t *testing.T) {
		says(t, desktop(t).dismiss("", "fern"), "Fern Systems · Dismissed")
	})
	t.Run("Harness reads and restores", func(t *testing.T) {
		call := restartClient(t, open(t))
		history := func() []store.StatusEntry {
			result := call("get_application", map[string]any{"id": restartID})
			var got struct {
				Meta struct {
					Title, Company, Track, URL, Source, Posted string
					PostedLabel                                string `json:"posted_label"`
					Applicants                                 *int
				} `json:"meta"`
				Log []store.StatusEntry `json:"status_log"`
			}
			if err := json.Unmarshal([]byte(result.Content[0].(*sdk.TextContent).Text), &got); err != nil {
				t.Fatal(err)
			}
			m := got.Meta
			if m.Title != "Engineer" || m.Company != "Fern Systems" || m.Track != "SWE" || m.URL != "https://example.org/fern" || m.Source != "greenhouse" || m.Posted != "2026-09-04" || m.PostedLabel != "20d ago" || m.Applicants == nil || *m.Applicants != 0 {
				t.Fatalf("imported Lead: %+v", m)
			}
			return got.Log
		}
		before := history()
		if len(before) != 2 || before[0] != (store.StatusEntry{Status: "Lead", At: "2026-09-24", Approx: true}) || before[1].Status != "Dismissed" {
			t.Fatalf("after dismissal: %+v", before)
		}
		call("move_application", map[string]any{"id": restartID, "status": "Lead"})
		if after := history(); len(after) != 3 || after[0] != before[0] || after[1] != before[1] || after[2].Status != "Lead" {
			t.Fatalf("after restore: %+v", after)
		}
	})
	t.Run("Desktop sees restored Lead", func(t *testing.T) {
		m := desktop(t)
		says(t, m.get("/leads"), "Fern Systems")
		stale := form("fern", "seen", "SWE%2Ffern=Dismissed", "to", "Draft")
		says(t, m.post("/move", stale), "Not moved · changed to Lead elsewhere")
		says(t, m.get("/leads"), "Fern Systems")
	})
}

func migratedStore(t *testing.T, root string) *store.Store {
	t.Helper()
	s, closeDB, err := store.OpenApplications(root)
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

func TestApplicationsRestart(t *testing.T) {
	root := restartWorkspace(t)
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, restartMeta), "invalid legacy data\n")
	checkWorkspaceRestart(t, func(t *testing.T) *store.Store { return migratedStore(t, root) })
}

func TestOpenApplicationsUpgradesCoverLetterRequirement(t *testing.T) {
	root := restartWorkspace(t)
	meta := filepath.Join(root, restartMeta)
	original := restartFile(t, root, restartMeta)
	put(t, meta, original+"resume_only: true\n")
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("ALTER TABLE applications DROP COLUMN cover_letter_requirement"); err != nil {
		t.Fatal(err)
	}
	put(t, meta, "retired metadata\n")

	args := map[string]any{"id": restartID}
	read := func(call func(string, map[string]any) *sdk.CallToolResult, want string) any {
		t.Helper()
		got := call("get_application", args).StructuredContent.(map[string]any)
		if requirement := got["meta"].(map[string]any)["cover_letter_requirement"]; requirement != want {
			t.Fatalf("Cover letter requirement = %v, want %q", requirement, want)
		}
		return got["status_log"]
	}
	call := restartClient(t, migratedStore(t, root))
	history := read(call, "omitted")
	wantHistory := []any{map[string]any{"status": "Lead", "at": "2026-09-24", "approx": true}}
	if !reflect.DeepEqual(history, wantHistory) {
		t.Fatalf("imported Status history = %#v, want %#v", history, wantHistory)
	}
	call("update_application", map[string]any{"id": restartID, "fields": map[string]any{"cover_letter_requirement": "requested"}})
	if got := read(restartClient(t, migratedStore(t, root)), "requested"); !reflect.DeepEqual(got, history) {
		t.Fatalf("reopened Status history = %#v, want %#v", got, history)
	}
}

func restartClient(t *testing.T, ws *store.Store) func(string, map[string]any) *sdk.CallToolResult {
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server, err := mcp.NewServer("test", mcp.Tools(ws, func() int { return 14 })).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	call := func(name string, args map[string]any) *sdk.CallToolResult {
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatalf("%s failed: %v", name, result.Content)
		}
		return result
	}
	return call
}

func TestApplicationsArchive(t *testing.T) {
	root := restartWorkspace(t)
	dir := filepath.Join(root, "jobs/_archive/old")
	contact := strings.TrimSpace(restartFile(t, "../../../fixtures/application-edits", "archived-contact.txt"))
	writeFile(t, filepath.Join(dir, "meta.yml"), strings.Replace(draftMeta, "Fern Systems", "Old Systems", 1)+"contact: "+contact+"\n")
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "meta.yml"), "invalid\n")
	ws := migratedStore(t, root)
	desktop := signedInMover(t, startWithStore(t, ws), root)
	says(t, desktop.get("/record/ad?app=_archive%2Fold"), "Old Systems")
	result := restartClient(t, migratedStore(t, root))("get_application", map[string]any{"id": "_archive/old"})
	says(t, result.Content[0].(*sdk.TextContent).Text, contact)
	if err := ws.Patch(dir, map[string]string{"title": "Changed"}); err == nil {
		t.Fatal("edited archive")
	}
	apps, err := ws.Scan()
	if err != nil || len(apps) != 1 || apps[0].Company != "Fern Systems" {
		t.Fatalf("active list: %v %v", apps, err)
	}
}

func TestApplicationsEdit(t *testing.T) {
	root := restartWorkspace(t)
	dir := filepath.Join(root, "jobs", restartID)
	meta := restartFile(t, root, restartMeta) + restartFile(t, "../../../fixtures/application-edits", "contact-update.yml")
	put(t, filepath.Join(dir, "meta.yml"), meta)
	put(t, filepath.Join(dir, "jd.md"), "Old ad\n")
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
	ad := strings.Repeat("Different job description. ", 12)
	out := m.edit("fern").set("title", "Staff Engineer", "jd", ad).person(1, "name", "Alex").save()
	check := func(title, name, jd string) {
		t.Helper()
		ws := migratedStore(t, root)
		a, err := ws.Rescan(dir)
		if err != nil || a == nil || a.Title != title || len(a.Contacts) != 2 || a.Contacts[0].Name != "Sam" || a.Contacts[1].Name != name || a.NextStep == nil || a.NextStep.What != "Chat" || a.PayMin == nil || *a.PayMin != 110.25 {
			t.Fatalf("record %+v %v", a, err)
		}
		if got := restartFile(t, dir, "jd.md"); strings.TrimSpace(got) != strings.TrimSpace(jd) {
			t.Fatal("wrong ad")
		}
		if restartFile(t, root, restartMeta) != meta {
			t.Fatal("changed original metadata")
		}
	}
	check("Staff Engineer", "Alex", ad)
	matches, err := migratedStore(t, root).LikelyDuplicates("Other", "", "Other", ad, "")
	if err != nil || len(matches) != 1 || matches[0].Folder != dir {
		t.Fatalf("duplicate matches: %v %v", matches, err)
	}
	says(t, m.undo(out), "Undone · Fern Systems · Edited")
	check("Engineer", "Kim", "Old ad")
}

func TestApplicationsSent(t *testing.T) {
	root := restartWorkspace(t)
	dir := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(dir, "meta.yml"), restartFile(t, root, restartMeta)+"  - {status: Applied, at: 2026-10-01}\n")
	const original = "submitted copy\n"
	writeFile(t, filepath.Join(dir, "sent/resume.md"), original)
	writeFile(t, filepath.Join(dir, "sent/out/Resume.pdf"), "%PDF-1.7\x00\xff")
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	ws := migratedStore(t, root)
	if err := ws.Patch(dir, map[string]string{"title": "New title"}); err != nil {
		t.Fatal(err)
	}
	reopened := migratedStore(t, root)
	packet, err := reopened.SentCopy(dir)
	if err != nil || packet == nil || len(packet.Files) != 2 {
		t.Fatalf("packet: %+v %v", packet, err)
	}
	if restartFile(t, dir, "sent/out/Resume.pdf") != "%PDF-1.7\x00\xff" || restartFile(t, dir, "sent/resume.md") != original {
		t.Fatal("sent bytes changed")
	}
	put(t, filepath.Join(dir, "sent/resume.md"), "different copy\n")
	if _, err := reopened.ReadText(dir, "sent/resume.md"); err == nil {
		t.Fatal("served a replaced sent file")
	}
}

func TestApplicationsIncomplete(t *testing.T) {
	for name, extra := range map[string]string{
		"invalid":          "  - {status: Invalid, at: 2026-10-01}\n",
		"unknown":          "custom: kept\n",
		"nested":           "contacts:\n  - {name: Sam, nickname: S}\n",
		"duplicate nested": "next_step: {custom: x, custom: y}\n",
		"bad date":         "followed_up: never\n",
		"missing sent":     "", "track": "", "missing history": "",
	} {
		t.Run(name, func(t *testing.T) {
			root := restartWorkspace(t)
			dir := filepath.Join(root, "jobs/_archive/broken")
			meta := restartFile(t, root, restartMeta) + extra
			switch name {
			case "missing sent":
				writeFile(t, filepath.Join(dir, "sent/manifest.yml"), "schema: 1\nat: 2026-10-01\nfiles:\n  - {path: resume.md, bytes: 10}\n")
			case "track":
				meta = strings.Replace(meta, "SWE", "Other", 1)
			case "missing history":
				meta, _, _ = strings.Cut(meta, "status_log:")
			}
			writeFile(t, filepath.Join(dir, "meta.yml"), meta)
			if err := store.MigrateApplications(root); err == nil || !strings.Contains(err.Error(), "broken") {
				t.Fatalf("import: %v", err)
			} else if strings.Contains(err.Error(), "custom") || strings.Contains(err.Error(), "nickname") || strings.Contains(err.Error(), "Other") {
				t.Fatal("migration exposed a private field or Track")
			}
			if _, closeDB, err := store.OpenApplications(root); err == nil {
				closeDB()
				t.Fatal("opened incomplete import")
			}
			if restartFile(t, dir, "meta.yml") != meta {
				t.Fatal("changed original")
			}
		})
	}
}

func TestApplicationsCapture(t *testing.T) {
	root := restartWorkspace(t)
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	ws := migratedStore(t, root)
	now := time.Now()
	folder, err := ws.Create(store.CreateFields{Title: "Developer", Company: "Next", Track: "SWE"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = ws.ReplaceJD(folder, "Ad text", "full"); err != nil {
		t.Fatal(err)
	}
	if _, err = ws.Move(folder, "Applied", now); err != nil {
		t.Fatal(err)
	}
	check := func() {
		got, err := migratedStore(t, root).ReadText(folder, "sent/jd.md")
		if err != nil || strings.TrimSpace(string(got)) != "Ad text" {
			t.Fatalf("sent ad: %s %v", got, err)
		}
	}
	check()
	if _, err = ws.SetAsideSent(folder, now); err != nil {
		t.Fatal(err)
	}
	if err = ws.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err = os.Stat(filepath.Join(folder, "meta.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new legacy file: %v", err)
	}
}

func TestApplicationsDismissed(t *testing.T) {
	root := restartWorkspace(t)
	dir := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(dir, "meta.yml"), restartFile(t, root, restartMeta)+"  - {status: Dismissed, at: 2026-10-01}\nfilter_reason: expired\n")
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	ws := migratedStore(t, root)
	matches, err := ws.LikelyDuplicates("Fern Systems Ltd", "", "Engineer", "", "")
	if err != nil || len(matches) != 1 || !matches[0].Filtered() {
		t.Fatalf("matches: %v %v", matches, err)
	}
	if _, err = ws.AppendStatus(dir, "Lead", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(dir, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	apps, err := migratedStore(t, root).Scan()
	if err != nil || len(apps) != 1 || !apps[0].FilterOverruled || len(apps[0].StatusLog) != 3 {
		t.Fatalf("lost record: %v %v", apps, err)
	}
}

func TestApplicationsRelocated(t *testing.T) {
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["Platform","SWE"]}`)
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "rolecall.sqlite"))
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("database must be private: %v %v", info, err)
	}
	ws, closeDB, err := store.OpenApplications(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = ws.Patch(filepath.Join(root, "jobs", restartID), map[string]string{"track": "Platform"}); err != nil {
		t.Fatal(err)
	}
	if err = closeDB(); err != nil {
		t.Fatal(err)
	}
	moved := t.TempDir()
	if err = os.CopyFS(moved, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	ws = migratedStore(t, moved)
	dir, err := ws.ResolveApplicationID(restartID)
	if err != nil || dir != filepath.Join(moved, "jobs", restartID) {
		t.Fatalf("identity: %q %v", dir, err)
	}
	count, err := ws.TrackUse("Platform")
	if err != nil || count != 1 {
		t.Fatalf("Track count: %d %v", count, err)
	}
}

func TestApplicationsBadIdentity(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("backslash is a path separator")
	}
	root := restartWorkspace(t)
	writeFile(t, filepath.Join(root, "jobs/SWE/bad\\name/meta.yml"), draftMeta)
	if err := store.MigrateApplications(root); err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("unaddressable identity: %v", err)
	}
}

func TestMigrationKeepsTrackOrderErrorPrivate(t *testing.T) {
	root := restartWorkspace(t)
	path := filepath.Join(root, "workspace.json")
	put(t, path, `{"tracks":["SWE","PrivateTrack"]}`)
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
	put(t, path, `{"tracks":["PrivateTrack","SWE"]}`)
	if err := store.MigrateApplications(root); err == nil || strings.Contains(err.Error(), "PrivateTrack") {
		t.Fatal("expected a migration refusal without the private Track name")
	}
}
