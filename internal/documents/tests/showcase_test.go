package documents_test

// The showcase Workspace's documents still pass the build gates. A Profile edit or a
// tightened gate that would make the build refuse one of its resumes, letters or its CV
// fails here, so the checked-in PDFs cannot drift from a rebuild. This is the Go
// replacement for plugin/tests/test_showcase.py.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func showcaseGates(t *testing.T) (documents.Gates, *store.Store, string) {
	t.Helper()
	root, err := filepath.Abs("../../../examples/workspace")
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	master := readFile(t, filepath.Join(root, "profile", "master-profile.md"))
	projects := readFile(t, filepath.Join(root, "profile", "projects.md"))
	style := readFile(t, filepath.Join(plugin, "styles", "au.md"))
	settings, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	g := documents.Gates{
		Profile: documents.Profile{Master: master, Projects: projects},
		Limits:  documents.LimitsFrom(settings),
		Style:   style,
	}
	return g, s, root
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestShowcaseDocumentsPassTheGates(t *testing.T) {
	g, s, _ := showcaseGates(t)
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	written := 0
	for _, a := range apps {
		if a.Malformed != nil || !a.ResumeHasText {
			continue
		}
		written++
		headline := g.Profile.Headline(a.Track)
		jd := readFile(t, filepath.Join(a.Folder, "jd.md"))
		if _, err := g.CheckResume(readFile(t, filepath.Join(a.Folder, "resume.md")), headline, jd); err != nil {
			t.Errorf("%s/resume.md: %v", a.Folder, err)
		}
		if a.CoverLetterHasText {
			if _, err := g.CheckLetter(readFile(t, filepath.Join(a.Folder, "cover-letter.md")), a.Company); err != nil {
				t.Errorf("%s/cover-letter.md: %v", a.Folder, err)
			}
		}
	}
	if written < 8 {
		t.Errorf("showcase has %d written Applications, want at least 8", written)
	}
}

func TestShowcaseCVPassesTheGates(t *testing.T) {
	g, _, root := showcaseGates(t)
	text := readFile(t, filepath.Join(root, "cv", "general.md"))
	if _, err := g.CheckCV("cv/general.md", text); err != nil {
		t.Errorf("cv/general.md: %v", err)
	}
	if !strings.Contains(text, "## Key Skills") {
		t.Error("the showcase CV has no Key Skills block")
	}
}
