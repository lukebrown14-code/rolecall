package screens_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

// Pipeline keeps the layout it was left in, and both it and Today follow a file that is no
// longer needed.
func TestPipelineKeepsItsLayoutAfterLiveReadinessChange(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(folder, "meta.yml"), "schema: 1\ncover_letter_requirement: required\n"+draftMeta)
	put(t, filepath.Join(folder, "resume.md"), "# Fictional resume")
	put(t, filepath.Join(folder, "out/Fern Resume.pdf"), "%PDF-1.4\n%%EOF\n")
	workspace := openProduction(t, root)
	live := startLiveWithStore(t, workspace, screens.WithClock(func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC) }))
	stream := live.stream()
	stream.next("refresh")

	follow := func(page, containing string) string {
		t.Helper()
		href := address(t, page, "href", containing)
		return body(t, live.get(strings.TrimPrefix(href, strings.TrimPrefix(live.base, live.origin))))
	}
	wantFern := func(page string) {
		t.Helper()
		if got := pipelineIDs(page); !slices.Equal(got, []string{restartID}) {
			t.Fatalf("pipeline Applications = %v, want [%s]", got, restartID)
		}
	}
	refresh := func(target string) string {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, live.base+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("HX-Request", "true")
		request.Header.Set("HX-Trigger", "rows")
		response, err := live.client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return body(t, response)
	}

	silent(t, body(t, live.get("/today")), "Ready to send")
	board := body(t, live.get("/pipeline?layout=board&view=preparing"))
	wantFern(board)
	says(t, board, `aria-label="Pipeline applications" tabindex="0"`, `aria-label="Pipeline board"`, `data-screen="pipeline" data-pane="list"`, `id="layout-board" value="board" checked`, `<a class="queue-row" id="row-SWE/fern" href="`,
		`<button type="button"`, `aria-haspopup="dialog" aria-label="Move Fern Systems"`)
	says(t, body(t, live.get("/pipeline?view=preparing")), `aria-label="Pipeline board"`)

	restartClient(t, openProduction(t, root))("update_application", map[string]any{
		"id": restartID, "fields": map[string]any{"cover_letter_requirement": "omitted"},
	})
	stream.next("refresh")

	says(t, between(t, refresh("/today"), `id="ready-heading"`, "</section>"), "Fern Systems")
	ready := body(t, live.get("/pipeline?view=ready"))
	wantFern(ready)
	says(t, ready, `aria-label="Pipeline board"`, `>Ready</h2>`)

	wantFern(body(t, live.get("/pipeline?layout=table&view=ready")))
	says(t, refresh("/pipeline?layout=board&view=ready"), `aria-label="Pipeline board"`)
	today := body(t, live.get("/today"))
	revisited := follow(between(t, today, `aria-label="Work"`, "</nav>"), "/pipeline")
	wantFern(revisited)
	says(t, revisited, `<table class="pipeline"`)
}
