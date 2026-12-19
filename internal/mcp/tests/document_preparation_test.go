package mcp_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestDocumentPreparationUsesPrimaryTrack(t *testing.T) {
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
	t.Cleanup(func() { _ = s.Close() })
	session := connect(t, mcp.Tools(s, defaultDays))
	for _, tc := range []struct {
		id, track, emphasis, tone, restriction, requirement string
		steps                                               []any
	}{
		{"Platform/acme", "Delivery", "Service delivery", "Plain", "Do not mention Docker", "omitted", []any{"write_resume", "build_or_attach_resume"}},
		{"Delivery/other", "Platform", "Python services", "Technical", "Do not mention CI/CD", "unclear", []any{"confirm_cover_letter_requirement", "write_resume", "build_or_attach_resume"}},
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
		})
	}
}
