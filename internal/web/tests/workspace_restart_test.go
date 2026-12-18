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

func TestWorkspaceRestart(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	put(t, filepath.Join(root, "jobs", "SWE", "fern", "meta.yml"), "schema: 1\ntitle: Engineer\ncompany: Fern Systems\ntrack: SWE\nurl: https://example.org/fern\nsource: greenhouse\nposted: 2026-09-04\nposted_label: 20d ago\napplicants: 0\nstatus_log:\n  - {status: Lead, at: 2026-09-24, approx: true}\n")
	meta := filepath.Join(root, "jobs", "SWE", "fern", "meta.yml")
	original, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreviewLead(root, "SWE/fern", root); err == nil {
		t.Fatal("created preview in source")
	}
	dest, err := store.PreviewLead(root, "SWE/fern", t.TempDir())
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
	if _, err := os.Lstat(filepath.Join(dest, "jobs", "SWE", "fern", "meta.yml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview metadata file: %v", err)
	}
	if got, err := os.ReadFile(meta); err != nil || string(got) != string(original) {
		t.Fatalf("original Lead changed: %v", err)
	}
}

func TestFailedLeadPreview(t *testing.T) {
	root, parent := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	meta := filepath.Join(root, "jobs", "SWE", "fern", "meta.yml")
	const record = "schema: 1\ntitle: Engineer\ncompany: Fern Systems\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-09-24}\n"
	put(t, meta, "custom: retained\n"+record)
	if _, err := store.PreviewLead(root, "SWE/fern", parent); err == nil || !strings.Contains(err.Error(), "custom") {
		t.Fatalf("unsupported field: %v", err)
	}
	put(t, meta, strings.Replace(record, "Fern Systems", "", 1))
	if dest, err := store.PreviewLead(root, "SWE/fern", parent); err == nil || dest != "" {
		t.Fatalf("invalid import returned %q, %v", dest, err)
	}
	dirs, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if _, closeDB, err := store.OpenLeadPreview(filepath.Join(parent, dir.Name())); err == nil {
			closeDB()
			t.Fatal("opened incomplete preview")
		}
	}
	put(t, meta, record)
	if _, err := store.PreviewLead(root, "SWE/fern", parent); err != nil {
		t.Fatal(err)
	}
}

func checkWorkspaceRestart(t *testing.T, open func(*testing.T) *store.Store) {
	const id = "SWE/fern"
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
			result := call("get_application", map[string]any{"id": id})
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
		call("move_application", map[string]any{"id": id, "status": "Lead"})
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
