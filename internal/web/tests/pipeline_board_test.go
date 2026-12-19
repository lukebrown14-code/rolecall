package web_test

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var pipelineRowID = regexp.MustCompile(`id="row-([^"]+/[^"]+)"`)

func pipelineIDs(page string) (ids []string) {
	for _, match := range pipelineRowID.FindAllStringSubmatch(page, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

func TestPipelineBoardSharesFiltersOrderAndRemembersLayout(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "alpha", company: "Aster", status: "Draft", lines: []string{"fit: Strong"}},
		moveRecord{slug: "zulu", company: "Azalea", status: "Draft", lines: []string{"fit: Strong"}},
		moveRecord{slug: "outside", company: "Auburn", status: "Draft", lines: []string{"fit: Good"}},
		moveRecord{slug: "outside-search", company: "Fern", status: "Draft", lines: []string{"fit: Strong"}},
	)
	const filters = "view=preparing&track=t%3ASWE&sort=company&q=A&fit=High"
	table := m.get("/pipeline?" + filters)
	says(t, table, `<table class="pipeline"`)

	res := m.send(http.MethodGet, "/pipeline?layout=board&"+filters, func(r *http.Request) { r.AddCookie(m.cookie) })
	board := body(t, res)
	says(t, board, `aria-label="Pipeline board"`, `>Preparing</h2>`, `name="layout"`,
		`fit=High&amp;layout=board&amp;q=A&amp;sort=company&amp;track=t%3ASWE&amp;view=preparing`)
	want := []string{"SWE/alpha", "SWE/zulu"}
	for _, page := range []string{table, board} {
		if got := pipelineIDs(page); !slices.Equal(got, want) {
			t.Fatalf("visible applications = %v, want %v", got, want)
		}
	}
	silent(t, board, `<table class="pipeline"`)
	cookies := res.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one layout preference cookie, got %d", len(cookies))
	}

	// A new Desktop server has no list memory. The browser can still revisit the board.
	next := signedInMover(t, startIn(t, m.root), m.root)
	revisited := next.send(http.MethodGet, "/pipeline", func(r *http.Request) {
		r.AddCookie(next.cookie)
		r.AddCookie(cookies[0])
	})
	if got := body(t, revisited); !strings.Contains(got, `aria-label="Pipeline board"`) {
		t.Fatal("a new Desktop session did not restore the browser's layout choice")
	}
}
