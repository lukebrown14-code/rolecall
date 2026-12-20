package screens_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTodayPipelineLinksFollowSavedLayoutAfterLiveReadinessChange(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	folder := filepath.Join(root, "jobs", restartID)
	put(t, filepath.Join(folder, "meta.yml"), "schema: 1\ncover_letter_requirement: required\n"+draftMeta)
	put(t, filepath.Join(folder, "resume.md"), "# Fictional resume")
	put(t, filepath.Join(folder, "out/Fern Resume.pdf"), "%PDF-1.4\n%%EOF\n")
	workspace := openProduction(t, root)
	live := startLiveWithStore(t, workspace)
	stream := live.stream()
	stream.next("refresh")

	follow := func(page, containing string) string {
		t.Helper()
		href := address(t, page, "href", containing)
		return body(t, live.get(strings.TrimPrefix(href, strings.TrimPrefix(live.base, live.origin))))
	}
	dashboard := func(page string) string {
		t.Helper()
		return between(t, page, `id="today-dashboard"`, `id="queue-foot"`)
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

	before := dashboard(body(t, live.get("/today")))
	says(t, before, "Preparing · 1", "Ready · 0")
	wantFern(follow(before, "/pipeline?view=preparing"))
	board := body(t, live.get("/pipeline?layout=board&view=preparing"))
	wantFern(board)
	says(t, board, `aria-label="Pipeline applications" tabindex="0"`, `aria-label="Pipeline board"`, `data-screen="pipeline" data-pane="list"`, `id="layout-board" value="board" checked`, `<a class="queue-row" id="row-SWE/fern" href="`,
		`<button type="button"`, `aria-haspopup="dialog" aria-label="Move Fern Systems"`)
	says(t, follow(before, "/pipeline?view=preparing"), `aria-label="Pipeline board"`)

	restartClient(t, openProduction(t, root))("update_application", map[string]any{
		"id": restartID, "fields": map[string]any{"cover_letter_requirement": "omitted"},
	})
	stream.next("refresh")

	updated := dashboard(refresh("/today"))
	says(t, updated, "Preparing · 0", "Ready · 1", "app=SWE%2Ffern#application-files")
	ready := follow(updated, "/pipeline?view=ready")
	wantFern(ready)
	says(t, ready, `aria-label="Pipeline board"`, `>Ready</h2>`)
	says(t, follow(updated, "app=SWE%2Ffern#application-files"), `id="application-files"`, "Fern Resume.pdf")

	wantFern(body(t, live.get("/pipeline?layout=table&view=ready")))
	says(t, refresh("/pipeline?layout=board&view=ready"), `aria-label="Pipeline board"`)
	today := body(t, live.get("/today"))
	revisited := follow(between(t, today, `aria-label="Work"`, "</nav>"), "/pipeline")
	wantFern(revisited)
	says(t, revisited, `<table class="pipeline"`)
}
