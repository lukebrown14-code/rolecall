package mcp_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestDocumentPreparationUsesPrimaryTrack(t *testing.T) {
	tools := testenv.FakeBuildTools(t)
	tools.PDFText("Alex Quinn\nalex.quinn@example.test\nPROFESSIONAL SUMMARY\nKEY SKILLS\nPython, Docker, SQL, Git, REST, CI/CD, Testing, Linux\f\f\f")
	root := t.TempDir()
	for path, body := range map[string]string{
		"workspace.json":               `{"tracks":["Platform","Delivery"],"resumePageTarget":3,"letterWordCap":240}`,
		"profile/master-profile.md":    buildProfile,
		"jobs/Platform/acme/meta.yml":  "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: Delivery\ncover_letter_requirement: omitted\nstatus_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n",
		"jobs/Delivery/other/meta.yml": "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: Platform\ncover_letter_requirement: unclear\nstatus_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n",
		"jobs/Platform/acme/jd.md":     "Maintain Python services and run Kubernetes.",
		"jobs/Delivery/other/jd.md":    "Maintain Python services and run Kubernetes.",
	} {
		writeFile(t, filepath.Join(root, path), body)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	t.Cleanup(func() { _ = s.Close() })
	session := connect(t, append(mcp.Tools(s, defaultDays), mcp.BuildTools(s, pluginDir(t))...))
	for _, tc := range []struct {
		id, track, emphasis, tone, restriction, requirement string
		steps                                               []any
	}{
		{"Platform/acme", "Delivery", "Service delivery", "Plain", "Do not mention Kubernetes", "omitted", []any{"write_resume", "build_or_attach_resume"}},
		{"Delivery/other", "Platform", "Python services", "Technical", "Do not mention on-call work", "unclear", []any{"confirm_cover_letter_requirement", "write_resume", "build_or_attach_resume"}},
	} {
		t.Run(tc.track, func(t *testing.T) {
			id := map[string]any{"id": tc.id}
			saved := callTool(t, session, "save_track_positioning", map[string]any{
				"name": tc.track, "emphasis": tc.emphasis, "tone": tc.tone, "restrictions": tc.restriction, "revision": 0,
			})
			if saved.IsError {
				t.Fatal(errorText(t, saved))
			}
			result := callTool(t, session, "get_document_preparation", id)
			if result.IsError {
				t.Fatal(errorText(t, result))
			}
			got := result.StructuredContent.(map[string]any)
			if got["track"] != tc.track || got["job_ad"] != "Maintain Python services and run Kubernetes." || got["cover_letter_requirement"] != tc.requirement {
				t.Fatalf("drafting context = %v", got)
			}
			pos := got["positioning"].(map[string]any)
			if pos["emphasis"] != tc.emphasis || pos["tone"] != tc.tone || pos["restrictions"] != tc.restriction {
				t.Fatalf("positioning = %v", pos)
			}
			limits := decode[struct {
				ResumePageTarget int `json:"resume_page_target"`
				LetterMaxWords   int `json:"letter_max_words"`
			}](t, result)
			if limits.ResumePageTarget != 3 || limits.LetterMaxWords != 240 {
				t.Fatalf("length settings = %v", got)
			}
			if !reflect.DeepEqual(got["remaining_steps"], tc.steps) {
				t.Fatalf("remaining steps = %v", got["remaining_steps"])
			}
			revision := got["revision"]
			if tc.requirement == "unclear" {
				draft := callTool(t, session, "write_document", map[string]any{
					"id": tc.id, "kind": "resume", "markdown": buildResume, "expected_revision": revision,
				})
				if draft.IsError {
					t.Fatal(errorText(t, draft))
				}
				checkResumeBuild := func() {
					t.Helper()
					packet := decode[built](t, callTool(t, session, "build_documents", id))
					if len(packet.PDFs) != 1 || !strings.Contains(strings.ToLower(packet.PDFs[0]), "resume") {
						t.Fatalf("unclear requirement: %+v", packet)
					}
					state := callTool(t, session, "get_document_preparation", id).StructuredContent.(map[string]any)
					if !reflect.DeepEqual(state["remaining_steps"], []any{"confirm_cover_letter_requirement"}) {
						t.Fatalf("after Resume build: %v", state)
					}
					revision = state["revision"]
				}
				checkResumeBuild()
				// An old letter must stay out of the packet until confirmed.
				writeFile(t, filepath.Join(root, "jobs", tc.id, "cover-letter.md"), preparationLetter)
				checkResumeBuild()
				update := callTool(t, session, "update_application", map[string]any{
					"id": tc.id, "expected_revision": revision, "fields": map[string]any{"cover_letter_requirement": "required"},
				})
				if update.IsError {
					t.Fatal(errorText(t, update))
				}
				revision = callTool(t, session, "get_document_preparation", id).StructuredContent.(map[string]any)["revision"]
			}
			write := func(kind, markdown string) {
				t.Helper()
				result := callTool(t, session, "write_document", map[string]any{
					"id": tc.id, "expected_revision": revision, "kind": kind, "markdown": markdown,
				})
				if result.IsError {
					t.Fatal(errorText(t, result))
				}
			}
			// The synthetic Harness selects a different lead story from the same
			// facts and leaves a requirement without evidence in Gaps.
			resume := buildResume + "\n## Professional Summary\n\n" + tc.emphasis + " with Python.\n"
			if tc.requirement == "omitted" {
				write("resume", strings.Replace(buildResume, "Testing", "Kubernetes", 1))
				rejected := failureOf(t, callTool(t, session, "build_documents", id))
				if rejected.Code != mcp.GateFailed || !strings.Contains(rejected.Message, "Kubernetes") {
					t.Fatalf("unsupported skill = %+v", rejected)
				}
			}
			write("resume", resume)
			write("gaps", "- Kubernetes experience has no Profile evidence.")
			wantPDFs := 1
			if tc.requirement == "unclear" {
				write("cover-letter", preparationLetter+"\n"+strings.Repeat("Python ", 241))
				rejected := failureOf(t, callTool(t, session, "build_documents", id))
				if rejected.Code != mcp.GateFailed || !strings.Contains(rejected.Message, "240") {
					t.Fatalf("letter over cap = %+v", rejected)
				}
				write("cover-letter", preparationLetter)
				wantPDFs = 2
			}
			builtPacket := decode[built](t, callTool(t, session, "build_documents", id))
			if len(builtPacket.PDFs) != wantPDFs {
				t.Fatalf("packet = %+v", builtPacket)
			}
			type preparationState struct {
				Revision string   `json:"revision"`
				Steps    []string `json:"remaining_steps"`
			}
			readiness := decode[preparationState](t, callTool(t, session, "get_document_preparation", id))
			if len(readiness.Steps) != 0 {
				t.Fatalf("steps after build = %v", readiness.Steps)
			}
			if tc.requirement != "omitted" {
				return
			}

			pdfPath := builtPacket.PDFs[0]
			originalPDF, err := os.ReadFile(filepath.Join(root, pdfPath))
			if err != nil {
				t.Fatal(err)
			}
			revision = readiness.Revision
			write("resume", resume+"\nMaintain Python services.\n")
			readiness = decode[preparationState](t, callTool(t, session, "get_document_preparation", id))
			if !reflect.DeepEqual(readiness.Steps, []string{"build_or_attach_resume"}) {
				t.Fatalf("steps after revision = %v", readiness.Steps)
			}
			decode[built](t, callTool(t, session, "build_documents", id))
			folder := filepath.Join(root, "jobs", tc.id)
			for name, original := range map[string][]byte{"resume.md": []byte(resume), "out/" + filepath.Base(pdfPath): originalPDF} {
				history, err := s.DocumentHistory(folder, name)
				if err != nil || len(history) < 2 {
					t.Fatalf("history %s: %v, %v", name, history, err)
				}
				prior, err := s.ReadDocumentVersion(folder, name, history[1].ID)
				if err != nil || !bytes.Equal(prior, original) {
					t.Fatalf("previous %s was not retained: %v", name, err)
				}
			}

		})
	}
}

// A summary ad must warn when preparing Documents, and never block them. A full ad
// must not.
func TestDocumentPreparationWarnsOnSummaryAd(t *testing.T) {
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
			}](t, callTool(t, session, "get_document_preparation", map[string]any{"id": "SWE/acme"}))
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

// An archived Application's summary ad still warns, but the warning cannot tell the client
// to update_jd, because the archive refuses writes.
func TestDocumentPreparationArchivedSummaryAdWarnsWithoutUpdateJD(t *testing.T) {
	session, root, _ := buildSession(t)
	if r := callTool(t, session, "update_jd", map[string]any{"id": "SWE/acme", "jd_markdown": "Acme needs a developer.\n", "jd_completeness": "summary"}); r.IsError {
		t.Fatal(errorText(t, r))
	}
	// Move the Application into the read-only archive.
	if err := os.Rename(filepath.Join(root, "jobs", "SWE"), filepath.Join(root, "jobs", "_archive")); err != nil {
		t.Fatal(err)
	}
	sqlExec(t, root, "UPDATE applications SET folder='jobs/_archive/acme'")
	got := decode[struct {
		Warnings []string `json:"warnings"`
	}](t, callTool(t, session, "get_document_preparation", map[string]any{"id": "_archive/acme"}))
	if len(got.Warnings) != 1 {
		t.Fatalf("warnings = %v, want one", got.Warnings)
	}
	if !strings.Contains(got.Warnings[0], "read-only archive") {
		t.Errorf("warning should say the archive cannot be replaced: %s", got.Warnings[0])
	}
	if strings.Contains(got.Warnings[0], "update_jd") {
		t.Errorf("archived warning must not tell the client to update_jd: %s", got.Warnings[0])
	}
}

const preparationLetter = `Acme — Engineer

Dear Acme team,

I can help maintain your Python services.

Kind regards,
Alex Quinn
`

func TestAttachedResumeCompletesReadinessWithoutDraft(t *testing.T) {
	s := fixtureStore(t)
	const id = "SWE/fern"
	folder := inJobs(s.Root(), id)
	if err := s.Patch(folder, map[string]string{store.KeyCoverLetterRequirement: store.LetterOmitted}); err != nil {
		t.Fatal(err)
	}
	slot, err := store.ApplicationSlot(folder, store.AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := store.ReadUpload("Resume.pdf", strings.NewReader("%PDF-1.7\nexample\n%%EOF"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Attach(slot, pdf, ""); err != nil {
		t.Fatal(err)
	}
	session := newSession(t, s, "")
	args := map[string]any{"id": id}
	docs := decode[getOut](t, callTool(t, session, "get_application", args)).Documents
	if docs.State != store.DocsReady || docs.Steps != "2/2" || docs.Resume.Written || docs.Resume.Built {
		t.Errorf("attached Resume: %+v", docs)
	}
	prep := decode[struct {
		Remaining []string `json:"remaining_steps"`
	}](t, callTool(t, session, "get_document_preparation", args))
	if prep.Remaining == nil || len(prep.Remaining) != 0 {
		t.Errorf("remaining steps: %#v", prep.Remaining)
	}
	rows := decode[listOut](t, callTool(t, session, "list_applications", map[string]any{}))
	for _, r := range rows.Applications {
		if r.ID == id {
			if r.ReadySteps != docs.Steps {
				t.Errorf("listed %s, detail %s", r.ReadySteps, docs.Steps)
			}
			return
		}
	}
	t.Fatal("missing application")
}
