package documents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestWindowsCVPreservesThePDFWhenAViewerHasItOpen(t *testing.T) {
	tools := testenv.FakeWindowsBuildTools(t)
	t.Setenv("PATHEXT", ".CMD;.BAT")
	w := buildWorkspace(t, filepath.Join(t.TempDir(), "Résumé 履歴書"), "acme-developer")
	w.write("cv/general.md", pipelineResume)
	const pdfName = "cv/out/general/Alex Quinn Resume.pdf"
	const previous = "%PDF-1.4\nPrevious build"
	w.write(pdfName, previous)
	path := filepath.Join(w.root, filepath.FromSlash(pdfName))
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// A viewer can allow other readers but deny deletion or replacement.
	view, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if view != windows.InvalidHandle {
			_ = windows.CloseHandle(view)
		}
	})

	_, err = w.cv(t.Context(), "general", nil)
	wantFailure(t, err, documents.ExternalFailed, "close it and build again")
	if got := w.read(pdfName); got != previous {
		t.Fatalf("locked PDF = %q, want the previous build", got)
	}
	if err := windows.CloseHandle(view); err != nil {
		t.Fatal(err)
	}
	view = windows.InvalidHandle

	tools.Fail("typst", "typesetting failed")
	_, err = w.cv(t.Context(), "general", nil)
	wantFailure(t, err, documents.ExternalFailed, "typesetting failed")
	if got := w.read(pdfName); got != previous {
		t.Fatalf("PDF after tool failure = %q, want the previous build", got)
	}

	// A successful retry replaces the PDF as soon as the viewer closes it.
	tools.FailOn("typst", "unused argument", "typesetting failed")
	result, err := w.cv(t.Context(), "general", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.PDFs) != 1 || w.read(pdfName) == previous {
		t.Fatalf("retry did not replace the PDF: %+v", result)
	}
}

func TestWindowsBuildRealPDFs(t *testing.T) {
	if os.Getenv("ROLECALL_TEST_REAL_WINDOWS_PDF") != "1" {
		t.Skip("the Windows CI smoke test provides pinned pandoc and typst executables")
	}
	pathBefore := os.Getenv("PATH")
	reader, _ := process.LookPath("pdftotext")
	var bins []string
	for _, name := range []string{"pandoc", "typst"} {
		tool, err := process.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		bins = append(bins, filepath.Dir(tool))
	}
	t.Setenv("PATH", strings.Join(bins, string(os.PathListSeparator)))
	base := t.TempDir()
	w := buildWorkspace(t, filepath.Join(base, "Résumé 履歴書 & notes"), strings.Repeat("Rôle ", 29)+"履歴書")
	// The output paths cross MAX_PATH. Keep the SQLite file near the Workspace root.
	plugin := filepath.Join(base, strings.Repeat("Modèle ", 19)+"履歴書", strings.Repeat("Template ", 15)+"files")
	if err := os.CopyFS(filepath.Join(plugin, "templates"), os.DirFS(filepath.Join(w.builder.Plugin, "templates"))); err != nil {
		t.Fatal(err)
	}
	w.builder.Plugin = plugin
	result, err := w.application(t.Context(), documents.Options{SkipURLCheck: true})
	if err != nil {
		t.Fatalf("build: %v\nnotes: %v", err, result.Notes)
	}
	if len(result.PDFs) != 2 {
		t.Fatalf("built %v, want a Resume and Cover letter", result.PDFs)
	}
	t.Setenv("PATH", pathBefore)
	for _, path := range result.PDFs {
		if len([]rune(path)) <= 260 {
			t.Errorf("test path does not cross MAX_PATH: %q", path)
		}
		pdf, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(pdf), "%PDF-") || !strings.Contains(string(pdf), "%%EOF") {
			t.Errorf("output at %s is not a complete PDF", path)
		}
		if reader != "" && filepath.Base(path) == resumeFile {
			checkWindowsPDFText(t, base, reader, pdf)
		}
	}
}

// checkWindowsPDFText shows what each reading mode sees in this fictional fixture.
func checkWindowsPDFText(t *testing.T, base, reader string, data []byte) {
	t.Helper()
	path := filepath.Join(base, "resume.pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(flags ...string) string {
		args := append(append([]string{"-enc", "UTF-8"}, flags...), path, "-")
		got := process.Capture(t.Context(), 10*time.Second, process.Job{Name: reader, Args: args})
		if got.Err != nil {
			t.Fatalf("pdftotext %v: %v %s", flags, got.Err, got.Stderr)
		}
		return got.Stdout
	}
	plain, layout := read(), read("-layout")
	profile := documents.Profile{Master: pipelineProfile}
	source := documents.Source{Name: "resume.md", Markdown: pipelineResume}
	if _, err := documents.CheckPDF(source, documents.PDF{Raw: plain, Layout: layout}, profile.Contact(), ""); err != nil {
		t.Fatalf("ATS check: %v\nreading order: %q\nlayout: %q\nPDF order: %q", err, plain, layout, read("-raw"))
	}
}
