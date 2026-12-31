package mcp_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type importedRow struct {
	Reason string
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
	t.Parallel()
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

func TestHistoricalImportIsExemptFromLaterTitleRules(t *testing.T) {
	t.Parallel()
	session, root := blankWorkspace(t, `{"tracks":["SWE"]}`)
	const title = "Lead Quality Analyst"
	imported := importRows(t, session, true, map[string]any{
		"title": title, "company": "Paper Kite", "track": "SWE", "status": "Draft", "notes": "Owner's historical note.",
	})
	if len(imported) != 1 || imported[0].Action != "created" {
		t.Fatalf("import = %+v", imported)
	}
	id := imported[0].ID
	before := recordText(t, root, id)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.SetSearchRule(store.RuleExcludeTitles, "Lead"); err != nil {
		t.Fatal(err)
	}
	out := decode[applyRulesOut](t, callTool(t, session, "apply_rules", map[string]any{"ids": []string{id}, "include_drafts": true}))
	if len(out.Dismissed) != 0 || recordText(t, root, id) != before {
		t.Fatalf("new title rule changed a historical record: %+v", out)
	}
}

func TestImportDuplicateDecisionsMatchSavedApplications(t *testing.T) {
	t.Parallel()
	first := map[string]any{
		"title": "Quality Analyst (Contract)", "company": "Paper Kite Pty Ltd", "track": "SWE",
		"url": "https://example.test/job/123?utm_source=tracker",
	}
	tests := []struct {
		name string
		aURL string
		row  map[string]any
		want string
	}{
		{"employer and title", "", map[string]any{"title": "The Quality Analyst", "company": "Paper Kite", "track": "SWE"}, "skip"},
		{"ad URL", "", map[string]any{"title": "Different title", "company": "Other Co", "track": "SWE", "url": "https://example.test/job/123"}, "skip"},
		{"shared search URL", "https://www.seek.com.au/jobs?keywords=engineer", map[string]any{"title": "Different title", "company": "Other Co", "track": "SWE", "url": "https://www.seek.com.au/jobs?keywords=engineer"}, "create"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			session, _ := workspaceCopy(t)
			seed := maps.Clone(first)
			if tc.aURL != "" {
				seed["url"] = tc.aURL
			}
			during := importRows(t, session, false, seed, tc.row)
			saved := importRows(t, session, true, seed)
			after := importRows(t, session, false, tc.row)
			if during[0].Action != "create" || saved[0].Action != "created" ||
				during[1].Action != tc.want || after[0].Action != tc.want {
				t.Fatalf("in the batch %+v, saved %+v, after saving %+v, want %q", during, saved, after, tc.want)
			}
		})
	}
}

func TestImportRefusesUnmappedStatusBeforeWriting(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	session, root := workspaceCopy(t)
	report := "# Sweep candidates\n\nAn ad.\n"
	write(t, inJobs(root, "sweep-candidates.md"), report)
	// The catalogue is in SQLite, and reads back as the fixture's roles.json holds it.
	var want, got any
	if err := json.Unmarshal([]byte(read(t, filepath.Join(fixtures, "jobs", "roles.json"))), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(readResource(t, session, "rolecall://search/roles")), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("role catalogue = %v, want %v", got, want)
	}
	if got := readResource(t, session, "rolecall://search/sweep-report"); got != report {
		t.Errorf("Sweep report = %q", got)
	}
}

func TestSearchResourcesRefuseLinkedFiles(t *testing.T) {
	t.Parallel()
	root := blankRoot(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	if err := os.Mkdir(inJobs(root), 0o700); err != nil {
		t.Fatal(err)
	}
	session := newSession(t, s, "")
	outside := filepath.Join(t.TempDir(), "outside")
	write(t, outside, "Outside the Workspace")
	// The role catalogue is in SQLite, so only the Sweep report is a file to link.
	for file, uri := range map[string]string{
		"sweep-candidates.md": "rolecall://search/sweep-report",
	} {
		if err := os.Symlink(outside, inJobs(root, file)); err != nil {
			t.Fatal(err)
		}
		_, err := session.ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
		wantResourceErrorCode(t, err, "refused")
	}
}

// A Sweep writes its report into jobs/, so it refuses one that is a link. A Workspace that
// holds a symlink cannot be imported, so jobs/ is linked after the import.
func TestSweepRefusesALinkedJobsFolder(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, nil, nil) // refused before fetching
	root := blankRoot(t)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	if err := os.Symlink(t.TempDir(), inJobs(root)); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	got := failureOf(t, callTool(t, sweepSession(t, root, pluginDir(t), web), "run_sweep", nil))
	if got.Code != mcp.Refused {
		t.Fatalf("run_sweep failure = %+v, want refused", got)
	}
}

func TestImportTracksAcceptedRowsAndChecksAgainOnConfirmation(t *testing.T) {
	s := fixtureStore(t)
	session := newSession(t, s, "")
	row := map[string]any{"title": "Analyst", "company": "Paper Kite", "track": "SWE", "url": "https://example.test/post/42"}
	override := maps.Clone(row)
	override["allow_duplicate"] = true
	preview := importRows(t, session, false, override, row)
	if preview[0].Action != "create" || preview[1].Reason != "likely duplicate of an earlier row" {
		t.Fatalf("preview: %+v", preview)
	}
	first := importRows(t, session, true, row, override, row)
	if first[0].Action != "created" || first[1].Action != "created" || first[2].Reason != "likely duplicate of "+first[0].ID {
		t.Fatalf("confirm: %+v", first)
	}
	again := importRows(t, session, true, row)
	if again[0].Reason != "likely duplicate of "+first[0].ID {
		t.Fatalf("retry: %+v", again)
	}
}
