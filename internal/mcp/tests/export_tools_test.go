package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	downloadName "github.com/lukebrown14-code/rolecall/internal/downloads"
	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

func TestExportPDF(t *testing.T) {
	t.Parallel()
	s, folder := browserWorkspace(t)
	downloads := t.TempDir()
	session := connect(t, mcp.Tools(s, defaultDays, mcp.WithDownloads(func() (string, error) { return downloads, nil })))
	export := func(document, source string) (paths []string, outOfDate bool) {
		t.Helper()
		result := callTool(t, session, "export_pdf", map[string]any{"id": "SWE/fern", "document": document, "source": source})
		if result.IsError {
			t.Fatal(errorText(t, result))
		}
		out := result.StructuredContent.(map[string]any)
		for _, p := range out["paths"].([]any) {
			paths = append(paths, p.(string))
		}
		return paths, out["out_of_date"].(bool)
	}
	refused := func(args map[string]any) {
		t.Helper()
		if result := callTool(t, session, "export_pdf", args); !result.IsError {
			t.Fatalf("%v: not refused", args)
		}
	}
	holds := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", path, data, err)
		}
	}

	// Nothing prepared or sent yet, and no other input is taken.
	refused(map[string]any{"id": "SWE/fern", "document": "resume", "source": "prepared"})
	refused(map[string]any{"id": "SWE/fern", "document": "resume", "source": "sent"})
	refused(map[string]any{"id": "SWE/fern", "document": "notes"})
	refused(map[string]any{"id": "SWE/fern", "document": "resume", "path": downloads})

	// An existing file and a symlink are left alone.
	outside := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(filepath.Join(downloads, "Resume.pdf"), []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(downloads, "Resume (2).pdf")); err != nil {
		t.Fatal(err)
	}
	paths, _ := export("resume", "")
	if len(paths) != 1 || paths[0] != filepath.Join(downloads, "Resume (3).pdf") {
		t.Fatalf("paths = %v", paths)
	}
	holds(paths[0], browserPDF)
	holds(filepath.Join(downloads, "Resume.pdf"), "theirs")
	if _, err := os.Lstat(outside); !os.IsNotExist(err) {
		t.Fatal("wrote through a symlink", err)
	}

	prepared := callTool(t, session, "browser_submission", map[string]any{"id": "SWE/fern", "action": "prepare"})
	if prepared.IsError {
		t.Fatal(errorText(t, prepared))
	}
	paths, old := export("cover-letter", "prepared")
	if len(paths) != 1 || old {
		t.Fatalf("prepared = %v, %v", paths, old)
	}
	holds(paths[0], "%PDF-1.4\nLetter\n%%EOF")

	// The Document changes after the build, and after the preparation.
	later := time.Now().Add(time.Hour)
	for _, name := range []string{"resume.md", "out/Resume.pdf"} {
		at := later
		if name == "out/Resume.pdf" {
			at = later.Add(-30 * time.Minute)
		}
		path := filepath.Join(folder, name)
		if filepath.Ext(name) == ".md" {
			if err := os.WriteFile(path, []byte("# Sam\n\nEdited.\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{"build", "prepared"} {
		if _, old := export("resume", source); !old {
			t.Errorf("%s: not reported out of date", source)
		}
	}

	cancelled := callTool(t, session, "browser_submission", map[string]any{"id": "SWE/fern", "action": "cancel", "attempt": prepared.StructuredContent.(map[string]any)["attempt"]})
	if cancelled.IsError {
		t.Fatal(errorText(t, cancelled))
	}
	if _, err := s.Move(folder, "Applied", time.Now()); err != nil {
		t.Fatal(err)
	}
	paths, _ = export("resume", "sent")
	if len(paths) != 1 {
		t.Fatalf("sent = %v", paths)
	}
	holds(paths[0], browserPDF)

	if err := os.Remove(filepath.Join(folder, "out", "Resume.pdf")); err != nil {
		t.Fatal(err)
	}
	refused(map[string]any{"id": "SWE/fern", "document": "resume"})
}

// sentWorkspace is browserWorkspace with more files in place, moved to Applied, and an
// export_pdf call for the sent Resume.
func sentWorkspace(t *testing.T, files ...string) (folder, downloads string, export func() *sdk.CallToolResult) {
	t.Helper()
	s, folder := browserWorkspace(t)
	for _, name := range files {
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("%PDF-1.7\n"+name+"\n%%EOF"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Move(folder, "Applied", time.Now()); err != nil {
		t.Fatal(err)
	}
	downloads = t.TempDir()
	session := connect(t, mcp.Tools(s, defaultDays, mcp.WithDownloads(func() (string, error) { return downloads, nil })))
	return folder, downloads, func() *sdk.CallToolResult {
		return callTool(t, session, "export_pdf", map[string]any{"id": "SWE/fern", "document": "resume", "source": "sent"})
	}
}

func TestExportSentPDFPrefersTheAttachedFile(t *testing.T) {
	t.Parallel()
	_, downloads, export := sentWorkspace(t, "attached/resume/Mine.pdf")
	result := export()
	if result.IsError {
		t.Fatal(errorText(t, result))
	}
	entries, err := os.ReadDir(downloads)
	if err != nil || len(entries) != 1 || entries[0].Name() != "Mine.pdf" {
		t.Fatalf("exported %v, %v", entries, err)
	}
}

func TestExportSentPDFReportsAMissingFile(t *testing.T) {
	t.Parallel()
	folder, _, export := sentWorkspace(t)
	if err := os.Remove(filepath.Join(folder, "sent", "out", "Resume.pdf")); err != nil {
		t.Fatal(err)
	}
	if result := export(); !result.IsError || !strings.Contains(errorText(t, result), "is missing") {
		t.Fatalf("result = %+v", result)
	}
}

func TestExportPDFRemovesItsCopiesWhenOneFails(t *testing.T) {
	t.Parallel()
	_, downloads, export := sentWorkspace(t, "out/Zed Resume.pdf")
	for n := 1; n <= 100; n++ {
		if err := os.WriteFile(filepath.Join(downloads, downloadName.Numbered("Zed Resume.pdf", n)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if result := export(); !result.IsError {
		t.Fatal("not refused")
	}
	if entries, err := os.ReadDir(downloads); err != nil || len(entries) != 100 {
		t.Fatalf("%d files, %v", len(entries), err)
	}
}

func TestExportPDFWithoutADownloadsFolderWritesNothing(t *testing.T) {
	t.Parallel()
	s, _ := browserWorkspace(t)
	for _, opts := range [][]mcp.Option{nil, {mcp.WithDownloads(func() (string, error) { return filepath.Join(t.TempDir(), "gone"), nil })}} {
		session := connect(t, mcp.Tools(s, defaultDays, opts...))
		if result := callTool(t, session, "export_pdf", map[string]any{"id": "SWE/fern", "document": "resume"}); !result.IsError {
			t.Fatal("not refused")
		}
	}
}
