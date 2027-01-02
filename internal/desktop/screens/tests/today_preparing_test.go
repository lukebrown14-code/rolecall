package screens_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

// Preparing and Today follow a file that is no longer needed, and the spine goes back to
// Preparing as it was left.
func TestPreparingFollowsALiveReadinessChange(t *testing.T) {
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
	says(t, body(t, live.get("/preparing")), "PDF ready", "Not written")

	restartClient(t, openProduction(t, root))("update_application", map[string]any{
		"id": restartID, "fields": map[string]any{"cover_letter_requirement": "omitted"},
	})
	stream.next("refresh")

	says(t, between(t, refresh("/today"), `id="ready-heading"`, "</section>"), "Fern Systems")
	says(t, refresh("/preparing?q=fern"), `id="row-`+restartID+`"`, "PDF ready", "Not needed", "Record as applied")
	revisited := follow(between(t, body(t, live.get("/today")), `aria-label="Work"`, "</nav>"), "/preparing")
	says(t, revisited, `id="row-`+restartID+`"`, `value="fern"`)
}
