package store_test

// A built PDF older than its document is out of date and keeps the Documents from Ready
// (SCHEMA.md, Documents state). Every file time is set here, never left to the clock.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestAPDFOlderThanItsDocumentIsOutOfDate(t *testing.T) {
	t.Parallel()
	built := time.Date(2026, time.October, 1, 9, 0, 0, 0, time.UTC)
	const resumePDF, letterPDF = "out/Owner Resume Role.pdf", "out/Owner Role Cover Letter.pdf"
	type file struct {
		text  string
		after time.Duration // when it was written, from built
	}
	current := func(changes map[string]file) map[string]file {
		files := map[string]file{
			"resume.md": {"resume", -time.Hour}, "cover-letter.md": {"letter", -time.Hour},
			resumePDF: {"pdf", 0}, letterPDF: {"pdf", 0},
		}
		for name, f := range changes {
			files[name] = f
		}
		return files
	}
	for name, tc := range map[string]struct {
		files          map[string]file
		resumeOnly     bool
		resume, letter bool // out of date
		documents      string
	}{
		"documents older than their PDFs": {files: current(nil), documents: store.DocsReady},
		"a resume rewritten after the build": {
			files: current(map[string]file{"resume.md": {"new", time.Minute}}), resume: true, documents: store.DocsWritten,
		},
		"a letter rewritten after the build": {
			files: current(map[string]file{"cover-letter.md": {"new", time.Minute}}), letter: true, documents: store.DocsWritten,
		},
		"equal times": {
			files: current(map[string]file{"resume.md": {"new", 0}, "cover-letter.md": {"new", 0}}), documents: store.DocsReady,
		},
		"a clone or copy, written one file after another": {
			files: current(map[string]file{"resume.md": {"new", 40 * time.Millisecond}}), documents: store.DocsReady,
		},
		"a coarse file clock, one step apart": {
			files: current(map[string]file{"resume.md": {"new", 2 * time.Second}}), documents: store.DocsReady,
		},
		"past what the times can tell": {
			files: current(map[string]file{"resume.md": {"new", 3 * time.Second}}), resume: true, documents: store.DocsWritten,
		},
		"an older PDF of another name beside a current one": {
			files: current(map[string]file{"out/Owner Resume Old.pdf": {"pdf", -2 * time.Hour}}), documents: store.DocsReady,
		},
		"an emptied document": {
			files: current(map[string]file{"resume.md": {" \n", time.Minute}}), documents: store.DocsReady,
		},
		"a Resume only Application does not need its letter": {
			files: current(map[string]file{"cover-letter.md": {"new", time.Minute}}), resumeOnly: true, letter: true,
			documents: store.DocsReady,
		},
		"a PDF with no document beside it": {
			files: map[string]file{resumePDF: {"pdf", 0}, letterPDF: {"pdf", 0}}, documents: store.DocsReady,
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := workspaceRoot(t)
			folder := filepath.Join(root, "jobs", "SWE", "role")
			meta := "schema: 1\ntitle: Role\ncompany: Fictional Labs\ntrack: SWE\n"
			if tc.resumeOnly {
				meta += "resume_only: true\n"
			}
			put := func(path, text string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			put(filepath.Join(folder, "meta.yml"), meta+leadLog)
			for name, f := range tc.files {
				path := filepath.Join(folder, name)
				put(path, f.text)
				if err := os.Chtimes(path, built.Add(f.after), built.Add(f.after)); err != nil {
					t.Fatal(err)
				}
			}
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			a, err := s.Rescan(folder)
			if err != nil || a == nil {
				t.Fatal(a, err)
			}
			if a.ResumeOutOfDate != tc.resume || a.CoverLetterOutOfDate != tc.letter || a.Documents != tc.documents {
				t.Errorf("resume %v, letter %v, %q; want %v, %v, %q",
					a.ResumeOutOfDate, a.CoverLetterOutOfDate, a.Documents, tc.resume, tc.letter, tc.documents)
			}
			if !a.ResumeBuilt {
				t.Error("an out of date PDF is still a built one")
			}
		})
	}
}

// An attached PDF counts as the Document's PDF only while it is newer than the text beside it.
func TestAnAttachedPDFOlderThanItsDocumentIsNotReady(t *testing.T) {
	t.Parallel()
	attachedAt := time.Date(2026, time.October, 1, 9, 0, 0, 0, time.UTC)
	const pdf = "%PDF-1.7\nattached\n%%EOF"
	for name, tc := range map[string]struct {
		resumeAt, letterAt time.Time
		resume, letter     bool // ready
	}{
		"both texts older":       {attachedAt.Add(-time.Hour), attachedAt.Add(-time.Hour), true, true},
		"resume rewritten":       {attachedAt.Add(time.Hour), attachedAt.Add(-time.Hour), false, true},
		"cover letter rewritten": {attachedAt.Add(-time.Hour), attachedAt.Add(time.Hour), true, false},
	} {
		t.Run(name, func(t *testing.T) {
			root, folder := sentWorkspace(t, map[string]string{
				"resume.md": "resume", "cover-letter.md": "letter", "jd.md": "jd",
				"attached/resume/Resume.pdf": pdf, "attached/cover-letter/Letter.pdf": pdf,
			})
			for file, at := range map[string]time.Time{
				"resume.md": tc.resumeAt, "cover-letter.md": tc.letterAt,
				"attached/resume/Resume.pdf": attachedAt, "attached/cover-letter/Letter.pdf": attachedAt,
			} {
				if err := os.Chtimes(filepath.Join(folder, file), at, at); err != nil {
					t.Fatal(err)
				}
			}
			a, err := openWorkspace(t, root).Rescan(folder)
			if err != nil {
				t.Fatal(err)
			}
			if a.ResumePDFReady() != tc.resume || a.CoverLetterPDFReady() != tc.letter {
				t.Errorf("ready = resume %v, letter %v; want %v, %v", a.ResumePDFReady(), a.CoverLetterPDFReady(), tc.resume, tc.letter)
			}
		})
	}
}
