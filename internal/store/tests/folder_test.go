package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestFolderDocuments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, resume      string
		only, pdf, letter bool
		want              string
	}{
		{"none", " \n", false, false, false, ""}, {"written", "draft", false, false, false, "Written"}, {"partial", "draft", false, true, false, "Written"}, {"ready", "", false, true, true, "Ready"}, {"resume only", "", true, true, false, "Ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "jobs/SWE/fern")
			if tc.only {
				f, _ := os.OpenFile(filepath.Join(dir, "meta.yml"), os.O_APPEND|os.O_WRONLY, 0600)
				f.WriteString("resume_only: true\n")
				f.Close()
			}
			os.WriteFile(filepath.Join(dir, "resume.md"), []byte(tc.resume), 0600)
			os.Mkdir(filepath.Join(dir, "out"), 0700)
			if tc.pdf {
				os.WriteFile(filepath.Join(dir, "out/Owner Resume Role.pdf"), nil, 0600)
			}
			if tc.letter {
				os.WriteFile(filepath.Join(dir, "out/Owner Role Cover Letter.pdf"), nil, 0600)
			}
			s := openWorkspace(t, root)
			app, err := s.Rescan(dir)
			if err != nil {
				t.Fatal(err)
			}
			if app.Documents != tc.want {
				t.Fatalf("got %q want %q", app.Documents, tc.want)
			}
		})
	}
}

// openRefused imports a Workspace holding only this workspace.json and returns the error the
// import gives; it fails the test if the folder is imported.
func openRefused(t *testing.T, text string) (root string, err error) {
	t.Helper()
	root = workspaceRoot(t)
	writeText(t, filepath.Join(root, "workspace.json"), text)
	s, err := store.OpenWorkspace(root)
	if err == nil {
		_ = s.Close()
		t.Fatalf("imported %s", text)
	}
	t.Cleanup(func() { _ = s.Close() })
	return root, err
}

// TestLegacyTracksErrorNamesThePathWithoutValues covers the reader, which names the file too.
func TestImportOfAMalformedWorkspaceFileQuotesNoValues(t *testing.T) {
	t.Parallel()
	const sentinel = "PRIVATE_WORKSPACE_SENTINEL"
	root, err := openRefused(t, `{"tracks":["`+sentinel+`"],}`)
	if strings.Contains(err.Error(), sentinel) {
		t.Fatalf("error quotes a value from the file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "workspace.json")); err != nil {
		t.Fatalf("the refused file is gone: %v", err)
	}
}

func TestWorkspaceReads(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, "../../../fixtures/workspace")
	s := openWorkspace(t, root)
	tracks, err := s.Tracks()
	if err != nil || len(tracks) != 2 || tracks[0] != "SWE" || tracks[1] != "Platform" {
		t.Fatalf("tracks: %v %v", tracks, err)
	}
	none, err := settingsStore(t, `{"gates":{}}`).Tracks()
	if err != nil || len(none) != 0 {
		t.Fatalf("no tracks: %v %v", none, err)
	}
	dir := filepath.Join(root, "jobs/SWE/fern")
	os.WriteFile(filepath.Join(dir, "resume.md"), []byte("draft"), 0600)
	a, err := s.Rescan(dir)
	if err != nil || a == nil || a.Documents != "Written" {
		t.Fatalf("rescan: %v %v", a, err)
	}
	os.Remove(filepath.Join(dir, "resume.md"))
	a, err = s.Rescan(dir)
	if err != nil || a.Documents != "" {
		t.Fatalf("removed document: %v %v", a, err)
	}
	for _, name := range []string{"fern", "orbit"} {
		if err := s.Patch(filepath.Join(root, "jobs/SWE", name), map[string]string{"url": "https://example.test/role"}); err != nil {
			t.Fatal(err)
		}
	}
	matches, err := s.FindByURL("https://example.test/role")
	if err != nil || len(matches) != 2 {
		t.Fatalf("matches: %v %v", matches, err)
	}
	matches, err = s.FindByURL("https://example.test/shared")
	if err != nil || len(matches) != 6 {
		t.Fatalf("all Statuses: %v %v", matches, err)
	}
}

// The import refuses a Workspace written by a newer Rolecall.
func TestNewerWorkspaceSchemaIsRejectedWithUpgradeGuidance(t *testing.T) {
	t.Parallel()
	if _, err := openRefused(t, `{"schema":2,"tracks":[]}`); !strings.Contains(err.Error(), "upgrade rolecall") {
		t.Fatalf("newer schema should be rejected with upgrade guidance: %v", err)
	}
}

func TestNullWorkspaceSchemaIsRejected(t *testing.T) {
	t.Parallel()
	if _, err := openRefused(t, `{"schema":null}`); !strings.Contains(err.Error(), "invalid Workspace schema") {
		t.Fatalf("null schema should be rejected: %v", err)
	}
}

func TestDocumentText(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"resume.md", "cover-letter.md", "gaps.md"} {
		for _, content := range []string{"absent", "", " \n\t", "Written text"} {
			t.Run(name+"/"+content, func(t *testing.T) {
				root := t.TempDir()
				if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(root, "jobs/SWE/fern")
				if content != "absent" {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
				s, err := store.OpenWorkspace(root)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Close() })
				a, err := s.Rescan(dir)
				if err != nil {
					t.Fatal(err)
				}
				present := map[string]bool{"resume.md": a.HasResume, "cover-letter.md": a.HasCoverLetter, "gaps.md": a.HasGaps}
				text := map[string]bool{"resume.md": a.ResumeHasText, "cover-letter.md": a.CoverLetterHasText, "gaps.md": a.GapsHasText}
				if present[name] != (content != "absent") || text[name] != (content == "Written text") {
					t.Fatalf("presence=%v text=%v", present[name], text[name])
				}
			})
		}
	}
}
