package documents_test

// The default Templates, built with the real toolchain and read back as text. An ATS
// reads a PDF the way pdftotext does, so these build a resume and a cover letter through
// internal/documents and check the extracted text: the reading order of the header, dates on
// their role's line, Key Skills in order, no word split at a hyphen, and the line breaks
// the Markdown asked for. Skipped when typst, pandoc or pdftotext is not installed. This
// is the Go replacement for plugin/tests/test_templates.py.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

var templateSkills = []string{
	"Python", "Docker", "SQL", "Git", "REST APIs", "CI/CD", "Testing", "Linux",
	"Event-driven architecture", "Observability", "Infrastructure as Code", "PostgreSQL",
}

const templateProfileHead = `# Master Profile — Alex Quinn

## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |
| Phone | +61 400 000 000 |
| Location | Brisbane, QLD |
| LinkedIn | linkedin.com/in/alexquinn |
| GitHub | github.com/alexquinn |
| Work rights | Full working rights in Australia |

## Headlines (approved per track)

| Track | Headline |
| :-- | :-- |
| SWE | Full Stack Software Engineer |

## Experience

### Acme — Brisbane, AU

**Dates:** Mar 2021 – Present
**Canonical title:** Developer

- Built full-platform services with `

// The bullets are one character apart in width, so the line breaks at the hyphen in
// "full-platform" for at least one of them unless the Template prevents it.
func templateBullets() string {
	var b strings.Builder
	for width := 1; width < 25; width++ {
		b.WriteString("- Moved the " + strings.Repeat("w", width) +
			" team onto a single full-platform deployment model for every service.\n")
	}
	return b.String()
}

func templateResume() string {
	skills := strings.Join(templateSkills, ", ")
	return `# Alex Quinn

## Professional Summary

Developer who builds full-platform services end to end, owning the infrastructure and the pipeline.

## Key Skills

` + skills + `

## Technical Skills

**Languages:** Python, SQL
**Platforms:** Docker, Linux

## Experience

### Developer — Acme | Mar 2021 – Present

#### Brisbane product studio

` + templateBullets() + `- Built services in Python with Docker, SQL and Linux.
`
}

func templateLetter() string {
	return "Acme — Developer\n\nDear Hiring Manager,\n\n" +
		strings.Repeat("I build Python services with Docker and SQL, and I own them in production. ", 12) +
		"\n\nOne practical note: I hold full working rights in Australia.\n\n" +
		"Kind regards,\nAlex Quinn\n"
}

// templateWorkspace copies the shared fixture Workspace, then writes one Lead whose
// Documents pass every gate. It returns the Store and the Application folder. The real
// tools must be on PATH.
func templateWorkspace(t *testing.T) (*store.Store, string) {
	t.Helper()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs", "SWE", "acme-developer")
	writeTemplateFile(t, filepath.Join(root, "profile", "master-profile.md"),
		templateProfileHead+strings.Join(templateSkills, ", ")+"\n")
	writeTemplateFile(t, filepath.Join(folder, "meta.yml"),
		"schema: 1\ntitle: Developer\ncompany: Acme\ntrack: SWE\n"+
			"status_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n")
	writeTemplateFile(t, filepath.Join(folder, "jd.md"), "Acme needs "+strings.Join(templateSkills, ", ")+".\n")
	writeTemplateFile(t, filepath.Join(folder, "resume.md"), templateResume())
	writeTemplateFile(t, filepath.Join(folder, "cover-letter.md"), templateLetter())
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, folder
}

func writeTemplateFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// pdfLines is the PDF's text in pdftotext's reading order, blank lines dropped.
func pdfLines(t *testing.T, pdf string) []string {
	t.Helper()
	out, err := exec.Command("pdftotext", pdf, "-").Output()
	if err != nil {
		t.Fatalf("pdftotext %s: %v", pdf, err)
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestTemplatesReadBackAsText(t *testing.T) {
	for _, tool := range []string{"pandoc", "typst", "pdftotext"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping template test: %s not installed", tool)
		}
	}
	s, folder := templateWorkspace(t)
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	builder := documents.Builder{Store: s, Plugin: plugin}
	if _, err := builder.Application(t.Context(), folder, documents.Options{}); err != nil {
		t.Fatalf("build: %v", err)
	}
	resumePDF := filepath.Join(folder, "out", "Alex Quinn Resume Acme Developer.pdf")
	letterPDF := filepath.Join(folder, "out", "Alex Quinn Acme Developer Cover Letter.pdf")
	resume := pdfLines(t, resumePDF)
	letter := pdfLines(t, letterPDF)

	// The header reads name, headline, work rights, then the contact line.
	header := resume[:4]
	want := []string{
		"Alex Quinn",
		"Full Stack Software Engineer",
		"Full working rights in Australia",
		"alex.quinn@example.test | +61 400 000 000 | Brisbane, QLD" +
			" | linkedin.com/in/alexquinn | github.com/alexquinn",
	}
	if !equalStrings(header, want) {
		t.Errorf("header = %q\nwant %q", header, want)
	}

	// The contact items are links, built from the Profile's own values.
	raw, err := os.ReadFile(resumePDF)
	if err != nil {
		t.Fatal(err)
	}
	uris := map[string]bool{}
	for _, m := range regexp.MustCompile(`/URI ?\(([^)]*)\)`).FindAllSubmatch(raw, -1) {
		uris[string(m[1])] = true
	}
	phone := strings.ReplaceAll("+61 400 000 000", " ", "")
	for _, uri := range []string{
		"mailto:alex.quinn@example.test", "tel:" + phone,
		"https://linkedin.com/in/alexquinn", "https://github.com/alexquinn",
	} {
		if !uris[uri] {
			t.Errorf("the resume PDF does not link %s", uri)
		}
	}

	// The dates share the role's line.
	if !containsLine(resume, "Developer — Acme Mar 2021 – Present") {
		t.Errorf("the dates are not on the role's line:\n%s", strings.Join(resume, "\n"))
	}

	// The Key Skills read in order.
	start, end := indexOf(resume, "KEY SKILLS")+1, indexOf(resume, "TECHNICAL SKILLS")
	if start == 0 || end <= start {
		t.Fatalf("the Key Skills and Technical Skills headings are not in order:\n%s", strings.Join(resume, "\n"))
	}
	run := strings.Split(strings.Join(resume[start:end], " "), "·")
	var got []string
	for _, s := range run {
		got = append(got, strings.TrimSpace(s))
	}
	if !equalStrings(got, templateSkills) {
		t.Errorf("Key Skills = %q\nwant %q", got, templateSkills)
	}

	// No word is split at a hyphen, and the bold lines and the sign-off keep their breaks.
	all := strings.Join(append(append([]string{}, resume...), letter...), "\n")
	if strings.Contains(all, "fullplatform") {
		t.Error("a word was split at its hyphen in the PDF text")
	}
	if n := strings.Count(all, "full-platform"); n != 25 {
		t.Errorf("full-platform appears %d times, want 25", n)
	}
	for _, line := range []string{"Languages: Python, SQL", "Platforms: Docker, Linux"} {
		if !containsLine(resume, line) {
			t.Errorf("the resume lacks %q", line)
		}
	}
	if tail := letter[len(letter)-2:]; !equalStrings(tail, []string{"Kind regards,", "Alex Quinn"}) {
		t.Errorf("the letter's sign-off lost its line break: %q", tail)
	}
}

// A Workspace override whose level-3 headings flush their dates right reads the dates in a
// side column, so the build refuses it rather than publishing a PDF an ATS misreads.
func TestTemplateWithFlushRightDatesFailsTheBuild(t *testing.T) {
	for _, tool := range []string{"pandoc", "typst", "pdftotext"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping template test: %s not installed", tool)
		}
	}
	s, folder := templateWorkspace(t)
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	// A Lead would become a Draft; this build is refused, so it stays.
	writeTemplateFile(t, filepath.Join(folder, "meta.yml"),
		"schema: 1\ntitle: Developer\ncompany: Acme\ntrack: SWE\nresume_only: true\n"+
			"status_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n")
	shipped := readFile(t, filepath.Join(plugin, "templates", "resume.typ"))
	start := strings.Index(shipped, "#show heading.where(level: 3): it => {")
	end := strings.Index(shipped, "// Sub-line under a role")
	if start < 0 || end < 0 {
		t.Fatal("the shipped resume.typ no longer holds the role heading show rule")
	}
	override := shipped[:start] + `#show heading.where(level: 3): it => {
  let parts = to-plain(it.body).split(" | ")
  grid(columns: (1fr, auto), parts.at(0), if parts.len() > 1 { parts.at(1) } else { "" })
}

` + shipped[end:]
	writeTemplateFile(t, filepath.Join(s.Root(), "templates", "resume.typ"), override)

	builder := documents.Builder{Store: s, Plugin: plugin}
	_, err = builder.Application(t.Context(), folder, documents.Options{})
	if err == nil {
		t.Fatal("the flush-right-dates Template was built")
	}
	for _, want := range []string{
		"the dates of 'Developer — Acme' are not on its line in the PDF text",
		filepath.Join(s.Root(), "templates", "resume.typ"),
		filepath.Join(plugin, "templates", "resume.typ"),
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "out")); !os.IsNotExist(err) {
		t.Errorf("a refused build left out/: %v", err)
	}
}

func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}

func indexOf(lines []string, want string) int {
	for i, line := range lines {
		if line == want {
			return i
		}
	}
	return -1
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
