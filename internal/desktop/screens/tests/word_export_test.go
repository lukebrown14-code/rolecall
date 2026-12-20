package screens_test

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestWordExportSelectedVersion(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	call := restartClient(t, s)
	const old = "## Experience\n\nBuilt **R&D** tools for café teams.\n\n- First project\n"
	call("write_document", map[string]any{"id": restartID, "kind": "resume", "markdown": old})
	if err := s.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	const latest = "# Latest draft\n\nReplacement content.\n"
	call("write_document", map[string]any{"id": restartID, "kind": "resume", "markdown": latest})
	m := signedInMover(t, startWithStore(t, migratedStore(t, s.Root())), s.Root())
	all := m.get("/files/all?app=SWE%2Ffern")
	history := m.get(strings.TrimPrefix(address(t, all, "hx-get", "history?app=SWE%2Ffern&name=resume.md"), m.base))
	comparison := m.get(strings.TrimPrefix(address(t, history, "hx-get", "version=1"), m.base))
	link := address(t, comparison, "href", "/files/word?app=SWE%2Ffern&name=resume.md&version=1")
	res := m.send(http.MethodGet, strings.TrimPrefix(link, m.base), func(q *http.Request) { q.AddCookie(m.cookie) })
	data := body(t, res)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Fatalf("Word download returned %d and %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	_, filename, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
	if err != nil || filename["filename"] != "Fern Systems Engineer Resume.docx" {
		t.Fatal(filename, err)
	}
	doc := wordDocument(t, data)
	for _, want := range []string{`w:val="Heading2"`, "Experience", "Built ", "R&amp;D", "tools for café teams.", "First project"} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %q in %s", want, doc)
		}
	}
	if strings.Contains(doc, "Replacement content") || strings.Contains(doc, "**") {
		t.Fatal(doc)
	}
	if got := restartFile(t, folder, "resume.md"); got != latest {
		t.Fatal(got)
	}
	if got := restartFile(t, folder, "sent/resume.md"); got != old {
		t.Fatal(got)
	}
	versions, err := s.DocumentHistory(folder, "resume.md")
	if err != nil || len(versions) != 2 {
		t.Fatal(versions, err)
	}
}

func wordDocument(t *testing.T, data string) string {
	t.Helper()
	z, err := zip.NewReader(strings.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	parts := make(map[string]string)
	for _, part := range z.File {
		f, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		decoder := xml.NewDecoder(strings.NewReader(string(b)))
		for {
			_, err := decoder.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s is not XML: %v", part.Name, err)
			}
		}
		parts[part.Name] = string(b)
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "word/_rels/document.xml.rels", "word/document.xml", "word/styles.xml"} {
		if parts[name] == "" {
			t.Fatalf("missing Word part %s", name)
		}
	}
	return parts["word/document.xml"]
}

func TestWordExportWorkingDocumentAndFailure(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	const letter = "---\nheadline: Internal metadata\n---\n\nDear Fern,\n\nI would welcome an interview.\n"
	restartClient(t, s)("write_document", map[string]any{"id": restartID, "kind": "cover-letter", "markdown": letter})
	if err := s.WriteDocument(folder, "resume.md", []byte("# Resume\n")); err != nil {
		t.Fatal(err)
	}
	const pdf = "Applicant Resume.pdf"
	if _, err := s.PublishPDF(folder, pdf, []byte("%PDF-1.4\n%%EOF\n")); err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, migratedStore(t, s.Root())), s.Root())
	const inventory = "/files/all?app=SWE%2Ffern"
	all := m.get(inventory)
	pdfLink := address(t, all, "href", "kind=pdf")
	if got := m.get(strings.TrimPrefix(pdfLink, m.base)); got != "%PDF-1.4\n%%EOF\n" {
		t.Fatal(got)
	}
	link := address(t, all, "href", "/files/word?app=SWE%2Ffern&name=cover-letter.md")
	target := strings.TrimPrefix(link, m.base)
	doc := wordDocument(t, m.get(target))
	if !strings.Contains(doc, "Dear Fern,") || strings.Contains(doc, "Internal metadata") {
		t.Fatal(doc)
	}
	for _, suffix := range []string{"&version=99999", "&version=0", "&version=junk", "&version="} {
		res := m.send(http.MethodGet, target+suffix, func(q *http.Request) { q.AddCookie(m.cookie) })
		if got := body(t, res); res.StatusCode != http.StatusNotFound || res.Header.Get("Content-Disposition") != "" || strings.Contains(got, "Dear Fern") {
			t.Fatalf("invalid version %s returned %d and %q", suffix, res.StatusCode, got)
		}
	}
	a, err := s.Rescan(folder)
	if err != nil || !a.ResumePDFReady() || a.CoverLetterPDFReady() || a.Documents == store.DocsReady {
		t.Fatal("Word export counted as PDF readiness", err)
	}
	if got := restartFile(t, folder, "cover-letter.md"); got != letter {
		t.Fatal(got)
	}
	const frontMatterOnly = "---\nheadline: Internal metadata\n---\n"
	if err := s.WriteDocument(folder, "cover-letter.md", []byte(frontMatterOnly)); err != nil {
		t.Fatal(err)
	}
	res := m.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(m.cookie) })
	if got := body(t, res); res.StatusCode != http.StatusUnprocessableEntity || res.Header.Get("Content-Disposition") != "" {
		t.Fatalf("empty document returned %d and %q", res.StatusCode, got)
	}
	if got := restartFile(t, folder, "cover-letter.md"); got != frontMatterOnly {
		t.Fatal(got)
	}
}

func TestWordExportsWithPunctuatedApplicationName(t *testing.T) {
	t.Parallel()
	s, folder := managedWorkspace(t)
	call := restartClient(t, s)
	call("update_application", map[string]any{"id": restartID, "fields": map[string]any{
		"company": "Férn & O’Neil, Ltd.", "title": "Engineer: Data/ML",
	}})
	for _, kind := range []string{"resume", "cover-letter"} {
		for _, heading := range []string{"Previous " + kind, "Current " + kind} {
			call("write_document", map[string]any{"id": restartID, "kind": kind, "markdown": "## " + heading + "\n"})
		}
	}

	s = migratedStore(t, s.Root())
	m := signedInMover(t, startWithStore(t, s), s.Root())
	all := m.get("/files/all?app=SWE%2Ffern")
	for _, document := range []struct{ kind, label string }{
		{"resume", "Resume"},
		{"cover-letter", "Cover Letter"},
	} {
		t.Run(document.kind, func(t *testing.T) {
			name := document.kind + ".md"
			wordURL := "/files/word?app=SWE%2Ffern&name=" + name
			current := address(t, all, "href", wordURL)
			historyURL := address(t, all, "hx-get", "history?app=SWE%2Ffern&name="+name)
			history := m.get(strings.TrimPrefix(historyURL, m.base))
			versions, err := s.DocumentHistory(folder, name)
			if err != nil || len(versions) != 2 {
				t.Fatal(versions, err)
			}
			version := "&version=" + strconv.FormatInt(versions[1].ID, 10)
			previewURL := address(t, history, "hx-get", version)
			preview := m.get(strings.TrimPrefix(previewURL, m.base))
			previous := address(t, preview, "href", wordURL+version)
			for _, selection := range []struct{ link, want, absent string }{
				{current, "Current ", "Previous "},
				{previous, "Previous ", "Current "},
			} {
				res := m.send(http.MethodGet, strings.TrimPrefix(selection.link, m.base), func(q *http.Request) {
					q.AddCookie(m.cookie)
				})
				data := body(t, res)
				if res.StatusCode != http.StatusOK {
					t.Fatalf("Word download returned %d", res.StatusCode)
				}
				_, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
				want := "Férn & O’Neil, Ltd. Engineer_ Data_ML " + document.label + ".docx"
				if err != nil || params["filename"] != want {
					t.Fatalf("filename = %q, want %q (error %v)", params["filename"], want, err)
				}
				doc := wordDocument(t, data)
				if !strings.Contains(doc, `w:val="Heading2"`) || !strings.Contains(doc, selection.want+document.kind) || strings.Contains(doc, selection.absent+document.kind) {
					t.Fatal(doc)
				}
			}
		})
	}

	a, err := s.Rescan(folder)
	if err != nil || a.ResumePDFReady() || a.CoverLetterPDFReady() || a.Documents == store.DocsReady {
		t.Fatal("Word exports counted as PDF readiness", err)
	}
	for _, name := range []string{"Owner Resume.pdf", "Owner Cover Letter.pdf"} {
		if _, err := s.PublishPDF(folder, name, []byte("%PDF-1.4\n%%EOF\n")); err != nil {
			t.Fatal(err)
		}
	}
	a, err = s.Rescan(folder)
	if err != nil || !a.ResumePDFReady() || !a.CoverLetterPDFReady() || a.Documents != store.DocsReady {
		t.Fatal("PDF exports did not satisfy readiness", err)
	}
}
