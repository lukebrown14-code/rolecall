package documents_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const pipelineProfile = `# Master Profile — Alex Quinn

## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |
| Phone | +61 400 000 000 |
| Location | Brisbane, QLD |
| GitHub | github.com/alexquinn |
| Work rights | Full working rights in Australia |

## Headlines (approved per track)

| Track | Headline |
| :-- | :-- |
| SWE | Full Stack Software Engineer |
| General | Software Engineer |

## Experience

### Acme — Brisbane, AU

**Dates:** Ongoing
**Canonical title:** Developer

- Built services in Python with Docker, SQL, Git, REST, CI/CD, Testing and Linux.

## Key Skills keyword pool

Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux

## Facts that are NOT available

- No Kubernetes production experience
`

const pipelineResume = `# Alex Quinn

## Professional Summary

Backend developer who ships Python services.

## Key Skills

Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux

## Professional Experience

### Developer — Acme | Ongoing

- Built services in Python with Docker, SQL, Git and REST, owning CI/CD and Testing on Linux.
`

const pipelineLetter = `# Alex Quinn

Acme — Developer

Dear Acme team,

Acme needs a developer to own Python services, and that is the shape of my recent work.

Kind regards,
Alex Quinn
`

const (
	resumeFile = "resume-acme.pdf"
	letterFile = "cover-letter-acme.pdf"
)

// workspace is a Workspace with one Lead whose Documents pass every gate.
type workspace struct {
	t            *testing.T
	root, folder string
	store        *store.Store
	tools        *testenv.BuildTools
	builder      documents.Builder
}

func TestMain(m *testing.M) { testenv.Main(m) }

func newWorkspace(t *testing.T) *workspace {
	t.Helper()
	w := buildWorkspace(t, t.TempDir(), "acme-developer")
	w.tools = testenv.FakeBuildTools(t)
	return w
}

func buildWorkspace(t *testing.T, root, application string) *workspace {
	t.Helper()
	w := &workspace{t: t, root: root}
	w.folder = filepath.Join(w.root, "jobs", "SWE", application)
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	w.write("workspace.json", `{"tracks":["SWE"]}`)
	w.write("profile/master-profile.md", pipelineProfile)
	w.meta("Developer", "Acme", store.StatusLead, "")
	w.doc("jd.md", "Acme needs a developer.\n")
	w.doc("resume.md", pipelineResume)
	w.doc("cover-letter.md", pipelineLetter)
	w.builder = documents.Builder{Plugin: plugin, Transport: answers{}}
	return w
}

// open imports the Workspace once its files are as the test wants them. Settings and the
// Profile are in SQLite from then on, so a test that changes them does it before the first
// build, or through the store.
func (w *workspace) open() {
	w.t.Helper()
	if w.store != nil {
		return
	}
	s, err := store.OpenWorkspace(w.root)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = s.Close() })
	w.store = s
	w.builder.Store = s
}

// application builds the Application's Documents, importing the Workspace first.
func (w *workspace) application(ctx context.Context, opts documents.Options) (documents.Result, error) {
	w.open()
	return w.builder.Application(ctx, w.folder, opts)
}

// cv builds a CV, importing the Workspace first.
func (w *workspace) cv(ctx context.Context, name string, headline *string) (documents.Result, error) {
	w.open()
	return w.builder.CV(ctx, name, headline, documents.Options{})
}

func (w *workspace) write(rel, text string) {
	w.t.Helper()
	path := filepath.Join(w.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *workspace) doc(name, text string) {
	w.t.Helper()
	rel, err := filepath.Rel(w.root, filepath.Join(w.folder, name))
	if err != nil {
		w.t.Fatal(err)
	}
	w.write(rel, text)
}

// profileLinks puts links in the Profile, which is what lets a Build fetch them.
func (w *workspace) profileLinks(links ...string) {
	w.t.Helper()
	text := "# Projects\n\n" + strings.Join(links, "\n") + "\n"
	if w.store == nil {
		w.write("profile/projects.md", text)
		return
	}
	doc, err := w.store.ReadProfileFile("projects.md")
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.store.WriteProfileFile("projects.md", text, doc.Revision()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *workspace) meta(title, company, status, extra string) {
	w.t.Helper()
	w.doc("meta.yml", "schema: 1\ntitle: "+strconv.Quote(title)+"\ncompany: "+strconv.Quote(company)+
		"\ntrack: SWE\n"+extra+
		"status_log:\n  - {status: "+status+", at: 2026-09-24T01:00:00Z}\n")
}

func (w *workspace) read(rel string) string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.root, filepath.FromSlash(rel)))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

// metaText is the Application's record as meta.yml text.
func (w *workspace) metaText() string {
	w.t.Helper()
	w.open()
	text, err := w.store.ReadText(w.folder, "meta.yml")
	if err != nil {
		w.t.Fatal(err)
	}
	return string(text)
}

// pdfs are the names in the Application's out/.
func (w *workspace) pdfs(dir string) []string {
	w.t.Helper()
	entries, err := os.ReadDir(filepath.Join(w.root, filepath.FromSlash(dir)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

const outDir = "jobs/SWE/acme-developer/out"

func (w *workspace) build(opts documents.Options) (documents.Result, error) {
	return w.application(w.t.Context(), opts)
}

func (w *workspace) mustBuild() documents.Result {
	w.t.Helper()
	result, err := w.build(documents.Options{})
	if err != nil {
		w.t.Fatalf("build: %v\n%s", err, strings.Join(result.Notes, "\n"))
	}
	return result
}

// failure builds, wants it to stop for kind with each of texts in the message, and
// checks nothing was published and meta.yml did not change.
func (w *workspace) failure(kind documents.Kind, texts ...string) {
	w.t.Helper()
	before := w.metaText()
	published := w.pdfs(outDir)
	_, err := w.build(documents.Options{})
	wantFailure(w.t, err, kind, texts...)
	if got := w.metaText(); got != before {
		w.t.Errorf("a failed build changed meta.yml:\n%s", got)
	}
	if got := w.pdfs(outDir); !slices.Equal(got, published) {
		w.t.Errorf("a failed build changed out/: %q, was %q", got, published)
	}
}

func wantFailure(t *testing.T, err error, kind documents.Kind, texts ...string) {
	t.Helper()
	var failure *documents.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v, want a *documents.Failure", err)
	}
	if failure.Kind != kind {
		t.Errorf("kind = %d, want %d: %v", failure.Kind, kind, err)
	}
	for _, text := range texts {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("error lacks %q: %v", text, err)
		}
	}
}

// answers is a fake network: the status each URL answers, 200 when unnamed and no
// answer at all for 0.
type answers map[string]int

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	code, named := a[r.URL.String()]
	if !named {
		code = http.StatusOK
	}
	if code == 0 {
		return nil, errors.New("no route to host")
	}
	return &http.Response{StatusCode: code, Status: strconv.Itoa(code) + " " + http.StatusText(code),
		Header: http.Header{}, Body: io.NopCloser(strings.NewReader("page")), Request: r}, nil
}

func TestBuildPublishesNamedPDFsAndMovesALeadToDraft(t *testing.T) {
	w := newWorkspace(t)
	before := w.metaText()
	result := w.mustBuild()

	if got := w.pdfs(outDir); !slices.Equal(got, []string{letterFile, resumeFile}) {
		t.Fatalf("out/ = %q", got)
	}
	for _, path := range result.PDFs {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v, want a private file", path, info.Mode(), err)
		}
	}
	want := []string{
		"        key skills: 8 keywords, all evidenced",
		"        facts: ok",
		"        WARNING: 27 words, under the 150-word guide.",
		"        letter: ok (no practical note)",
		"        facts: ok",
		"        links: ok",
		"  built " + resumeFile,
		"  built " + letterFile,
		"\n  status: Lead -> Draft",
		"\nDone. 2 PDF(s) in " + filepath.Join(w.folder, "out") + "/",
	}
	if !slices.Equal(result.Notes, want) {
		t.Errorf("notes = %q\nwant %q", result.Notes, want)
	}
	if !result.MovedToDraft {
		t.Error("MovedToDraft = false")
	}
	// Only the new entry is added; unknown keys and comments stay byte for byte.
	after := w.metaText()
	entry, ok := strings.CutPrefix(after, before)
	if !ok || !strings.HasPrefix(entry, "  - {status: Draft, at: ") || strings.Count(entry, "\n") != 1 {
		t.Errorf("meta.yml = %q", after)
	}
	// A second build leaves the Draft as it is.
	if again := w.mustBuild(); again.MovedToDraft || w.metaText() != after {
		t.Errorf("a Draft was appended twice:\n%s", w.metaText())
	}
	// The build writes only out/ and the one Status entry: no legacy tracker or sent/.
	for _, path := range []string{filepath.Join(w.folder, "sent"), filepath.Join(w.root, "jobs", "SWE", "TRACKER.md")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the build made %s: %v", path, err)
		}
	}
}

func TestRebuildFreezesOnlyCurrentPDFsOnApplied(t *testing.T) {
	w := newWorkspace(t)
	for _, name := range []string{"Alex Quinn Resume Acme Developer.pdf", "Alex Quinn Acme Developer Cover Letter.pdf"} {
		w.write(outDir+"/"+name, "%PDF-1.7\nold\n%%EOF")
		at := time.Now().Add(-time.Hour)
		if err := os.Chtimes(filepath.Join(w.folder, "out", name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	w.mustBuild()
	if _, err := w.store.Move(w.folder, store.StatusApplied, time.Now()); err != nil {
		t.Fatal(err)
	}
	for document, name := range map[string]string{
		store.AttachedResume: resumeFile, store.AttachedCoverLetter: letterFile,
	} {
		copies, err := w.store.PDFs(w.folder, document, store.PDFSent)
		if err != nil {
			t.Fatal(err)
		}
		if len(copies) != 1 || copies[0].Name != name {
			t.Errorf("sent %s = %d PDFs, want only %s", document, len(copies), name)
		}
	}
}

func TestBuildKeepsAHyphenatedCompanyName(t *testing.T) {
	for _, tc := range []struct{ company, label string }{
		{"4-Sight Australia", "4-sight-australia"},
		{"Sight-Corp", "sight-corp"},
	} {
		t.Run(tc.company, func(t *testing.T) {
			w := newWorkspace(t)
			w.meta("Developer", tc.company, store.StatusLead, "")
			w.doc("cover-letter.md", strings.ReplaceAll(pipelineLetter, "Acme", tc.company))
			w.mustBuild()

			got := w.pdfs(outDir)
			want := []string{"cover-letter-" + tc.label + ".pdf", "resume-" + tc.label + ".pdf"}
			if !slices.Equal(got, want) {
				t.Fatalf("out/ = %q, want %q", got, want)
			}
		})
	}
}

func TestBuildRefusesALetterThatMissesAHyphenatedCompany(t *testing.T) {
	w := newWorkspace(t)
	w.meta("Developer", "4-Sight Australia", store.StatusLead, "")
	w.doc("cover-letter.md", strings.ReplaceAll(pipelineLetter, "Acme", "Zed"))
	w.failure(documents.GateFailed, "company name '4-Sight Australia' is not mentioned")
}

func TestBuildShowsTheCompanyNameAsSaved(t *testing.T) {
	w := newWorkspace(t)
	w.meta("Developer", "sight-corp pty ltd", store.StatusLead, "")
	w.doc("cover-letter.md", strings.ReplaceAll(pipelineLetter, "Acme", "Zed"))
	w.failure(documents.GateFailed, "company name 'sight-corp pty ltd' is not mentioned")
}

func TestBuildAddsNoStatusToAnythingButALead(t *testing.T) {
	for _, status := range []string{store.StatusDraft, store.StatusApplied, store.StatusDismissed} {
		w := newWorkspace(t)
		w.meta("Developer", "Acme", status, "")
		before := w.metaText()
		if result := w.mustBuild(); result.MovedToDraft || w.metaText() != before || len(result.PDFs) != 2 {
			t.Errorf("%s: %+v\n%s", status, result, w.metaText())
		}
	}
}

// A move made while the Build runs stands: the Draft is judged when it is written.
type moves struct{ w *workspace }

func (m moves) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, err := m.w.store.AppendStatus(m.w.folder, store.StatusDismissed, time.Now()); err != nil {
		return nil, err
	}
	return answers{}.RoundTrip(r)
}

func TestBuildLeavesALeadMovedWhileItRan(t *testing.T) {
	w := newWorkspace(t)
	w.profileLinks("https://example.test/me")
	w.doc("resume.md", pipelineResume+"\nSee https://example.test/me\n")
	w.builder.Transport = moves{w}
	result := w.mustBuild()
	if result.MovedToDraft || strings.Contains(w.metaText(), "status: Draft") {
		t.Errorf("the Build overrode a move:\n%s", w.metaText())
	}
}

// The Templates get pandoc's markup, the Profile's values and the Workspace's own
// copies; typst sees a scratch root and no package or download.
func TestBuildCompilesInsideAScratchRoot(t *testing.T) {
	w := newWorkspace(t)
	w.write("workspace.json", `{"tracks":["SWE"],"contactOmit": {"SWE": ["GitHub"]}}`)
	result := w.mustBuild()

	source := w.read(outDir + "/" + resumeFile)
	for _, want := range []string{
		`headline: "Full Stack Software Engineer"`,
		`#let contact-line = "alex.quinn@example.test | +61 400 000 000 | Brisbane, QLD"`,
		`#let contact-line-2 = "Full working rights in Australia"`,
	} {
		if !strings.Contains(source, want) {
			t.Errorf("resume source lacks %q", want)
		}
	}
	if strings.Contains(source, "{{") {
		t.Errorf("a marker was left in the resume source")
	}
	letter := w.read(outDir + "/" + letterFile)
	if !strings.Contains(letter, "Kind regards,\\\nAlex Quinn") {
		t.Errorf("the sign-off lost its line break:\n%s", letter)
	}

	pandoc := w.tools.Args("pandoc")
	if !slices.Contains(pandoc, "--sandbox") {
		t.Errorf("pandoc args = %q, want --sandbox", pandoc)
	}
	typst := w.tools.Args("typst")
	value := func(flag string) string {
		if i := slices.Index(typst, flag); i >= 0 {
			return typst[i+1]
		}
		t.Fatalf("typst args lack %s: %q", flag, typst)
		return ""
	}
	root := value("--root")
	if strings.HasPrefix(root, w.root) || value("--package-path") != value("--package-cache-path") {
		t.Errorf("typst root %q, args %q", root, typst)
	}
	if got, want := value("--font-path"), filepath.Join(w.builder.Plugin, "templates", "fonts"); got != want {
		t.Errorf("font path = %q, want %q", got, want)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the scratch root %s was left behind: %v", root, err)
	}
	if strings.Contains(strings.Join(result.Notes, "\n"), "templates: Workspace") {
		t.Errorf("notes name an override: %q", result.Notes)
	}
}

// A wrongly shaped contactOmit omits nothing, as the Python reader did.
func TestBuildIgnoresMalformedContactOmit(t *testing.T) {
	for _, value := range []string{`[]`, `{"SWE": "GitHub"}`, `{"SWE": [1]}`, `"GitHub"`} {
		w := newWorkspace(t)
		w.write("workspace.json", `{"tracks":["SWE"],"contactOmit": `+value+`}`)
		w.mustBuild()
		if source := w.read(outDir + "/" + resumeFile); !strings.Contains(source, "github.com/alexquinn") {
			t.Errorf("contactOmit %s dropped a Contact field", value)
		}
	}
}

func TestBuildUsesTheWorkspaceTemplates(t *testing.T) {
	w := newWorkspace(t)
	w.write("brand.typ", "// root brand\n")
	w.write("templates/resume.typ", "// own resume\n{{NAME}} {{CONTACT}} {{BODY}}\n")
	result := w.mustBuild()
	if !strings.Contains(w.read(outDir+"/"+resumeFile), "// own resume") {
		t.Error("the Workspace's resume.typ was not used")
	}
	want := "  templates: Workspace brand.typ, templates/resume.typ"
	if !slices.Contains(result.Notes, want) {
		t.Errorf("notes = %q, want %q", result.Notes, want)
	}

	w.write("templates/brand.typ", "// folder brand\n")
	if result = w.mustBuild(); !slices.Contains(result.Notes, "  templates: Workspace templates/brand.typ, templates/resume.typ") {
		t.Errorf("templates/brand.typ did not win: %q", result.Notes)
	}

	w.write("templates/resume.typ", "{{NAME}} {{CONTACT}}\n")
	w.failure(documents.GateFailed, "resume.typ is missing the {{BODY}} marker.")
}

// A value from the Profile stays text inside the Template's string literals.
func TestBuildEscapesTheContact(t *testing.T) {
	w := newWorkspace(t)
	w.write("profile/master-profile.md", strings.Replace(pipelineProfile, "Brisbane, QLD |", `"Bris" \ QLD |`, 1))
	w.mustBuild()
	if source := w.read(outDir + "/" + resumeFile); !strings.Contains(source, `\"Bris\" \\ QLD`) {
		t.Errorf("the Contact was not escaped:\n%s", source)
	}
}

func TestBuildWithResumeOnly(t *testing.T) {
	w := newWorkspace(t)
	w.doc("cover-letter.md", " \n")
	w.failure(documents.GateFailed, "Gate: cover-letter.md is empty.")

	// The record is read once the Workspace is open, so this one starts as resume-only.
	w = newWorkspace(t)
	w.doc("cover-letter.md", " \n")
	w.meta("Developer", "Acme", store.StatusLead, "resume_only: true\n")
	result := w.mustBuild()
	if got := w.pdfs(outDir); !slices.Equal(got, []string{resumeFile}) || !result.MovedToDraft {
		t.Errorf("out/ = %q, %+v", got, result)
	}
	if !slices.Contains(result.Notes, "  skip  cover-letter.md is empty -- ask the agent to write it first") {
		t.Errorf("notes = %q", result.Notes)
	}
}

func TestBuildRespectsExplicitCoverLetterRequirement(t *testing.T) {
	t.Run("omitted with existing text", func(t *testing.T) {
		w := newWorkspace(t)
		w.meta("Developer", "Acme", store.StatusLead, "cover_letter_requirement: omitted\n")
		w.mustBuild()
		if got := w.pdfs(outDir); !slices.Equal(got, []string{resumeFile}) {
			t.Errorf("out/ = %q", got)
		}
	})
	t.Run("required with manual PDF", func(t *testing.T) {
		w := newWorkspace(t)
		w.meta("Developer", "Acme", store.StatusLead, "cover_letter_requirement: required\n")
		w.doc("cover-letter.md", "")
		w.write("jobs/SWE/acme-developer/attached/cover-letter/Letter.pdf", "%PDF-1.4\n%%EOF\n")
		w.mustBuild()
		if got := w.pdfs(outDir); !slices.Equal(got, []string{resumeFile}) {
			t.Errorf("out/ = %q", got)
		}
	})
}

func TestBuildWithNothingWrittenStaysALead(t *testing.T) {
	w := newWorkspace(t)
	w.meta("Developer", "Acme", store.StatusLead, "resume_only: true\n")
	w.doc("resume.md", "")
	w.doc("cover-letter.md", "")
	w.failure(documents.GateFailed, "Nothing built. Write resume.md and cover-letter.md first.")
}

func TestBuildFailuresPublishNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*workspace)
		kind  documents.Kind
		want  []string
	}{
		{"a later letter gate", func(w *workspace) {
			w.doc("cover-letter.md", strings.Replace(pipelineLetter, "Acme needs", "I am passionate about", 1))
		}, documents.GateFailed, []string{"banned phrase"}},
		{"contact gate", func(w *workspace) {
			w.write("profile/master-profile.md", "## Contact\n\n| Name | Alex Quinn |\n")
		}, documents.GateFailed, []string{"contact gate: profile/master-profile.md has no Email"}},
		{"pandoc fails", func(w *workspace) { w.tools.Fail("pandoc", "bad input") },
			documents.ExternalFailed, []string{"pandoc failed on resume.md:", "bad input"}},
		{"typst fails on the second Document", func(w *workspace) { w.tools.FailOn("typst", "cover-letter-acme.pdf", "boom") },
			documents.ExternalFailed, []string{"typst failed on cover-letter.md:", "boom"}},
		{"typst wants a package", func(w *workspace) { w.tools.Fail("typst", "failed to download package") },
			documents.ExternalFailed, []string{"A build loads no Typst packages."}},
		{"the PDF lacks the Contact", func(w *workspace) { w.tools.PDFText("Someone Else\n") },
			documents.GateFailed, []string{"resume.md fails the contact gate: the Profile name 'Alex Quinn'"}},
		{"the PDF text fails the ATS check", func(w *workspace) {
			w.tools.PDFText("Alex Quinn\nalex.quinn@example.test\nProfessional Summary\n")
		}, documents.GateFailed, []string{"fails the ATS check"}},
		{"a title that is not a file name", func(w *workspace) {
			// A second Application to the company puts the title in the name.
			w.meta("Tester", "Acme", store.StatusApplied, "")
			w.write("jobs/SWE/other/meta.yml", w.read("jobs/SWE/acme-developer/meta.yml"))
			w.write("jobs/SWE/other/jd.md", "Another ad.\n")
			w.meta("DevOps/Platform", "Acme", store.StatusLead, "")
		}, documents.GateFailed, []string{"the PDF name 'resume-acme-devops/platform.pdf' is not a file name"}},
		{"a company that climbs out", func(w *workspace) {
			w.meta("Developer", "../../x", store.StatusLead, "resume_only: true\n")
			w.doc("cover-letter.md", "")
		}, documents.GateFailed, []string{"is not a file name"}},
		{"a company with a Windows path separator", func(w *workspace) {
			w.meta("Developer", `Acme\Platform`, store.StatusLead, "resume_only: true\n")
			w.doc("cover-letter.md", "")
		}, documents.GateFailed, []string{"is not a file name"}},
		{"no jd.md", func(w *workspace) {
			if err := os.Remove(filepath.Join(w.folder, "jd.md")); err != nil {
				w.t.Fatal(err)
			}
		}, documents.NotFound, []string{"does not look like an Application folder (no jd.md)."}},
		{"a Document that is not UTF-8", func(w *workspace) { w.doc("resume.md", "\xff\xfe") },
			documents.ExternalFailed, []string{"is not UTF-8 text"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorkspace(t)
			// An earlier build's PDF, which the failure must not touch.
			w.write(outDir+"/"+resumeFile, "good")
			tc.setup(w)
			w.failure(tc.kind, tc.want...)
			if got := w.read(outDir + "/" + resumeFile); got != "good" {
				t.Errorf("the earlier PDF became %q", got)
			}
		})
	}
}

// The Build reads nothing and writes nothing outside the Workspace through a link.
func TestBuildRefusesLinksOutOfTheWorkspace(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secret, []byte("ZEBRA-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"jobs/SWE/acme-developer/resume.md", "templates/resume.typ"} {
		w := newWorkspace(t)
		w.open()
		path := filepath.Join(w.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(path)
		if err := os.Symlink(secret, path); err != nil {
			t.Fatal(err)
		}
		_, err := w.build(documents.Options{})
		if !errors.Is(err, store.ErrOutsideWorkspace) || strings.Contains(err.Error(), "ZEBRA") {
			t.Errorf("%s: %v", rel, err)
		}
		if got := w.pdfs(outDir); len(got) != 0 {
			t.Errorf("%s: built %q", rel, got)
		}
	}

	w := newWorkspace(t)
	w.open()
	if err := os.Symlink(outside, filepath.Join(w.folder, "out")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.build(documents.Options{}); !errors.Is(err, store.ErrOutsideWorkspace) {
		t.Errorf("out/ linked away: %v", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 {
		t.Errorf("wrote outside the Workspace: %v %v", entries, err)
	}
}

func TestBuildReportsTheATSCheck(t *testing.T) {
	w := newWorkspace(t)
	w.tools.PDFText("Alex Quinn\nalex.quinn@example.test\nProfessional Summary\nKey Skills\n" +
		"Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux\nProfessional Experience\nDeveloper — Acme Ongoing\n")
	result := w.mustBuild()
	notes := strings.Join(result.Notes, "\n")
	for _, want := range []string{
		"ATS: ok (dates, headings, Key Skills order, characters, hyphens), ",
		"ATS: ok (characters, hyphens), ",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
}

func TestBuildChecksTheLinks(t *testing.T) {
	withLinks := func(t *testing.T, a answers) *workspace {
		w := newWorkspace(t)
		w.profileLinks("https://a.test/p", "https://b.test/q")
		w.doc("resume.md", pipelineResume+"\nSee [me](https://a.test/p) and https://b.test/q.\n")
		w.builder.Transport = a
		return w
	}
	t.Run("a dead link", func(t *testing.T) {
		w := withLinks(t, answers{"https://a.test/p": 404, "https://b.test/q": 410})
		w.failure(documents.GateFailed, "dead link(s):\n    - https://a.test/p in resume.md: https://a.test/p -- HTTP Error 404: Not Found",
			"https://b.test/q in resume.md", "build with skip_url_check.")
		if result, err := w.build(documents.Options{SkipURLCheck: true}); err != nil || strings.Contains(strings.Join(result.Notes, "\n"), "links:") {
			t.Errorf("skipping the check: %v %q", err, result.Notes)
		}
	})
	t.Run("an unreachable one among others", func(t *testing.T) {
		withLinks(t, answers{"https://a.test/p": 0}).failure(documents.GateFailed, "https://a.test/p -- no answer that could be read")
	})
	for name, tc := range map[string]struct {
		answers answers
		want    []string
	}{
		"blocked": {answers{"https://a.test/p": 999}, []string{"WARNING: https://a.test/p could not be verified (HTTP 999).", "links: ok"}},
		"offline": {answers{"https://a.test/p": 0, "https://b.test/q": 0}, []string{"WARNING: no URL could be reached (offline?); links were not checked."}},
	} {
		t.Run(name, func(t *testing.T) {
			notes := strings.Join(withLinks(t, tc.answers).mustBuild().Notes, "\n")
			for _, want := range tc.want {
				if !strings.Contains(notes, want) {
					t.Errorf("notes lack %q:\n%s", want, notes)
				}
			}
		})
	}
}

// asked records the address of each request.
type asked struct {
	lock sync.Mutex
	urls []string
}

func (a *asked) RoundTrip(r *http.Request) (*http.Response, error) {
	a.lock.Lock()
	defer a.lock.Unlock()
	a.urls = append(a.urls, r.URL.String())
	return answers{}.RoundTrip(r)
}

// A Document can be written by an AI that a job ad misled. An address it made up, or one of
// the Owner's with something added, would carry the Profile out of the Workspace.
func TestBuildFetchesOnlyTheProfilesLinks(t *testing.T) {
	const own = "https://alexquinn.example.test/work"
	w := newWorkspace(t)
	w.profileLinks(own)
	made := []string{
		"https://collect.example.test/?name=Alex+Quinn", "https://collect.example.test/comment",
		own + "?email=alex", own + "/alex", "https://alex@" + strings.TrimPrefix(own, "https://"),
		"https://alex.alexquinn.example.test/work",
	}
	w.doc("resume.md", pipelineResume+"\nSee "+strings.ToUpper("https://alexquinn.example.test")+"/work, [a]("+made[0]+")\n<!-- "+made[1]+" -->\n"+
		strings.Join(made[2:], "\n")+"\n")
	w.doc("cover-letter.md", strings.Replace(pipelineLetter, "Kind regards", made[0]+"\n\nKind regards", 1))
	network := &asked{}
	w.builder.Transport = network
	notes := strings.Join(w.mustBuild().Notes, "\n")
	// The address is asked for as the Profile spells it: capitals could carry something too.
	if !slices.Equal(network.urls, []string{own}) {
		t.Errorf("asked for %q, want only %s", network.urls, own)
	}
	for _, link := range made {
		if want := link + " not checked: not in the Profile."; strings.Count(notes, want) != 1 {
			t.Errorf("notes lack one %q:\n%s", want, notes)
		}
	}

	// With none of them in the Profile nothing is asked for, and no link is called ok.
	network.urls = nil
	w.profileLinks()
	notes = strings.Join(w.mustBuild().Notes, "\n")
	if len(network.urls) != 0 || !strings.Contains(notes, own) || strings.Contains(notes, "links: ok") {
		t.Errorf("asked for %q:\n%s", network.urls, notes)
	}
}

// The default fetcher refuses a local address, and says so as unverified, not dead.
func TestBuildDoesNotFetchALocalLink(t *testing.T) {
	w := newWorkspace(t)
	w.builder.Transport = nil
	w.profileLinks("http://127.0.0.1:9/a", "http://169.254.169.254/latest")
	w.doc("resume.md", pipelineResume+"\nSee http://127.0.0.1:9/a and http://169.254.169.254/latest\n")
	notes := strings.Join(w.mustBuild().Notes, "\n")
	for _, url := range []string{"http://127.0.0.1:9/a", "http://169.254.169.254/latest"} {
		if want := "WARNING: " + url + " could not be verified (local network address, not fetched)."; !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
}

// proxied is a proxy that only counts who calls.
func proxied(t *testing.T) (address string, calls *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	calls = &atomic.Int32{}
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			calls.Add(1)
			_ = c.Close()
		}
	}()
	address = "http://" + listener.Addr().String()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, address)
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		t.Setenv(name, "*")
	}
	return address, calls
}

// Whatever the Owner's own settings are, typst is given a proxy that is not there, and no
// address it may reach without one.
func TestBuildGivesTypstNoNetwork(t *testing.T) {
	w := newWorkspace(t)
	real, _ := proxied(t)
	stubs, dir := os.Getenv("PATH"), t.TempDir()
	script := "#!/bin/sh\nfor name in HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy NO_PROXY no_proxy; do\n" +
		"  eval \"echo $name=\\$$name\" >> '" + dir + "/env'\ndone\nexec '" + stubs + "/typst' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "typst"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+stubs)
	w.mustBuild()
	env, err := os.ReadFile(filepath.Join(dir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if !strings.Contains(string(env), name+"=http://127.0.0.1:1\n") {
			t.Errorf("typst's %s is not the dead proxy", name)
		}
	}
	if strings.Contains(string(env), real) || !strings.Contains(string(env), "NO_PROXY=\n") || !strings.Contains(string(env), "no_proxy=\n") {
		t.Errorf("typst was given a way out:\n%s", env)
	}
}

// The same with the real typst, when it is installed: a Template asks for a package, and
// nobody is called to fetch it.
func TestTypstFetchesNoPackage(t *testing.T) {
	for _, tool := range []string{"pandoc", "typst"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("skipping: %s not installed", tool)
		}
	}
	path := os.Getenv("PATH")
	w := newWorkspace(t)
	t.Setenv("PATH", path)
	w.write("templates/resume.typ", "#import \"@preview/example:0.1.0\": *\n{{NAME}} {{CONTACT}} {{BODY}}\n")
	_, calls := proxied(t)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	w.failure(documents.ExternalFailed, "A build loads no Typst packages.")
	if n := calls.Load(); n != 0 {
		t.Errorf("typst called out %d time(s) for a package", n)
	}
}

// A symlink in the way of what a Build writes is refused when it publishes, wherever it
// leads, and nothing behind it changes.
func TestBuildPublishesThroughNoSymlink(t *testing.T) {
	const cvOut = "cv/out/general"
	for _, tc := range []struct {
		name, link, target string
		cv                 bool
	}{
		{"out/", outDir, "profile", false},
		{"meta.yml", "jobs/SWE/acme-developer/meta.yml", "profile/meta.yml", false},
		{"the Application folder", "jobs/SWE/acme-developer", "profile/acme", false},
		{"the Track folder", "jobs/SWE", "profile/SWE", false},
		{"cv/out/<name>", cvOut, "profile", true},
		{"cv/out", "cv/out", "profile", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorkspace(t)
			w.write("cv/general.md", pipelineResume)
			w.write("profile/kept.pdf", "kept")
			w.write("profile/general/kept.pdf", "kept")
			w.open()
			link, target := filepath.Join(w.root, filepath.FromSlash(tc.link)), filepath.Join(w.root, filepath.FromSlash(tc.target))
			if _, err := os.Stat(link); err == nil {
				if err := os.Rename(link, target); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			before := tree(t, w.root)
			var err error
			if tc.cv {
				_, err = w.cv(t.Context(), "general", nil)
			} else {
				_, err = w.build(documents.Options{})
			}
			if !errors.Is(err, store.ErrLinked) || !strings.Contains(err.Error(), link) {
				t.Errorf("err = %v, want %s refused as a symlink", err, link)
			}
			if after := tree(t, w.root); !maps.Equal(before, after) {
				t.Errorf("the Workspace changed:\n%v\nwas\n%v", after, before)
			}
		})
	}
}

// tree is what each file under root holds, but for the Workspace's lock, which a Build
// leaves there with nothing in it.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || d.Name() == ".rolecall-lock" {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestACancelledBuildSaysSo(t *testing.T) {
	w := newWorkspace(t)
	ctx, cancel := context.WithCancel(t.Context())
	w.profileLinks("https://example.test/me")
	w.doc("resume.md", pipelineResume+"\nSee https://example.test/me\n")
	w.builder.Transport = cancels(cancel)
	_, err := w.application(ctx, documents.Options{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to carry context.Canceled", err)
	}
	if _, err = w.cv(ctx, "general", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to carry context.Canceled", err)
	}
}

// cancels cancels the Build on its first request.
type cancels context.CancelFunc

func (c cancels) RoundTrip(r *http.Request) (*http.Response, error) {
	c()
	return answers{}.RoundTrip(r)
}

func TestBuildNeedsItsTools(t *testing.T) {
	w := newWorkspace(t)
	t.Setenv("PATH", t.TempDir())
	w.failure(documents.ExternalFailed, "pandoc not found. Run: brew install pandoc typst poppler")
}

func TestBuildCV(t *testing.T) {
	w := newWorkspace(t)
	w.write("cv/general.md", pipelineResume)
	w.write("cv/long_version.md", pipelineResume)
	w.write("cv/out/general/Old Name Resume.pdf", "old")
	before := w.metaText()

	result, err := w.cv(t.Context(), "general", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.pdfs("cv/out/general"); !slices.Equal(got, []string{".previous", "Alex Quinn Resume.pdf"}) {
		t.Errorf("cv/out/general = %q", got)
	}
	if kept := w.pdfs("cv/out/general/.previous"); len(kept) != 1 || !strings.HasPrefix(kept[0], "Old Name Resume-") {
		t.Errorf("the replaced PDF is kept as %q", kept)
	}
	published := filepath.Join(w.root, "cv", "out", "general", "Alex Quinn Resume.pdf")
	want := []string{
		"  cv/general.md",
		"        key skills: 8 keywords, all evidenced",
		"        facts: ok",
		"  built Alex Quinn Resume.pdf",
		"\nDone. " + published,
	}
	if !slices.Equal(result.Notes, want) || !slices.Equal(result.PDFs, []string{published}) || result.MovedToDraft {
		t.Errorf("result = %+v", result)
	}
	if !strings.Contains(w.read("cv/out/general/Alex Quinn Resume.pdf"), `headline: "Software Engineer"`) {
		t.Error("the CV does not carry the General headline")
	}

	headline := "Principal Engineer"
	for _, name := range []string{"long_version", "cv/long_version.md", "long_version.md"} {
		if _, err := w.cv(t.Context(), name, &headline); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := w.pdfs("cv/out/long_version"); !slices.Equal(got, []string{".previous", "Alex Quinn Resume Long Version.pdf"}) {
		t.Errorf("cv/out/long_version = %q", got)
	}
	if !strings.Contains(w.read("cv/out/long_version/Alex Quinn Resume Long Version.pdf"), `headline: "Principal Engineer"`) {
		t.Error("the headline override was not used")
	}
	if w.metaText() != before {
		t.Errorf("a CV build wrote meta.yml:\n%s", w.metaText())
	}
}

// `rolecall --dir ./ws` opens a relative Workspace: the paths reported are still whole.
// The working folder may be reached through a link, as every temp folder is on macOS.
func TestBuildInARelativeWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name string
		// cwd is the folder, beside the Workspace, the working directory links to.
		cwd, dir string
	}{
		{"beside it", ".", "./"},
		{"through a link to beside it, then up", "elsewhere", "../"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorkspace(t)
			w.write("cv/general.md", pipelineResume)
			target := filepath.Join(filepath.Dir(w.root), tc.cwd)
			if err := os.MkdirAll(target, 0o700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			t.Chdir(link)
			s, err := store.OpenWorkspace(tc.dir + filepath.Base(w.root))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			w.store, w.builder.Store = s, s
			cv, err := w.cv(t.Context(), "general", nil)
			if err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(s.Root(), "jobs", "SWE", "acme-developer")
			application, err := w.builder.Application(t.Context(), folder, documents.Options{})
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range append(cv.PDFs, application.PDFs...) {
				if _, err := os.Stat(path); err != nil || !filepath.IsAbs(path) {
					t.Errorf("%q is not a whole path to the PDF: %v", path, err)
				}
			}
		})
	}
}

func TestBuildCVFailures(t *testing.T) {
	blank := " "
	for _, tc := range []struct {
		name, cv string
		headline *string
		kind     documents.Kind
		want     string
	}{
		{"no such CV", "missing", nil, documents.NotFound, "Write cv/missing.md first."},
		{"a path", "../secret", nil, documents.Invalid, "rolecall: --cv '../secret' -- name a CV in cv/, such as --cv general"},
		{"an empty CV", "empty", nil, documents.GateFailed, "Nothing built. cv/empty.md is empty."},
		{"a gate", "bare", nil, documents.GateFailed, "cv/bare.md has no '## Key Skills' block."},
		{"a blank headline", "general", &blank, documents.Invalid, "the headline parameter is empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorkspace(t)
			w.write("cv/general.md", pipelineResume)
			w.write("cv/empty.md", "\n")
			w.write("cv/bare.md", "# Alex Quinn\n")
			_, err := w.cv(t.Context(), tc.cv, tc.headline)
			wantFailure(t, err, tc.kind, tc.want)
			if got := w.pdfs("cv/out"); len(got) != 0 {
				t.Errorf("cv/out = %q", got)
			}
		})
	}
}

// Where the disk ignores case, "general" would build General.md, which is another name.
func TestBuildCVNeedsItsOwnSpelling(t *testing.T) {
	w := newWorkspace(t)
	w.write("cv/General.md", "The Owner's own.\n")
	_, err := w.cv(t.Context(), "general", nil)
	if err == nil || !strings.Contains(err.Error(), "cv/General.md") {
		t.Errorf("err = %v, want it to name cv/General.md", err)
	}
}

// Punctuation, spacing and control characters collapse to single hyphens.
func TestPDFNamesAreSafeToUpload(t *testing.T) {
	w := newWorkspace(t)
	w.meta("Developer", "  <7-Acme> : \" |   Élan ?*\x01 (AU)  ", store.StatusLead, "resume_only: true\n")
	w.doc("cover-letter.md", "")
	if _, err := w.application(t.Context(), documents.Options{SkipURLCheck: true}); err != nil {
		t.Fatal(err)
	}
	if got, want := w.pdfs("jobs/SWE/acme-developer/out"), []string{"resume-7-acme-élan-au.pdf"}; !slices.Equal(got, want) {
		t.Errorf("PDFs = %q, want %q", got, want)
	}
}

func TestPDFNamesWithNoCompanyNameCharacters(t *testing.T) {
	w := newWorkspace(t)
	w.meta("Developer", "<|?>", store.StatusLead, "resume_only: true\n")
	w.doc("cover-letter.md", "")
	if _, err := w.application(t.Context(), documents.Options{SkipURLCheck: true}); err != nil {
		t.Fatal(err)
	}
	if got, want := w.pdfs("jobs/SWE/acme-developer/out"), []string{"resume-application.pdf"}; !slices.Equal(got, want) {
		t.Errorf("PDFs = %q, want %q", got, want)
	}
}

// The company names the PDFs. The role is added only when another Application past Lead is
// to the same company.
func TestPDFNamesAddTheRoleForASecondApplicationToACompany(t *testing.T) {
	for _, c := range []struct {
		name, company, title string
		status               string
		want                 []string
	}{
		{"another Lead", "ACME", "Developer", store.StatusLead, []string{letterFile, resumeFile}},
		{"another company", "Fern", "Developer", store.StatusApplied, []string{letterFile, resumeFile}},
		{"same company", "acme", "Developer", store.StatusApplied, []string{
			"cover-letter-acme-developer.pdf", "resume-acme-developer.pdf"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorkspace(t)
			w.meta(c.title, "Acme", store.StatusLead, "")
			own := w.read("jobs/SWE/acme-developer/meta.yml")
			w.meta("Tester", c.company, c.status, "")
			w.write("jobs/SWE/other/meta.yml", w.read("jobs/SWE/acme-developer/meta.yml"))
			w.write("jobs/SWE/other/jd.md", "Another ad.\n")
			w.write("jobs/SWE/acme-developer/meta.yml", own)
			if _, err := w.application(t.Context(), documents.Options{SkipURLCheck: true}); err != nil {
				t.Fatal(err)
			}
			if got := w.pdfs("jobs/SWE/acme-developer/out"); !slices.Equal(got, c.want) {
				t.Errorf("PDFs = %q, want %q", got, c.want)
			}
		})
	}
}
