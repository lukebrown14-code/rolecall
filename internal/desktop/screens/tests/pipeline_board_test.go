package screens_test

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

func TestPipelineStartsInComparisonAndRestoresTheSelectedRecord(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "acme", company: "Acme", status: "Lead", lines: []string{"closes: 2026-12-25"}},
		moveRecord{slug: "draft", company: "Dove", status: "Draft"},
	)
	queue := func(page string) string {
		return between(t, page, `id="row-list"`, `id="queue-foot"`)
	}
	comparison := m.get("/pipeline")
	says(t, comparison, `data-screen="pipeline" data-pane="list"`, `id="layout-table" value="table" checked`)
	defaultTable := queue(comparison)
	says(t, defaultTable, `<th scope="col">Application</th>`, `<th scope="col">Stage</th>`,
		`<th scope="col">Fit</th>`, `<th scope="col">Next step</th>`, `<th scope="col">When</th>`,
		"Review opportunity", "Unrated", "Closes 25 Dec", "No deadline")
	silent(t, defaultTable, `<th scope="col">Track</th>`, `aria-current="true"`)

	const filters = "app=SWE%2Facme&column=track&column=track&column=unknown&sort=company"
	record := m.get("/pipeline?" + filters)
	says(t, record, `data-screen="pipeline" data-pane="record"`, "Back to Pipeline")
	returned := m.get("/pipeline?compare=1&" + filters)
	says(t, returned, `data-screen="pipeline" data-pane="list"`, `id="pipeline-column-track" value="track" checked`)
	rows := queue(returned)
	says(t, rows, `<th scope="col">Track</th>`, `app=SWE%2Facme&amp;column=track&amp;sort=company" aria-current="true"`)
	if strings.Count(rows, `<th scope="col">Track</th>`) != 1 {
		t.Error("the Track column appears more than once")
	}
	silent(t, rows, "column=unknown")
	board := queue(m.get("/pipeline?layout=board&compare=1&" + filters))
	says(t, board, `data-status="Lead">Lead</h2>`, `aria-label="Actions for Acme"`, "Review opportunity", "Closes 25 Dec", "No deadline")
}

func TestPipelineBoardSharesFiltersOrderAndRemembersLayout(t *testing.T) {
	t.Parallel()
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

	switched := next.send(http.MethodGet, "/pipeline?layout=table&"+filters, func(r *http.Request) {
		r.AddCookie(next.cookie)
		r.AddCookie(cookies[0])
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Trigger", "list-form")
	})
	if got := pipelineIDs(body(t, switched)); !slices.Equal(got, want) {
		t.Fatalf("switching back to table changed the visible applications: %v", got)
	}
	tableCookie := switched.Cookies()
	if len(tableCookie) != 1 || tableCookie[0].Value != "table" {
		t.Fatal("switching back to table did not save the choice")
	}

	// A refresh from an older board tab must keep that tab's layout without
	// replacing the browser preference set by the latest switch.
	refresh := next.send(http.MethodGet, "/pipeline?layout=board&"+filters, func(r *http.Request) {
		r.AddCookie(next.cookie)
		r.AddCookie(tableCookie[0])
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Trigger", "rows")
	})
	says(t, body(t, refresh), `aria-label="Pipeline board"`)
	if len(refresh.Cookies()) > 0 {
		t.Fatal("refreshing an older board tab overwrote the table preference")
	}
}

func TestPipelineBoardUsesTheSharedMoveDialog(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "draft", company: "Aster", status: "Draft"},
		moveRecord{slug: "ready", company: "Fern", status: "Draft", files: readyFiles},
	)
	const board = "/pipeline?layout=board"
	page := m.get(board)
	says(t, page, `>Preparing</h2>`, `>Ready</h2>`, `aria-label="Move Aster"`)
	cardMove := regexp.MustCompile(`hx-get="([^"]+/move\?app=SWE%2Fdraft)"[^>]*aria-label="Move Aster"`).FindStringSubmatch(page)
	if cardMove == nil {
		t.Fatal("Aster's card did not open its Move dialog")
	}
	dialog := m.get(strings.TrimPrefix(cardMove[1], m.base))
	says(t, dialog, "Mark as applied", "Its Documents are not Ready")
	silent(t, dialog, `id="move-to-Ready"`)

	values := form("draft", "seen", seenIn(t, dialog), "to", "Applied")
	refused := m.postFrom(board, "/move", values)
	says(t, refused, "Documents are not Ready", "Tick the box")
	m.wantHistory("draft", "Lead", "Draft")
	if m.exists("draft", "sent") {
		t.Fatal("unconfirmed move recorded sent Documents")
	}

	values.Set("force", "1")
	moved := m.postFrom(board, "/move", values)
	says(t, moved, "Moved to Applied", `aria-label="Pipeline board"`, `>Applied</h2>`)
	m.wantHistory("draft", "Lead", "Draft", "Applied")
	if !m.exists("draft", "sent/manifest.yml") {
		t.Fatal("confirmed move did not record the sent manifest")
	}
}

func TestPipelineBoardRefreshesAfterMCPMove(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	live := startLiveWithStore(t, openProduction(t, root))
	stream := live.stream()
	stream.next("refresh")
	const target = "/pipeline?layout=board&track=t%3ASWE&sort=company"
	before := body(t, live.get(target))
	says(t, before, `aria-label="Pipeline board"`, `id="row-SWE/fern"`, `data-rolecall-apps`, `hx-trigger="rolecall:refresh"`)
	silent(t, before, `>Shortlisted</h2>`)
	// The live swap uses the stable control ID to restore keyboard focus.
	says(t, before, `id="board-move-SWE/fern"`)

	restartClient(t, openProduction(t, root))("move_application", map[string]any{"id": restartID, "status": "Shortlisted"})
	stream.next("refresh")

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, live.base+target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	req.Header.Set("HX-Trigger", "rows")
	res, err := live.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	updated := body(t, res)
	says(t, updated, `aria-label="Pipeline board"`, `>Shortlisted</h2>`, `id="row-SWE/fern"`, `sort=company&amp;track=t%3ASWE`)
	silent(t, updated, `>Preparing</h2>`, `>Ready</h2>`)
	says(t, updated, `id="board-move-SWE/fern"`)
}

func TestQueueOmitsOnlyRedundantAnnualPay(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "local", company: "Aster", status: "Lead", lines: []string{"pay_min: 110000", "pay_unit: year", "currency: AUD"}},
		moveRecord{slug: "contract", company: "Azalea", status: "Lead", lines: []string{"pay_min: 900", "pay_unit: day", "currency: AUD"}},
		moveRecord{slug: "overseas", company: "Fern", status: "Lead", lines: []string{"pay_min: 100000", "pay_unit: year", "currency: USD"}},
	)
	for _, path := range []string{"/leads", "/pipeline?column=salary"} {
		rows := between(t, m.get(path), `id="row-list"`, `id="queue-foot"`)
		says(t, rows, "$110,000/year AUD", "$900/day AUD · ~A$207k/yr", "$100,000/year USD · ~A$155k/yr")
		silent(t, rows, "~A$110k/yr")
	}
}
