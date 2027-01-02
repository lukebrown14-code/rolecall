package screens_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestCoverLetterReadinessAcrossDesktopAndMCP(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		name := "files"
		if sqlite {
			name = "SQLite"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			const id = "SWE/fern"
			folder := filepath.Join(root, "jobs", id)
			put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
			put(t, filepath.Join(folder, "meta.yml"), "schema: 1\nresume_only: true\n"+draftMeta)
			pdf := "%PDF-1.4\n%%EOF\n"
			var ws *store.Store
			if sqlite {
				ws = openProduction(t, root)
			} else {
				var err error
				ws, err = store.OpenWorkspace(root)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = ws.Close() })
			}
			m := signedInMover(t, startWithStore(t, ws), root)
			browser := signed{m.run, m.cookie}
			browser.upload(attachAt(t, browser, "resume"), "Resume.PDF", []byte(pdf))
			call := restartClient(t, ws)
			check := func(requirement string, ready bool) {
				t.Helper()
				got := call("get_application", map[string]any{"id": id}).StructuredContent.(map[string]any)
				meta := got["meta"].(map[string]any)
				docs := got["documents"].(map[string]any)
				if meta["cover_letter_requirement"] != requirement || (docs["state"] == "Ready") != ready {
					t.Errorf("MCP requirement and readiness = %v, %v", meta["cover_letter_requirement"], docs["state"])
				}
				page := m.get("/move?app=SWE%2Ffern&to=Applied")
				if ready {
					silent(t, page, `name="force"`)
				} else {
					says(t, page, "Its Documents are not Ready")
				}
			}
			check("omitted", true)
			set := func(value string) {
				call("update_application", map[string]any{"id": id, "fields": map[string]any{"cover_letter_requirement": value}})
			}
			set("required")
			check("required", false)
			letter := filepath.Join(folder, "attached/cover-letter/Letter.pdf")
			browser.upload(attachAt(t, browser, "cover-letter"), "Letter.pdf", []byte("%PDF-1.4\ntruncated"))
			check("required", false)
			browser.upload(attachAt(t, browser, "cover-letter"), "Letter.pdf", []byte(pdf))
			check("required", true)
			at := time.Now().Add(-time.Hour)
			if err := os.Chtimes(letter, at, at); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(folder, "cover-letter.md"), "Updated text")
			check("required", false)
			edit := m.edit("fern")
			if got := edit.form.Get("cover_letter_requirement"); got != "required" {
				t.Fatalf("Desktop choice = %q, want required", got)
			}
			edit.set("cover_letter_requirement", "requested").save()
			check("requested", false)
			set("unclear")
			check("unclear", false)
			says(t, m.get("/preparing?app=SWE%2Ffern"), "The ad does not say if it wants a cover letter.")
			set("omitted")
			check("omitted", true)
		})
	}
}
