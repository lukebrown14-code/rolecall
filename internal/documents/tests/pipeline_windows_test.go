package documents_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestWindowsCVPreservesThePDFWhenAViewerHasItOpen(t *testing.T) {
	tools := testenv.FakeWindowsBuildTools(t)
	t.Setenv("PATHEXT", ".CMD;.BAT")
	if err := os.WriteFile(filepath.Join(filepath.Dir(tools.ToolPath("pandoc")), "pdftotext.cmd"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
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
	base := t.TempDir()
	w := buildWorkspace(t, filepath.Join(base, "Résumé 履歴書 & notes"), strings.Repeat("Rôle ", 29)+"履歴書")
	// The output paths cross MAX_PATH. Keep the SQLite file near the Workspace root.
	plugin := filepath.Join(base, strings.Repeat("Modèle ", 19)+"履歴書", strings.Repeat("Template ", 15)+"files")
	if err := os.CopyFS(filepath.Join(plugin, "templates"), os.DirFS(filepath.Join(w.builder.Plugin, "templates"))); err != nil {
		t.Fatal(err)
	}
	w.builder.Plugin = plugin
	// Another Application to the company puts the title in the PDF names too, so they are long and
	// have the characters that Windows refuses taken out.
	const title, company = "Product Manager: Growth | Platform", "Acme Élan"
	w.meta("Tester", company, store.StatusApplied, "")
	w.write("jobs/SWE/other/meta.yml", w.read("jobs/SWE/"+filepath.Base(w.folder)+"/meta.yml"))
	w.write("jobs/SWE/other/jd.md", "Another ad.\n")
	w.meta(title, company, store.StatusLead, "")
	w.doc("cover-letter.md", strings.ReplaceAll(pipelineLetter, "Acme", company))
	result, err := w.application(t.Context(), documents.Options{SkipURLCheck: true})
	if err != nil {
		t.Fatalf("build: %v\nnotes: %v", err, result.Notes)
	}
	if len(result.PDFs) != 2 {
		t.Fatalf("built %v, want a Resume and Cover letter", result.PDFs)
	}
	app, err := w.store.Rescan(w.folder)
	if err != nil || app == nil || app.Title != title {
		t.Fatalf("title changed during the build: %v, %v", app, err)
	}
	for i, path := range result.PDFs {
		want := []string{"resume-acme-élan-product-manager-growth-platform.pdf",
			"cover-letter-acme-élan-product-manager-growth-platform.pdf"}[i]
		if filepath.Base(path) != want {
			t.Errorf("PDF name = %q, want %q", filepath.Base(path), want)
		}
		slot := []string{store.AttachedResume, store.AttachedCoverLetter}[i]
		if !slices.Contains(app.BuiltPDFs(slot), want) {
			t.Errorf("built %s missing from the Workspace listing", want)
		}
		rel := "out/" + want
		f, _, err := w.store.OpenKept(w.folder, rel)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		history, err := w.store.DocumentHistory(w.folder, rel)
		if err != nil || len(history) == 0 {
			t.Fatalf("history for %q = %v, %v", rel, history, err)
		}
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
	}
	hasATS := slices.ContainsFunc(result.Notes, func(note string) bool { return strings.Contains(note, "ATS: ok") })
	t.Logf("Poppler text check ran: %t", hasATS)
}

func TestWindowsATSChecksStandaloneHeadingsInTheLayout(t *testing.T) {
	source := documents.Source{
		Name:     "resume.md",
		Markdown: "## Professional Summary\n\nBackend developer.\n",
	}
	profile := documents.Profile{Master: pipelineProfile}
	const header = "Alex Quinn\nalex.quinn@example.test\n"
	pdf := documents.PDF{
		Raw:    header + "PROFESSIONAL SUMMARY Backend developer.\n",
		Layout: header + "   PROFESSIONAL SUMMARY\nBackend developer.\n",
	}
	if _, err := documents.CheckPDF(source, pdf, profile.Contact(), ""); err != nil {
		t.Fatal(err)
	}

	merged := pdf.Raw
	pdf.Raw = header + "P R O F E S S I O N A L SUMMARY Backend developer.\n"
	if _, err := documents.CheckPDF(source, pdf, profile.Contact(), ""); err == nil {
		t.Error("a heading with split letters in reading order passed the check")
	}

	pdf.Raw, pdf.Layout = merged, merged
	if _, err := documents.CheckPDF(source, pdf, profile.Contact(), ""); err == nil {
		t.Error("a heading run into its paragraph in both modes passed the check")
	}
}

func TestWindowsKeepsNewCVWhenPreviousPDFIsOpen(t *testing.T) {
	testenv.FakeWindowsBuildTools(t)
	w := buildWorkspace(t, t.TempDir(), "acme-developer")
	w.write("cv/general.md", pipelineResume)
	const previous = "cv/out/general/Previous Owner Resume.pdf"
	w.write(previous, "%PDF old")
	holdPDFOpen(t, filepath.Join(w.root, filepath.FromSlash(previous)))

	result, err := w.cv(t.Context(), "general", nil)
	if err != nil || len(result.PDFs) != 1 {
		t.Fatalf("new CV = %+v, %v", result, err)
	}
	if !strings.Contains(strings.Join(result.Notes, "\n"), "close it and build again to remove the old copy") {
		t.Fatalf("notes = %v", result.Notes)
	}
	if got := w.read(previous); got != "%PDF old" {
		t.Fatalf("previous PDF changed: %q", got)
	}
}

func TestWindowsReportsResumeSavedWhenCoverLetterIsOpen(t *testing.T) {
	testenv.FakeWindowsBuildTools(t)
	w := buildWorkspace(t, t.TempDir(), "acme-developer")
	w.write(outDir+"/"+letterFile, "%PDF old")
	holdPDFOpen(t, filepath.Join(w.root, filepath.FromSlash(outDir), letterFile))

	result, err := w.application(t.Context(), documents.Options{SkipURLCheck: true})
	wantFailure(t, err, documents.ExternalFailed, "The Resume was updated.", "close it and build again")
	if len(result.PDFs) != 1 || filepath.Base(result.PDFs[0]) != resumeFile || w.read(outDir+"/"+letterFile) != "%PDF old" {
		t.Fatalf("publication = %+v", result)
	}
}

func holdPDFOpen(t *testing.T, path string) {
	t.Helper()
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(handle) })
}
