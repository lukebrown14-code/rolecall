package screens_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestPortableExportBeforeAndAfterRestore(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	const title = `Engineer, "Étoile"`
	const evidence = `Automated QA for "Étoile"`
	const private = "Synthetic private context"
	const archivedTitle = `=1+1`
	const event = `Round 2, "Architecture"`
	const resume = "# Résumé\r\n\r\nWorked on résumé tooling.\r\n"
	put(t, filepath.Join(folder, "resume.md"), "# Résumé as sent\n")
	archivedMeta := strings.Replace(restartFile(t, root, restartMeta), "title: Engineer", "title: "+archivedTitle, 1)
	put(t, filepath.Join(root, "jobs/_archive/old/meta.yml"), archivedMeta)
	writeFile(t, filepath.Join(root, "profile/master-profile.md"), "# Synthetic Profile\n\n## Experience\n\nBuilt tools in Montréal.\n")
	ws, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	if err := ws.UpdateOnboarding(store.OnboardingChange{Action: "import", Name: "original.pdf", Original: []byte("original\x00PDF"), Text: "Draft"}, "Owner"); err != nil {
		t.Fatal(err)
	}
	sources, err := os.ReadDir(filepath.Join(root, "resume-sources"))
	if err != nil || len(sources) != 1 {
		t.Fatal(sources, err)
	}
	call := restartClient(t, ws)
	call("update_application", map[string]any{"id": restartID, "fields": map[string]any{"title": title}})
	call("save_application_event", map[string]any{"id": restartID, "event": map[string]any{"kind": "interview", "title": event}})
	call("capture_evidence", map[string]any{"text": evidence, "source": "Owner interview", "basis": "explicit"})
	writeFile(t, filepath.Join(folder, "attached/resume/Résumé.docx"), "original\x00bytes")
	writeFile(t, filepath.Join(folder, ".local.md"), private)
	if err := ws.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(folder, "resume.md"), resume)
	r := startWithStore(t, ws)
	owner := signedInMover(t, r, root)
	says(t, owner.post("/profile/history", url.Values{"kind": {"private"}, "action": {"add"},
		"text": {private}, "source": {"Owner"}}), private)

	verify := func(t *testing.T, browser signed, workspace string) {
		t.Helper()
		before := restartFile(t, workspace, "rolecall.sqlite")
		page := browser.get("/settings?group=Export", "")
		says(t, page, "contact details", "Download ZIP", "For recovery, use a Workspace backup")
		says(t, browser.get("/settings?group=This%20machine", ""), "Save backup", "Restore a copy", "unencrypted")
		entries := readPortableDownload(t, browser, page)
		if entries["documents/resume-sources/"+sources[0].Name()] != "original\x00PDF" {
			t.Fatal("missing onboarding original")
		}
		var records []struct {
			Title    string
			Archived bool
			Events   []struct{ Title string }
		}
		if err := json.Unmarshal([]byte(entries["applications.json"]), &records); err != nil || len(records) != 2 || records[0].Title != title || records[1].Title != archivedTitle || !records[1].Archived {
			t.Fatal(records, err)
		}
		if len(records[0].Events) != 1 || records[0].Events[0].Title != event {
			t.Fatal("interview event missing from JSON")
		}
		cells, err := csv.NewReader(strings.NewReader(entries["applications.csv"])).ReadAll()
		if err != nil || len(cells) != 3 || cells[0][1] != "title" || cells[1][1] != title || cells[2][1] != "'"+archivedTitle {
			t.Fatal(cells, err)
		}
		if entries["documents/jobs/SWE/fern/resume.md"] != resume || entries["documents/jobs/SWE/fern/attached/resume/Résumé.docx"] != "original\x00bytes" {
			t.Fatal("Document bytes changed")
		}
		if entries["documents/jobs/SWE/fern/sent/resume.md"] != "# Résumé as sent\n" {
			t.Fatal("the original sent version is missing")
		}
		if !strings.Contains(entries["profile/master-profile.md"], "Montréal") {
			t.Fatal("Profile missing")
		}
		if md := entries["profile/evidence.md"]; !strings.Contains(md, evidence) || !strings.Contains(md, "Owner interview") {
			t.Fatal("evidence or provenance missing")
		}
		for name, contents := range entries {
			if strings.Contains(contents, private) {
				t.Fatalf("private context in %s", name)
			}
		}
		if len(entries["README.md"]) == 0 || restartFile(t, workspace, filepath.Join("jobs", restartID, "resume.md")) != resume || restartFile(t, workspace, "rolecall.sqlite") != before {
			t.Fatal("missing export description or source changed")
		}
	}
	t.Run("original", func(t *testing.T) {
		verify(t, signed{r, owner.cookie}, root)
	})

	backup := filepath.Join(t.TempDir(), "backup")
	if err := ws.Backup(backup); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "Workspace restauré")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	t.Run("restored", func(t *testing.T) {
		r := startWithStore(t, openProduction(t, restored))
		verify(t, signed{r, r.signIn()}, restored)
	})
}

func readPortableDownload(t *testing.T, browser signed, page string) map[string]string {
	t.Helper()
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
	return entries
}

func TestPortableExportFailurePreservesWorkspace(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	r := startIn(t, root)
	browser := signed{r, r.signIn()}
	original := restartFile(t, root, restartMeta)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, r.base+"/settings/export", nil)
	request.Host = r.host
	request.AddCookie(browser.cookie)
	response := httptest.NewRecorder()
	r.handler.ServeHTTP(response, request)
	if response.Code != http.StatusInternalServerError || response.Header().Get("Content-Disposition") != "" ||
		restartFile(t, root, restartMeta) != original {
		t.Fatal("canceled export published an archive or changed the original")
	}
	// A file in place of a managed directory makes the archive fail after staging
	// has started. The HTTP response must not advertise those partial bytes.
	put(t, filepath.Join(root, "cv"), "original file")
	res, content := browser.fetch(r.base + "/settings/export")
	if res.StatusCode != http.StatusInternalServerError || res.Header.Get("Content-Disposition") != "" ||
		!strings.Contains(content, "Could not export") {
		t.Fatal(res.StatusCode, res.Header)
	}
	kept := filepath.Join(root, "cv")
	if data, err := os.ReadFile(kept); err != nil || string(data) != "original file" || restartFile(t, root, restartMeta) != original {
		t.Fatal("originals changed", err)
	}
}
