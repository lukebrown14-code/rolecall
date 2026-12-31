package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// Doctor reads a Workspace that has not been imported yet, so these tests use store.Open on
// the old files: each problem must be reported in the file that has it.

// legacyStore reads a copy of the fixture Workspace without importing it. prepare changes
// the copy first.
func legacyStore(t *testing.T, prepare func(root string)) *store.Store {
	t.Helper()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(root)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// legacySettings is legacyStore with text as its workspace.json.
func legacySettings(t *testing.T, text string) *store.Store {
	t.Helper()
	return legacyStore(t, func(root string) { writeWorkspaceJSON(t, root, text) })
}

func TestLegacySettingsReportANewerSchema(t *testing.T) {
	t.Parallel()
	got, err := legacySettings(t, `{"schema":2,"tracks":["SWE"]}`).Settings()
	if err != nil {
		t.Fatal(err)
	}
	if !got.NewerSchema || got.Schema != 2 || got.Err == nil {
		t.Fatalf("settings = %+v", got)
	}
}

func TestLegacySettingsReportInvalidJSONWithoutFailing(t *testing.T) {
	t.Parallel()
	got, err := legacySettings(t, `{"tracks":`).Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Err == nil || !strings.Contains(got.Err.Error(), "unexpected end of JSON input") {
		t.Fatalf("Err = %v", got.Err)
	}
}

func TestLegacySettingsNameTheBrokenLineAndAreNotRewritten(t *testing.T) {
	t.Parallel()
	bad := "{\n  \"tracks\": [\"SWE\",],\n  \"schema\": 1\n}\n"
	s := legacySettings(t, bad)
	ws, rev, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	if ws.Err == nil || ws.ErrLine != 2 {
		t.Fatalf("Err = %v, ErrLine = %d; want an error on line 2", ws.Err, ws.ErrLine)
	}
	if !strings.HasSuffix(ws.Path, "workspace.json") {
		t.Fatalf("Path = %q", ws.Path)
	}
	if rev == "" {
		t.Fatal("a broken file still has a revision")
	}
	if err := s.Expect(rev).SetTracks([]string{"Data"}); !errors.Is(err, store.ErrNotImported) {
		t.Fatalf("err = %v, want ErrNotImported", err)
	}
	if got, _ := os.ReadFile(filepath.Join(s.Root(), "workspace.json")); string(got) != bad {
		t.Fatalf("the broken file was rewritten: %s", got)
	}
}

func TestLegacyTracksErrorNamesThePathWithoutValues(t *testing.T) {
	t.Parallel()
	const sentinel = "PRIVATE_WORKSPACE_SENTINEL"
	s := legacySettings(t, `{"tracks":["`+sentinel+`"],}`)
	_, err := s.Tracks()
	if err == nil || !strings.Contains(err.Error(), filepath.Join(s.Root(), "workspace.json")) || strings.Contains(err.Error(), sentinel) {
		t.Fatalf("error should name workspace path without quoting values: %v", err)
	}
}

func TestLegacyTracksRejectBlankDuplicateAndUntrimmedNames(t *testing.T) {
	t.Parallel()
	for list, want := range map[string]string{
		`["SWE","SWE"]`:    "Track SWE is listed twice",
		`["SWE","swe"]`:    "Track swe is listed twice",
		`["SWE",""]`:       "Track name is empty",
		`["SWE"," Data "]`: "has spaces around it",
		`["a/b"]`:          "cannot contain /",
		`["x\u001b[2J"]`:   "control character",
	} {
		_, err := legacySettings(t, `{"tracks":`+list+`}`).Tracks()
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "workspace.json: tracks:") {
			t.Fatalf("%s: %v, want %q", list, err, want)
		}
		if strings.Contains(err.Error(), "\x1b") {
			t.Fatalf("%q", err)
		}
	}
}

func TestLegacyRuleCheckReportsAWorkspaceFileThatIsNotJSON(t *testing.T) {
	t.Parallel()
	_, err := legacySettings(t, "{").CheckRules(sweepBlockers, checkDay)
	var parse *store.ParseError
	if !errors.As(err, &parse) {
		t.Fatalf("err = %v, want a ParseError", err)
	}
}

func TestLegacyScanMarksAnUnreadableFolderMalformed(t *testing.T) {
	t.Parallel()
	before, err := legacyStore(t, nil).Scan()
	if err != nil {
		t.Fatal(err)
	}
	s := legacyStore(t, func(root string) {
		mkdir(t, filepath.Join(root, "jobs", "SWE", "broken", "meta.yml")) // reads as EISDIR
	})
	after, err := s.Scan()
	if err != nil {
		t.Fatalf("Scan aborted: %v", err)
	}
	if len(after) != len(before)+1 {
		t.Fatalf("Scan = %d Applications, want %d", len(after), len(before)+1)
	}
	for _, a := range after {
		if filepath.Base(a.Folder) == "broken" {
			if a.Malformed == nil {
				t.Fatal("unreadable folder not Malformed")
			}
			return
		}
	}
	t.Fatal("the unreadable folder is missing from the scan")
}

func TestLegacyFormAnswersNameTheBrokenLine(t *testing.T) {
	t.Parallel()
	s := legacyStore(t, func(root string) {
		writeText(t, filepath.Join(root, "profile", "form-answers.yml"), "identity:\n  title: Mx\n  title: Dr\n")
	})
	got, err := s.FormAnswers()
	var bad *store.FormAnswersError
	if !errors.As(err, &bad) || bad.Line != 3 {
		t.Fatalf("err = %v, want a *FormAnswersError at line 3", err)
	}
	if !strings.HasPrefix(err.Error(), "profile/form-answers.yml:3: ") || strings.Contains(err.Error(), "Mx") {
		t.Errorf("err = %q, want the line named and no answer quoted", err)
	}
	if got.Answers != nil {
		t.Errorf("answers = %v, want none from a file that cannot be read", got.Answers)
	}
}

// A Profile file that links outside the Workspace is never read.
func TestLegacyProfileReadsRefuseALinkOutside(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "outside.md")
	writeText(t, outside, "PRIVATE_OUTSIDE_SENTINEL")
	s := legacyStore(t, func(root string) {
		for _, name := range []string{"form-answers.yml", "projects.md"} {
			path := filepath.Join(root, "profile", name)
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, path); err != nil {
				t.Fatal(err)
			}
		}
	})
	if _, err := s.FormAnswers(); !errors.Is(err, store.ErrOutsideWorkspace) {
		t.Errorf("FormAnswers err = %v, want ErrOutsideWorkspace", err)
	}
	if text, err := s.ProfileFileText("form-answers.yml"); !errors.Is(err, store.ErrOutsideWorkspace) || text != "" {
		t.Errorf("ProfileFileText = %q, %v; want ErrOutsideWorkspace", text, err)
	}
	if _, err := s.ReadProfileFile("projects.md"); !errors.Is(err, store.ErrLinked) {
		t.Errorf("ReadProfileFile err = %v, want ErrLinked", err)
	}
}
