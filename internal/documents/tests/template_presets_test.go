package documents_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestTemplatePresetsWithRealPDFs(t *testing.T) {
	for _, tool := range []string{"pandoc", "typst", "pdftotext"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping template test: %s not installed", tool)
		}
	}
	s, folder := templateWorkspace(t)
	writeTemplateFile(t, filepath.Join(folder, "resume.md"), templateResume()+
		strings.Repeat("- Built and maintained reliable services for internal customers across several teams.\n", 95))
	plugin := t.TempDir()
	if err := os.CopyFS(plugin, os.DirFS("../../../plugin")); err != nil {
		t.Fatal(err)
	}
	builder := documents.Builder{Store: s, Plugin: plugin}
	resume := filepath.Join(folder, "out", "Alex Quinn Resume Acme Developer.pdf")
	letter := filepath.Join(folder, "out", "Alex Quinn Acme Developer Cover Letter.pdf")

	buildResume := func(target *int) (float64, int, string) {
		t.Helper()
		result, err := builder.Application(t.Context(), folder, documents.Options{SkipURLCheck: true, ResumePageTarget: target})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.PDFs) != 2 {
			t.Fatalf("expected both PDFs, got %v", result.PDFs)
		}
		raw, err := exec.Command("pdftotext", resume, "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "KEY SKILLS") || !strings.Contains(string(raw), "infrastructure") {
			t.Fatal("expected readable Resume text")
		}
		return pdfWordWidth(t, resume, "infrastructure"), strings.Count(string(raw), "\f"), strings.Join(result.Notes, "\n")
	}
	save := func(preset string) {
		t.Helper()
		if err := s.SetTemplatePreset(preset); err != nil {
			t.Fatal(err)
		}
	}

	defaultWidth, defaultPages, notes := buildResume(nil)
	if defaultPages < 3 || !strings.Contains(notes, fmt.Sprintf("OVERFLOW: %d pages, Resume target is 2.", defaultPages)) {
		t.Fatalf("expected the default two-page warning for a %d-page Resume:\n%s", defaultPages, notes)
	}
	defaultLetterWidth := pdfWordWidth(t, letter, "services")
	save(store.TemplateLargeText)
	largeWidth, largePages, notes := buildResume(nil)
	largeLetterWidth := pdfWordWidth(t, letter, "services")
	if largeWidth <= defaultWidth || largeLetterWidth <= defaultLetterWidth {
		t.Fatalf("larger text did not grow: Resume %.2f → %.2f, Cover letter %.2f → %.2f",
			defaultWidth, largeWidth, defaultLetterWidth, largeLetterWidth)
	}
	if !strings.Contains(notes, fmt.Sprintf("OVERFLOW: %d pages, Resume target is 2.", largePages)) {
		t.Fatalf("expected larger text to retain the page warning:\n%s", notes)
	}
	overrideWidth, overridePages, notes := buildResume(&largePages)
	if overrideWidth != largeWidth || overridePages != largePages || strings.Contains(notes, "Resume target is") {
		t.Fatalf("one-off target changed the layout or kept the warning:\n%s", notes)
	}
	settings, err := s.Settings()
	if err != nil || settings.ResumePageTarget != 2 {
		t.Fatalf("one-off target changed stored settings: %+v, %v", settings, err)
	}

	// Make Typst fail on the second Document after the Resume has compiled.
	beforeResume, beforeLetter := readFile(t, resume), readFile(t, letter)
	letterTemplate := filepath.Join(plugin, "templates", "cover-letter.typ")
	shippedLetter := readFile(t, letterTemplate)
	writeTemplateFile(t, letterTemplate, shippedLetter+"\n#panic(\"deliberate template failure\")\n")
	_, err = builder.Application(t.Context(), folder, documents.Options{SkipURLCheck: true})
	if err == nil || !strings.Contains(err.Error(), "typst failed on cover-letter.md") {
		t.Fatalf("expected failed Cover letter compilation, got %v", err)
	}
	if readFile(t, resume) != beforeResume || readFile(t, letter) != beforeLetter {
		t.Fatal("failed build changed previous PDFs")
	}
	writeTemplateFile(t, letterTemplate, shippedLetter)

	save(store.TemplateDefault)
	resetWidth, resetPages, _ := buildResume(nil)
	if resetWidth != defaultWidth || resetPages != defaultPages || pdfWordWidth(t, letter, "services") != defaultLetterWidth {
		t.Fatal("reset did not restore the shipped typography and page count")
	}
	t.Logf("default and reset: %d pages, Resume word width %.2f pt, Cover letter word width %.2f pt",
		defaultPages, defaultWidth, defaultLetterWidth)
	t.Logf("larger text: %d pages, Resume word width %.2f pt, Cover letter word width %.2f pt",
		largePages, largeWidth, largeLetterWidth)
}

// Measure the same word in each PDF so the test observes the typography Typst rendered.
func pdfWordWidth(t *testing.T, pdf, word string) float64 {
	t.Helper()
	out, err := exec.Command("pdftotext", "-bbox", pdf, "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`<word xMin="([0-9.]+)" yMin="[^"]+" xMax="([0-9.]+)" yMax="[^"]+">` + regexp.QuoteMeta(word) + `</word>`)
	match := pattern.FindSubmatch(out)
	if match == nil {
		t.Fatalf("pdftotext did not find %q in %s", word, pdf)
	}
	minX, minErr := strconv.ParseFloat(string(match[1]), 64)
	maxX, maxErr := strconv.ParseFloat(string(match[2]), 64)
	if minErr != nil || maxErr != nil {
		t.Fatalf("invalid bounding box for %q: %q", word, match[0])
	}
	return maxX - minX
}
