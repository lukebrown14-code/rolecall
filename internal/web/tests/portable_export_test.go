package web_test

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestPortableExportDownload(t *testing.T) {
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	const title = `Engineer, "Étoile"`
	const resume = "# Résumé\r\n\r\nWorked on résumé tooling.\r\n"
	put(t, filepath.Join(folder, "resume.md"), resume)
	writeFile(t, filepath.Join(root, "profile/master-profile.md"), "# Synthetic Profile\n\n## Experience\n\nBuilt tools in Montréal.\n")
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	call := restartClient(t, ws)
	call("update_application", map[string]any{"id": restartID, "fields": map[string]any{"title": title}})
	writeFile(t, filepath.Join(folder, "attached/resume/Résumé.docx"), "original\x00bytes")
	before := restartFile(t, root, "rolecall.sqlite")
	r := startWithStore(t, ws)
	browser := signed{r, r.signIn()}
	page := browser.get("/settings?group=Export", "")
	says(t, page, "contact details", "backup", "Download ZIP")
	link := address(t, page, "href", "/settings/export")
	res, content := browser.fetch(link)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/zip" || !strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal(res.StatusCode, res.Header)
	}
	archive, err := zip.NewReader(strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string]string)
	for _, file := range archive.File {
		data, err := archive.Open(file.Name)
		if err != nil {
			t.Fatal(err)
		}
		var buffer bytes.Buffer
		_, err = buffer.ReadFrom(data)
		_ = data.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[file.Name] = buffer.String()
	}
	var records []struct {
		Title string
	}
	if err := json.Unmarshal([]byte(entries["applications.json"]), &records); err != nil || len(records) != 1 || records[0].Title != title {
		t.Fatal(records, err)
	}
	cells, err := csv.NewReader(strings.NewReader(entries["applications.csv"])).ReadAll()
	if err != nil || len(cells) != 2 || cells[0][1] != "title" || cells[1][1] != title {
		t.Fatal(cells, err)
	}
	if entries["documents/jobs/SWE/fern/resume.md"] != resume || entries["documents/jobs/SWE/fern/attached/resume/Résumé.docx"] != "original\x00bytes" {
		t.Fatal("Document bytes changed")
	}
	if entries["profile/master-profile.md"] == "" {
		t.Fatal("Profile missing")
	}
	if len(entries["README.md"]) == 0 || restartFile(t, folder, "resume.md") != resume || restartFile(t, root, "rolecall.sqlite") != before {
		t.Fatal("missing export description or source changed")
	}
}
