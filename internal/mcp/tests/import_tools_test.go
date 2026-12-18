package mcp_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type importedRow struct {
	Action string
	ID     string
	Status string
}

func importRows(t *testing.T, session *sdk.ClientSession, confirm bool, rows ...map[string]any) []importedRow {
	t.Helper()
	args := map[string]any{"rows": rows, "confirm": confirm}
	return decode[struct{ Results []importedRow }](t, callTool(t, session, "import_applications", args)).Results
}

func TestImportPreviewsAndPreservesHistoricalApplication(t *testing.T) {
	session, root := workspaceCopy(t)
	row := map[string]any{
		"title": "Quality Analyst", "company": "Paper Kite", "track": "SWE",
		"status": "Interviewing", "date_applied": "2026-08-21", "notes": "First round complete.\n",
	}
	duplicate := maps.Clone(row)
	duplicate["company"] = "Paper Kite Pty Ltd"
	missingTitle := map[string]any{"title": "", "company": "Paper Kite", "track": "SWE"}

	before := tree(t, root)
	preview := importRows(t, session, false, row, duplicate, missingTitle)
	if len(preview) != 3 || preview[0].Action != "create" || preview[1].Action != "skip" || preview[2].Action != "skip" || !maps.Equal(tree(t, root), before) {
		t.Fatalf("invalid or mutating preview: %+v", preview)
	}

	imported := importRows(t, session, true, row, duplicate, missingTitle)
	if len(imported) != 3 || imported[0].Action != "created" || imported[1].Action != "skip" || imported[2].Action != "skip" {
		t.Fatalf("unexpected import: %+v", imported)
	}
	id := imported[0].ID
	got := decode[struct {
		StatusLog []struct {
			Status, At string
			Approx     bool
		} `json:"status_log"`
		Inputs struct{ JD bool }
	}](t, callTool(t, session, "get_application", map[string]any{"id": id}))
	if got.Inputs.JD || len(got.StatusLog) != 2 {
		t.Fatalf("expected two historical entries and no ad: %+v", got)
	}
	for i, want := range []string{"Applied", "Interviewing"} {
		entry := got.StatusLog[i]
		if entry.Status != want || entry.At != "2026-08-21" || !entry.Approx {
			t.Errorf("history entry %d: %+v", i, entry)
		}
	}
	notes := decode[struct{ Text string }](t, callTool(t, session, "read_application_file", map[string]any{"id": id, "file": "notes"}))
	if notes.Text != row["notes"] {
		t.Errorf("notes = %q", notes.Text)
	}
	if _, err := os.Stat(inJobs(root, id, "sent")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("historical import left a sent packet or unexpected error: %v", err)
	}
	retry := importRows(t, session, true, row)
	if len(retry) != 1 || retry[0].Action != "skip" {
		t.Fatalf("retry created another Application: %+v", retry)
	}
}

func TestImportRefusesUnmappedStatusBeforeWriting(t *testing.T) {
	session, root := workspaceCopy(t)
	before := tree(t, root)
	rows := []map[string]any{
		{"title": "Analyst", "company": "Paper Kite", "track": "SWE"},
		{"title": "Designer", "company": "Paper Kite", "track": "SWE", "status": "Ghosted"},
	}
	result := callTool(t, session, "import_applications", map[string]any{"rows": rows, "confirm": true})
	if !result.IsError || !maps.Equal(tree(t, root), before) {
		t.Fatal("import did not refuse all rows before writing")
	}
}

func TestSearchGuidanceReadsMCPResources(t *testing.T) {
	session, root := workspaceCopy(t)
	catalogue := `{"roles":[]}`
	report := "# Sweep candidates\n\nAn ad.\n"
	write(t, inJobs(root, "roles.json"), catalogue)
	write(t, inJobs(root, "sweep-candidates.md"), report)
	if got := readResource(t, session, "rolecall://search/roles"); got != catalogue {
		t.Errorf("role catalogue = %q", got)
	}
	if got := readResource(t, session, "rolecall://search/sweep-report"); got != report {
		t.Errorf("Sweep report = %q", got)
	}
}

func TestSearchResourcesRefuseLinkedFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(inJobs(root), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	session := newSession(t, s, "")
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, outside, "Outside the Workspace")
	for file, uri := range map[string]string{
		"roles.json":          "rolecall://search/roles",
		"sweep-candidates.md": "rolecall://search/sweep-report",
	} {
		if err := os.Symlink(outside, inJobs(root, file)); err != nil {
			t.Fatal(err)
		}
		_, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
		wantResourceErrorCode(t, err, "refused")
	}
}
