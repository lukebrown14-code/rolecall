package web_test

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"mime"
	"net/http"
	"strings"
	"testing"
)

func TestWordExportSelectedVersion(t *testing.T) {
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
