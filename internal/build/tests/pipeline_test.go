package build_test

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/build"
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
	resumeFile = "Alex Quinn Resume Acme Developer.pdf"
	letterFile = "Alex Quinn Acme Developer Cover Letter.pdf"
)

// workspace is a Workspace with one Lead whose Documents pass every gate.
type workspace struct {
	t            *testing.T
	root, folder string
	store        *store.Store
	tools        *testenv.BuildTools
	builder      build.Builder
}

func newWorkspace(t *testing.T) *workspace {
	t.Helper()
	w := &workspace{t: t, root: t.TempDir(), tools: testenv.FakeBuildTools(t)}
	w.folder = filepath.Join(w.root, "jobs", "SWE", "acme-developer")
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	w.write("profile/master-profile.md", pipelineProfile)
	w.meta("Developer", "Acme", store.StatusLead, "")
	w.doc("jd.md", "Acme needs a developer.\n")
	w.doc("resume.md", pipelineResume)
	w.doc("cover-letter.md", pipelineLetter)
	s, err := store.Open(w.root)
	if err != nil {
		t.Fatal(err)
	}
	w.store = s
	w.builder = build.Builder{Store: s, Plugin: plugin, Transport: answers{}}
	return w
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
	w.write("jobs/SWE/acme-developer/"+name, text)
}

func (w *workspace) meta(title, company, status, extra string) {
	w.t.Helper()
	w.doc("meta.yml", "schema: 1\ntitle: "+strconv.Quote(title)+"\ncompany: "+strconv.Quote(company)+
		"\ntrack: SWE\nlegacy_key: \"kept\" # unknown\n"+extra+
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

func (w *workspace) metaText() string { return w.read("jobs/SWE/acme-developer/meta.yml") }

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

func (w *workspace) build(opts build.Options) (build.Result, error) {
	return w.builder.Application(w.t.Context(), w.folder, opts)
}

func (w *workspace) mustBuild() build.Result {
	w.t.Helper()
	result, err := w.build(build.Options{})
	if err != nil {
		w.t.Fatalf("build: %v\n%s", err, strings.Join(result.Notes, "\n"))
	}
	return result
}

// failure builds, wants it to stop for kind with each of texts in the message, and
// checks nothing was published and meta.yml did not change.
func (w *workspace) failure(kind build.Kind, texts ...string) {
	w.t.Helper()
	before := w.metaText()
	published := w.pdfs(outDir)
	_, err := w.build(build.Options{})
	wantFailure(w.t, err, kind, texts...)
	if got := w.metaText(); got != before {
		w.t.Errorf("a failed build changed meta.yml:\n%s", got)
	}
	if got := w.pdfs(outDir); !slices.Equal(got, published) {
		w.t.Errorf("a failed build changed out/: %q, was %q", got, published)
	}
}

func wantFailure(t *testing.T, err error, kind build.Kind, texts ...string) {
	t.Helper()
	var failure *build.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("error = %v, want a *build.Failure", err)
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
	w.write("workspace.json", `{"contactOmit": {"SWE": ["GitHub"]}}`)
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
		w.write("workspace.json", `{"contactOmit": `+value+`}`)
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
	w.failure(build.GateFailed, "resume.typ is missing the {{BODY}} marker.")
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
	w.failure(build.GateFailed, "Gate: cover-letter.md is empty.")

	w.meta("Developer", "Acme", store.StatusLead, "resume_only: true\n")
	result := w.mustBuild()
	if got := w.pdfs(outDir); !slices.Equal(got, []string{resumeFile}) || !result.MovedToDraft {
		t.Errorf("out/ = %q, %+v", got, result)
	}
	if !slices.Contains(result.Notes, "  skip  cover-letter.md is empty -- ask the agent to write it first") {
		t.Errorf("notes = %q", result.Notes)
	}
}

func TestBuildWithNothingWrittenStaysALead(t *testing.T) {
	w := newWorkspace(t)
	w.meta("Developer", "Acme", store.StatusLead, "resume_only: true\n")
	w.doc("resume.md", "")
	w.doc("cover-letter.md", "")
	w.failure(build.GateFailed, "Nothing built. Write resume.md and cover-letter.md first.")
}

func TestBuildFailuresPublishNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*workspace)
		kind  build.Kind
		want  []string
	}{
		{"a later letter gate", func(w *workspace) {
			w.doc("cover-letter.md", strings.Replace(pipelineLetter, "Acme needs", "I am passionate about", 1))
		}, build.GateFailed, []string{"banned phrase"}},
		{"contact gate", func(w *workspace) {
			w.write("profile/master-profile.md", "## Contact\n\n| Name | Alex Quinn |\n")
		}, build.GateFailed, []string{"contact gate: profile/master-profile.md has no Email"}},
		{"pandoc fails", func(w *workspace) { w.tools.Fail("pandoc", "bad input") },
			build.ExternalFailed, []string{"pandoc failed on resume.md:", "bad input"}},
		{"typst fails on the second Document", func(w *workspace) { w.tools.FailOn("typst", "Cover Letter", "boom") },
			build.ExternalFailed, []string{"typst failed on cover-letter.md:", "boom"}},
		{"typst wants a package", func(w *workspace) { w.tools.Fail("typst", "failed to download package") },
			build.ExternalFailed, []string{"A build loads no Typst packages."}},
		{"the PDF lacks the Contact", func(w *workspace) { w.tools.PDFText("Someone Else\n") },
			build.GateFailed, []string{"resume.md fails the contact gate: the Profile name 'Alex Quinn'"}},
		{"the PDF text fails the ATS check", func(w *workspace) {
			w.tools.PDFText("Alex Quinn\nalex.quinn@example.test\nProfessional Summary\n")
		}, build.GateFailed, []string{"fails the ATS check"}},
		{"a title that is not a file name", func(w *workspace) { w.meta("DevOps/Platform", "Acme", store.StatusLead, "") },
			build.GateFailed, []string{"the PDF name 'Alex Quinn Resume Acme DevOps/Platform.pdf' is not a file name"}},
		{"a company that climbs out", func(w *workspace) {
			w.meta("Developer", "../../x", store.StatusLead, "resume_only: true\n")
			w.doc("cover-letter.md", "")
		}, build.GateFailed, []string{"is not a file name"}},
		{"malformed meta.yml", func(w *workspace) { w.doc("meta.yml", "schema: 1\ntitle: Developer\nstatus_log:\n  nonsense\n") },
			build.Malformed, []string{"meta.yml is malformed and was not touched"}},
		{"no jd.md", func(w *workspace) {
			if err := os.Remove(filepath.Join(w.folder, "jd.md")); err != nil {
				w.t.Fatal(err)
			}
		}, build.NotFound, []string{"does not look like an Application folder (no jd.md)."}},
		{"a Document that is not UTF-8", func(w *workspace) { w.doc("resume.md", "\xff\xfe") },
			build.ExternalFailed, []string{"is not UTF-8 text"}},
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
	for _, rel := range []string{"jobs/SWE/acme-developer/resume.md", "templates/resume.typ", "profile/projects.md"} {
		w := newWorkspace(t)
		path := filepath.Join(w.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(path)
		if err := os.Symlink(secret, path); err != nil {
			t.Fatal(err)
		}
		_, err := w.build(build.Options{})
		if !errors.Is(err, store.ErrOutsideWorkspace) || strings.Contains(err.Error(), "ZEBRA") {
			t.Errorf("%s: %v", rel, err)
		}
		if got := w.pdfs(outDir); len(got) != 0 {
			t.Errorf("%s: built %q", rel, got)
		}
	}

	w := newWorkspace(t)
	if err := os.Symlink(outside, filepath.Join(w.folder, "out")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.build(build.Options{}); !errors.Is(err, store.ErrOutsideWorkspace) {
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
		"UNDERFULL: 1 page.",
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
		w.doc("resume.md", pipelineResume+"\nSee [me](https://a.test/p) and https://b.test/q.\n")
		w.builder.Transport = a
		return w
	}
	t.Run("a dead link", func(t *testing.T) {
		w := withLinks(t, answers{"https://a.test/p": 404, "https://b.test/q": 410})
		w.failure(build.GateFailed, "dead link(s):\n    - https://a.test/p in resume.md: https://a.test/p -- HTTP Error 404: Not Found",
			"https://b.test/q in resume.md", "build with --skip-url-check.")
		if result, err := w.build(build.Options{SkipURLCheck: true}); err != nil || strings.Contains(strings.Join(result.Notes, "\n"), "links:") {
			t.Errorf("skipping the check: %v %q", err, result.Notes)
		}
	})
	t.Run("an unreachable one among others", func(t *testing.T) {
		withLinks(t, answers{"https://a.test/p": 0}).failure(build.GateFailed, "https://a.test/p -- no route to host")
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

// The default fetcher refuses a local address, and says so as unverified, not dead.
func TestBuildDoesNotFetchALocalLink(t *testing.T) {
	w := newWorkspace(t)
	w.builder.Transport = nil
	w.doc("resume.md", pipelineResume+"\nSee http://127.0.0.1:9/a and http://169.254.169.254/latest\n")
	notes := strings.Join(w.mustBuild().Notes, "\n")
	for _, url := range []string{"http://127.0.0.1:9/a", "http://169.254.169.254/latest"} {
		if want := "WARNING: " + url + " could not be verified (local network address, not fetched)."; !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
}

func TestBuildNeedsItsTools(t *testing.T) {
	w := newWorkspace(t)
	t.Setenv("PATH", t.TempDir())
	w.failure(build.ExternalFailed, "pandoc not found. Run: brew install pandoc typst poppler")
}

func TestBuildCV(t *testing.T) {
	w := newWorkspace(t)
	w.write("cv/general.md", pipelineResume)
	w.write("cv/long_version.md", pipelineResume)
	w.write("cv/out/general/Old Name Resume.pdf", "old")
	before := w.metaText()

	result, err := w.builder.CV(t.Context(), "general", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.pdfs("cv/out/general"); !slices.Equal(got, []string{"Alex Quinn Resume.pdf"}) {
		t.Errorf("cv/out/general = %q", got)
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
		if _, err := w.builder.CV(t.Context(), name, &headline); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := w.pdfs("cv/out/long_version"); !slices.Equal(got, []string{"Alex Quinn Resume Long Version.pdf"}) {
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
			s, err := store.Open(tc.dir + filepath.Base(w.root))
			if err != nil {
				t.Fatal(err)
			}
			w.builder.Store = s
			cv, err := w.builder.CV(t.Context(), "general", nil)
			if err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(s.Root(), "jobs", "SWE", "acme-developer")
			application, err := w.builder.Application(t.Context(), folder, build.Options{})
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
		kind     build.Kind
		want     string
	}{
		{"no such CV", "missing", nil, build.NotFound, "Write cv/missing.md first."},
		{"a path", "../secret", nil, build.Invalid, "rolecall: --cv '../secret' -- name a CV in cv/, such as --cv general"},
		{"an empty CV", "empty", nil, build.GateFailed, "Nothing built. cv/empty.md is empty."},
		{"a gate", "bare", nil, build.GateFailed, "cv/bare.md has no '## Key Skills' block."},
		{"a blank headline", "general", &blank, build.Invalid, "--headline is empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorkspace(t)
			w.write("cv/general.md", pipelineResume)
			w.write("cv/empty.md", "\n")
			w.write("cv/bare.md", "# Alex Quinn\n")
			_, err := w.builder.CV(t.Context(), tc.cv, tc.headline)
			wantFailure(t, err, tc.kind, tc.want)
			if got := w.pdfs("cv/out"); len(got) != 0 {
				t.Errorf("cv/out = %q", got)
			}
		})
	}
}
