package mcp_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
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
	t.Parallel()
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

func TestSweepAndMCPResourceRefuseLinkedCatalogue(t *testing.T) {
	t.Parallel()
	web := serveRecorded(t, nil, nil) // refused before fetching
	const uri = "rolecall://search/roles"
	for _, linked := range []string{"file", "directory"} {
		t.Run(linked, func(t *testing.T) {
			root := t.TempDir()
			target := t.TempDir()
			write(t, filepath.Join(target, "roles.json"), `{"version":1,"roles":[]}`)
			from, to := inJobs(root), target
			if linked == "file" {
				if err := os.Mkdir(from, 0o700); err != nil {
					t.Fatal(err)
				}
				from, to = filepath.Join(from, "roles.json"), filepath.Join(to, "roles.json")
			}
			if err := os.Symlink(to, from); err != nil {
				t.Fatal(err)
			}
			s, err := store.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			_, err = newSession(t, s, "").ReadResource(t.Context(), &sdk.ReadResourceParams{URI: uri})
			wantResourceErrorCode(t, err, "refused")
			got := failureOf(t, callTool(t, sweepSession(t, root, pluginDir(t), web), "run_sweep", nil))
			if got.Code != mcp.Refused {
				t.Fatalf("run_sweep failure = %+v, want refused", got)
			}
		})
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
