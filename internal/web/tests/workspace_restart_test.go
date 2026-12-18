package web_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		clientSide, serverSide := sdk.NewInMemoryTransports()
		server, err := mcp.NewServer("test", mcp.Tools(open(t), func() int { return 14 })).Connect(t.Context(), serverSide, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), clientSide, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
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
