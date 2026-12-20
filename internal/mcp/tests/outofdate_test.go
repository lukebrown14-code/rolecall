package mcp_test

// write_document warns when it leaves a PDF out of date, and a move to Applied is then
// refused unless forced (SCHEMA.md, Documents state).

import (
	"os"
	"strings"
	"testing"
	"time"
)

type writeDocumentOut struct {
	Warning string `json:"warning"`
}

type documentsOut struct {
	Documents struct {
		State  string `json:"state"`
		Steps  string `json:"steps"`
		Resume struct {
			Built     bool `json:"built"`
			OutOfDate bool `json:"out_of_date"`
		} `json:"resume"`
	} `json:"documents"`
}

func TestWriteDocumentLeavingAPDFOutOfDate(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	const id = "SWE/docs-ready"
	folder := inJobs(root, id)
	built := time.Date(2026, time.October, 1, 9, 0, 0, 0, time.UTC)
	stamp := func(path string, at time.Time) {
		t.Helper()
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(folder + "/out")
	if err != nil || len(entries) == 0 {
		t.Fatalf("docs-ready has no PDFs: %v", err)
	}
	for _, e := range entries {
		stamp(folder+"/out/"+e.Name(), built)
	}
	stamp(folder+"/resume.md", built.Add(-time.Hour))
	stamp(folder+"/cover-letter.md", built.Add(-time.Hour))
	write := func(kind, markdown string) string {
		t.Helper()
		return decode[writeDocumentOut](t, callTool(t, session, "write_document",
			map[string]any{"id": id, "kind": kind, "markdown": markdown})).Warning
	}
	get := func() documentsOut {
		t.Helper()
		return decode[documentsOut](t, callTool(t, session, "get_application", map[string]any{"id": id}))
	}

	// The same text again is no change: the file is left as it was.
	same := read(t, folder+"/resume.md")
	if warning := write("resume", same); warning != "" {
		t.Errorf("the same text again warned: %q", warning)
	}
	if info, err := os.Stat(folder + "/resume.md"); err != nil || !info.ModTime().Equal(built.Add(-time.Hour)) {
		t.Errorf("the same text again was written: %v %v", info, err)
	}
	if warning := write("gaps", "- a gap"); warning != "" {
		t.Errorf("gaps warned: %q", warning)
	}
	if got := get().Documents; got.State != "Ready" || got.Resume.OutOfDate {
		t.Errorf("before: %+v", got)
	}

	warning := write("resume", "# Newer text")
	if !strings.Contains(warning, "resume.md") || !strings.Contains(warning, "out of date") || !strings.Contains(warning, "build_documents") {
		t.Errorf("warning = %q", warning)
	}
	got := get().Documents
	if got.State != "Written" || got.Steps != "3/4" || !got.Resume.Built || !got.Resume.OutOfDate {
		t.Errorf("after: %+v, want Written, 3/4 and the resume out of date", got)
	}
	refusal := refuses(t, session, root, "move_application", map[string]any{"id": id, "status": "Applied"}, "refused")
	for _, want := range []string{"Resume PDF out of date", "build it again", "force"} {
		if !strings.Contains(refusal.Message, want) {
			t.Errorf("refusal = %q, want %q", refusal.Message, want)
		}
	}
	if out := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": id, "status": "Applied", "force": true})); !out.Moved {
		t.Errorf("forced: %+v", out)
	}
}
