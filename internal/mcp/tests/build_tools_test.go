package mcp_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const buildResume = `## Key Skills

Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux
`

const buildProfile = `## Contact

| Field | Value |
| :-- | :-- |
| Name | Alex Quinn |
| Email | alex.quinn@example.test |

## Headlines

| Track | Headline |
| :-- | :-- |
| SWE | Full Stack Software Engineer |
| General | Software Engineer |

## Key Skills keyword pool

Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux
`

// buildSession serves the build tools on a temp Workspace with one Lead that is Resume
// only, with stand-ins for pandoc and typst.
func buildSession(t *testing.T) (session *sdk.ClientSession, root string, tools *testenv.BuildTools) {
	t.Helper()
	return buildSessionOn(t, nil)
}

// buildSessionOn is buildSession with a Store that publishes through files; nil is the OS.
func buildSessionOn(t *testing.T, files store.FileSystem) (session *sdk.ClientSession, root string, tools *testenv.BuildTools) {
	t.Helper()
	return buildSessionWith(t, files, nil)
}

// buildSessionWith is buildSessionOn with extra files in the Workspace before it is imported:
// the settings and the Profile live in SQLite from then on, so a test sets them here.
func buildSessionWith(t *testing.T, files store.FileSystem, extra map[string]string) (session *sdk.ClientSession, root string, tools *testenv.BuildTools) {
	t.Helper()
	tools = testenv.FakeBuildTools(t)
	populateBase := func(dir string) error {
		for rel, text := range map[string]string{
			"workspace.json":            `{"tracks":["SWE"]}`,
			"profile/master-profile.md": buildProfile,
			"cv/general.md":             buildResume,
			"jobs/SWE/acme/meta.yml": "schema: 1\ntitle: Developer\ncompany: Acme\ntrack: SWE\nresume_only: true\n" +
				"status_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n",
			"jobs/SWE/acme/jd.md":     "Acme needs a developer.\n",
			"jobs/SWE/acme/resume.md": buildResume,
		} {
			path := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	if len(extra) == 0 {
		root = testenv.ImportedWorkspace(t, "mcp-build-base", populateBase)
	} else {
		root = t.TempDir()
		if err := populateBase(root); err != nil {
			t.Fatal(err)
		}
		for rel, text := range extra {
			writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), text)
		}
		imported, err := store.OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		testenv.AllowGuardrails(t, imported)
		if err := imported.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.OpenWithFileSystem(root, files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server := mcp.NewServer("1.2.3", mcp.Tools(s, defaultDays))
	mcp.AddTools(server, mcp.BuildTools(s, pluginDir(t)))
	connected, err := server.Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connected.Close() })
	session, err = sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, root, tools
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

type built struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	PDFs         []string `json:"pdfs"`
	GateResults  []string `json:"gate_results"`
	MovedToDraft bool     `json:"moved_to_draft"`
}

// metaWithCompleteness is buildSession's SWE/acme meta.yml with a jd_completeness line;
// completeness "" omits the key, so the ad's completeness is unknown.
func metaWithCompleteness(completeness string) string {
	line := ""
	if completeness != "" {
		line = "jd_completeness: \"" + completeness + "\"\n"
	}
	return "schema: 1\ntitle: Developer\ncompany: Acme\ntrack: SWE\nresume_only: true\n" + line +
		"status_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n"
}

// A summary ad must warn when building Documents, and never block the build. A full ad
// must not.
func TestBuildDocumentsWarnsOnSummaryAd(t *testing.T) {
	for _, tc := range []struct {
		name, completeness string
	}{
		{"full", "full"},
		{"summary", "summary"},
		{"blurb", "blurb"},
		{"empty", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, _, _ := buildSessionWith(t, nil, map[string]string{"jobs/SWE/acme/meta.yml": metaWithCompleteness(tc.completeness)})
			got := decode[struct {
				Warnings []string `json:"warnings"`
			}](t, callTool(t, session, "build_documents", map[string]any{"id": "SWE/acme"}))
			if tc.completeness == "full" {
				if len(got.Warnings) != 0 {
					t.Fatalf("full ad warned: %v", got.Warnings)
				}
				return
			}
			if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "jd_completeness: full only when fetch_ad reports the whole ad") {
				t.Fatalf("warnings = %v, want one advising to check the fetch", got.Warnings)
			}
		})
	}
}

func TestBuildDocuments(t *testing.T) {
	session, root, _ := buildSession(t)
	got := decode[built](t, callTool(t, session, "build_documents", map[string]any{"id": "SWE/acme"}))
	want := "jobs/SWE/acme/out/Alex Quinn Resume Acme Developer.pdf"
	if got.ID != "SWE/acme" || !slices.Equal(got.PDFs, []string{want}) || !got.MovedToDraft {
		t.Errorf("build_documents = %+v", got)
	}
	for _, line := range []string{"key skills: 8 keywords, all evidenced", "facts: ok", "status: Lead -> Draft"} {
		if !slices.Contains(got.GateResults, line) {
			t.Errorf("gate_results lack %q: %q", line, got.GateResults)
		}
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(want))); err != nil {
		t.Error(err)
	}
}

func TestBuildCVTool(t *testing.T) {
	session, root, _ := buildSession(t)
	got := decode[built](t, callTool(t, session, "build_cv", map[string]any{"name": "general", "headline": "Principal Engineer"}))
	want := "cv/out/general/Alex Quinn Resume.pdf"
	if got.Name != "general" || !slices.Equal(got.PDFs, []string{want}) {
		t.Errorf("build_cv = %+v", got)
	}
	source, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(want)))
	if err != nil || !strings.Contains(string(source), "Principal Engineer") {
		t.Errorf("the headline was not used: %v", err)
	}
}

// A failed build is a coded error: the gate's own words for a gate, and never what
// pandoc or typst printed.
func TestBuildToolFailures(t *testing.T) {
	const secret = "ZEBRA-DOCUMENT-LINE"
	for _, tc := range []struct {
		name  string
		tool  string
		args  map[string]any
		setup func(root string, tools *testenv.BuildTools)
		code  mcp.Code
		want  string
	}{
		{"a gate", "build_documents", map[string]any{"id": "SWE/acme"}, func(root string, _ *testenv.BuildTools) {
			writeFile(t, filepath.Join(root, "jobs", "SWE", "acme", "resume.md"), "No skills.\n")
		}, mcp.GateFailed, "resume.md has no '## Key Skills' block"},
		{"typst", "build_documents", map[string]any{"id": "SWE/acme"}, func(_ string, tools *testenv.BuildTools) {
			tools.Fail("typst", secret)
		}, mcp.ExternalFailed, "typst failed on resume.md. Its output is withheld"},
		{"pandoc", "build_cv", map[string]any{"name": "general"}, func(_ string, tools *testenv.BuildTools) {
			tools.Fail("pandoc", secret)
		}, mcp.ExternalFailed, "pandoc failed on cv/general.md. Its output is withheld"},
		{"malformed", "build_documents", map[string]any{"id": "SWE/acme"}, func(root string, _ *testenv.BuildTools) {
			breakRecord(t, root, "SWE/acme")
		}, mcp.Malformed, "jobs/SWE/acme: cannot be read"},
		{"a link out", "build_documents", map[string]any{"id": "SWE/acme"}, func(root string, _ *testenv.BuildTools) {
			outside := filepath.Join(t.TempDir(), "outside.md")
			writeFile(t, outside, secret)
			resume := filepath.Join(root, "jobs", "SWE", "acme", "resume.md")
			if err := os.Remove(resume); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, resume); err != nil {
				t.Fatal(err)
			}
		}, mcp.Invalid, "leads outside the Workspace"},
		{"an id outside jobs/", "build_documents", map[string]any{"id": "../acme"}, nil, mcp.Invalid, "id must not hold"},
		{"no such Application", "build_documents", map[string]any{"id": "SWE/nope"}, nil, mcp.NotFound, "does not exist"},
		{"no such CV", "build_cv", map[string]any{"name": "nope"}, nil, mcp.NotFound, "Write cv/nope.md first."},
		{"a CV name that is a path", "build_cv", map[string]any{"name": "../x"}, nil, mcp.Invalid, "name a CV in cv/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, root, tools := buildSession(t)
			if tc.setup != nil {
				tc.setup(root, tools)
			}
			result := callTool(t, session, tc.tool, tc.args)
			got := failureOf(t, result)
			if got.Code != tc.code || !strings.Contains(got.Message, tc.want) {
				t.Errorf("failure = %+v, want %s %q", got, tc.code, tc.want)
			}
			if strings.Contains(errorText(t, result), secret) {
				t.Errorf("the error repeated file or tool text: %s", errorText(t, result))
			}
		})
	}
}

// A Lead's Status changes, so build_documents asks the Owner first.
func TestBuildToolAnnotations(t *testing.T) {
	session, _, _ := buildSession(t)
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	destructive := map[string]bool{}
	for _, tool := range list.Tools {
		if strings.HasPrefix(tool.Name, "build_") {
			destructive[tool.Name] = *tool.Annotations.DestructiveHint
		}
	}
	if len(destructive) != 2 || !destructive["build_documents"] || destructive["build_cv"] {
		t.Errorf("destructiveHint = %v", destructive)
	}
}

func TestBuildResumePageTargetOverride(t *testing.T) {
	session, _, tools := buildSessionWith(t, nil, map[string]string{"workspace.json": `{"tracks":["SWE"],"resumePageTarget":3}`})
	tools.PDFText("Alex Quinn\nalex.quinn@example.test\nKEY SKILLS\nPython, Docker, SQL, Git, REST, CI/CD, Testing, Linux\f\f\f")
	for _, run := range []struct {
		tool string
		args map[string]any
		warn bool
	}{
		{"build_documents", map[string]any{"id": "SWE/acme"}, false},
		{"build_documents", map[string]any{"id": "SWE/acme", "resume_page_target": 2}, true},
		{"build_cv", map[string]any{"name": "general", "resume_page_target": 2}, true},
		{"build_documents", map[string]any{"id": "SWE/acme"}, false},
	} {
		result := decode[built](t, callTool(t, session, run.tool, run.args))
		if len(result.PDFs) != 1 || slices.Contains(result.GateResults, "OVERFLOW: 3 pages, Resume target is 2.") != run.warn {
			t.Fatalf("%s %v: %+v", run.tool, run.args, result)
		}
	}
}

func TestTemplatePresetResetAndFailedEdit(t *testing.T) {
	session, root, _ := buildSession(t)
	buildCV := func(args map[string]any) string {
		t.Helper()
		args["name"] = "general"
		got := decode[built](t, callTool(t, session, "build_cv", args))
		pdf, err := os.ReadFile(filepath.Join(root, got.PDFs[0]))
		if err != nil {
			t.Fatal(err)
		}
		return string(pdf)
	}
	const sizeDefault = "size: 10pt, fill: ink, lang: \"en\", region: \"au\""
	const sizeLarge = "size: 11pt, fill: ink, lang: \"en\", region: \"au\""
	before := buildCV(map[string]any{})
	if !strings.Contains(before, sizeDefault) {
		t.Fatal("default build lacks the Australian English text declaration")
	}
	legacyPath := filepath.Join(root, "templates", "resume.typ")
	shipped, err := os.ReadFile(filepath.Join(pluginDir(t), "templates", "resume.typ"))
	if err != nil {
		t.Fatal(err)
	}
	legacy := string(shipped) + "\n// Existing Workspace override\n"
	writeFile(t, legacyPath, legacy)
	legacyPDF := buildCV(map[string]any{})
	if !strings.Contains(legacyPDF, "Existing Workspace override") {
		t.Fatal("existing override did not apply before an explicit preset")
	}
	revision := func() string {
		t.Helper()
		type state struct {
			Revision string `json:"revision"`
		}
		return decode[state](t, callTool(t, session, "get_template_settings", map[string]any{})).Revision
	}
	save := func(preset string) *sdk.CallToolResult {
		return callTool(t, session, "set_template_preset", map[string]any{"preset": preset, "expected_revision": revision()})
	}
	if result := save("large_text"); result.IsError {
		t.Fatal(errorText(t, result))
	}
	unchanged := func(want string) {
		t.Helper()
		pdf, err := os.ReadFile(filepath.Join(root, "cv/out/general/Alex Quinn Resume.pdf"))
		if err != nil || string(pdf) != want {
			t.Fatalf("previous build changed: %v", err)
		}
	}
	unchanged(legacyPDF)
	large := buildCV(map[string]any{})
	if !strings.Contains(large, sizeLarge) {
		t.Fatal("saved preset did not apply")
	}
	if result := save("arbitrary_typst_code"); !result.IsError {
		t.Fatal("accepted an unsupported preset")
	}
	unchanged(large)
	if got := buildCV(map[string]any{}); got != large {
		t.Fatal("failed edit changed the saved preset")
	}
	if got := buildCV(map[string]any{"template_preset": "default"}); got != before {
		t.Fatal("one-off default did not apply")
	}
	if got := buildCV(map[string]any{}); got != large {
		t.Fatal("one-off preset changed the saved preset")
	}
	if result := save("default"); result.IsError {
		t.Fatal(errorText(t, result))
	}
	unchanged(large)
	if got := buildCV(map[string]any{}); got != before {
		t.Fatal("reset did not restore the shipped default")
	}
	preserved, err := os.ReadFile(legacyPath)
	if err != nil || string(preserved) != legacy {
		t.Fatalf("reset changed the existing Workspace Template: %v", err)
	}
}
