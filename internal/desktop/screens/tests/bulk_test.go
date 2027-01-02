package screens_test

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// W6: moving or dismissing several Applications at once (internal/desktop/screens/bulk.go). The
// selection is the page's own, so these tests drive the one dialog and the one POST.

// bulkMeta is a fictional Application's meta.yml, ending at status.
func bulkMeta(status, company string) string {
	head := "title: Engineer\ncompany: " + company + "\ntrack: SWE\n"
	lead := "status_log:\n  - {status: Lead, at: 2026-10-01T01:00:00Z}\n"
	if status == "Lead" {
		return head + lead
	}
	return head + lead + "  - {status: " + status + ", at: 2026-10-02T01:00:00Z}\n"
}

// lastStatus is the Status an Application is at now, read the same way the store reads it.
func lastStatus(t *testing.T, root, id string) string {
	t.Helper()
	a, err := another(t, root).Rescan(filepath.Join(root, "jobs", filepath.FromSlash(id)))
	if err != nil || a == nil {
		t.Fatalf("%s is not read: %v", id, err)
	}
	return a.Status
}

// moveOn is another program moving an Application to status.
func moveOn(t *testing.T, root, id, status string) {
	t.Helper()
	if _, err := another(t, root).AppendStatus(filepath.Join(root, "jobs", filepath.FromSlash(id)), status, time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
}

// bulkRequest is a POST as the dialog sends it, from the list at on.
func (s signed) bulkRequest(on, target string, values url.Values) *httptest.ResponseRecorder {
	s.t.Helper()
	token := pageToken.FindStringSubmatch(s.get("/drafts", ""))
	if token == nil {
		s.t.Fatal("the page holds no token")
	}
	return s.bulkWith(token[1], on, target, values)
}

// bulkWith is bulkRequest with a token already read, for tests that send several at once.
func (s signed) bulkWith(token, on, target string, values url.Values) *httptest.ResponseRecorder {
	return s.raw(token, on, target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
}

// raw is one POST with the token and headers a page sends, and no t.Fatal, so a test may
// send several at once from goroutines.
func (s signed) raw(token, on, target, contentType string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, s.base+target, body)
	req.Host = s.host
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", "http://"+s.host)
	req.Header.Set(tokenHeader, token)
	req.Header.Set("HX-Request", "true")
	if on != "" {
		req.Header.Set("HX-Current-URL", "http://"+s.host+s.base+on)
	}
	req.AddCookie(s.cookie)
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	return w
}

var heldPick = regexp.MustCompile(`name="pick" value="([^"]*)"`)

// bulkPicks is the ids the dialog is holding.
func bulkPicks(page string) (out []string) {
	for _, m := range heldPick.FindAllStringSubmatch(page, -1) {
		out = append(out, html.UnescapeString(m[1]))
	}
	return out
}

var seenField = regexp.MustCompile(`name="seen" value="([^"]*)"`)

// seenIn is the Statuses a Move dialog, for one or several, was showing, as it carries them back.
func seenIn(t *testing.T, page string) string {
	t.Helper()
	m := seenField.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("the dialog carries no seen field")
	}
	return html.UnescapeString(m[1])
}

// movedTo is a batch POST of picks to one Status, as the dialog's form sends it.
func (s signed) movedTo(on, status, seen string, picks ...string) string {
	s.t.Helper()
	values := url.Values{"to": {status}}
	for _, id := range picks {
		values.Add("pick", id)
	}
	if seen != "" {
		values.Set("seen", seen)
	}
	w := s.bulkRequest(on, "/bulk/move", values)
	if w.Code != http.StatusOK {
		s.t.Fatalf("POST /bulk/move: status %d", w.Code)
	}
	return w.Body.String()
}

// The work lists draw one bulk checkbox per row, the Select bar, and the workless screens
// draw none of it.
func TestListRowsCarryTheBulkPick(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/lead", bulkMeta("Lead", "Acme"), nil},
		record{"SWE/other", bulkMeta("Lead", "Globex"), nil})
	s := startLists(t, root)

	page := s.get("/leads", "")
	says(t, page, `data-bulk-pick id="pick-SWE/lead" name="pick" value="SWE/lead" aria-label="Select Acme"`,
		`id="bulk-start" data-bulk-start`, `data-bulk-bar hidden`, `data-bulk-move hx-get="`+s.base+`/bulk/move" hx-include="#rows"`)
	if got := len(regexp.MustCompile(`data-bulk-pick`).FindAllString(page, -1)); got != 2 {
		t.Errorf("%d bulk checkboxes, want 2", got)
	}
	for _, at := range []string{"/today", "/search"} {
		if s.get(at, "") != "" && strings.Contains(s.get(at, ""), "data-bulk-pick") {
			t.Errorf("%s offers a bulk selection", at)
		}
	}
}

func TestBulkDialogNamesEveryRecordAndMovesThem(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/acme", bulkMeta("Lead", "Acme"), nil},
		record{"SWE/globex", bulkMeta("Lead", "Globex"), nil})
	s := startLists(t, root)

	page := s.get("/bulk/move?pick=SWE%2Facme&pick=SWE%2Fglobex", "")
	says(t, page, "Move 2 applications", "New status", "Acme", "Globex",
		`<option value="" disabled selected>Choose a status</option>`, `<option value="Draft">`, `<option value="Dismissed"`)
	silent(t, page, `class="button-primary"`)
	if got := bulkPicks(page); !slices.Equal(got, []string{"SWE/acme", "SWE/globex"}) {
		t.Errorf("the dialog holds %v", got)
	}

	page = s.get("/bulk/move?pick=SWE%2Facme&pick=SWE%2Fglobex&to=Dismissed", "")
	says(t, page, `<option value="Dismissed" selected>`, ">Confirm move</button>")
	answer := s.movedTo("/leads", "Dismissed", seenIn(t, page), "SWE/acme", "SWE/globex")
	says(t, answer, "Moved 2 applications to Dismissed", "Undo last change",
		`id="row-list"`, `hx-swap-oob="true"`, `id="queue-foot"`)
	if got := lastStatus(t, root, "SWE/acme"); got != "Dismissed" {
		t.Errorf("Acme is %s", got)
	}
	if got := lastStatus(t, root, "SWE/globex"); got != "Dismissed" {
		t.Errorf("Globex is %s", got)
	}

	// One Undo puts the whole batch back.
	says(t, s.form(address(t, answer, "hx-post", "/undo"), nil),
		"Undone · Moved 2 applications to Dismissed")
	if got := lastStatus(t, root, "SWE/acme"); got != "Lead" {
		t.Errorf("after Undo Acme is %s", got)
	}
	if got := lastStatus(t, root, "SWE/globex"); got != "Lead" {
		t.Errorf("after Undo Globex is %s", got)
	}
}

func TestBulkRejectsAnInvalidOrMissingTarget(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/draft", bulkMeta("Draft", "Acme"), nil})
	s := startLists(t, root)

	page := s.get("/bulk/move?pick=SWE%2Fdraft&to=Unknown", "")
	says(t, page, `<option value="" disabled selected>Choose a status</option>`)
	silent(t, page, `class="button-primary"`)
	values := url.Values{"pick": {"SWE/draft"}, "seen": {seenIn(t, page)}}
	for _, target := range []string{"", "Unknown"} {
		if target != "" {
			values.Set("to", target)
		}
		w := s.bulkRequest("/drafts", "/bulk/move", values)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /bulk/move with target %q: status %d", target, w.Code)
		}
		says(t, w.Body.String(), "Nothing was changed")
		silent(t, w.Body.String(), "Undo last change")
	}
	if got := lastStatus(t, root, "SWE/draft"); got != "Draft" {
		t.Errorf("a refused batch wrote: the Draft is %s", got)
	}
}

func TestBulkDismissTouchesOnlyLeadsAndDrafts(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/lead", bulkMeta("Lead", "Acme"), nil},
		record{"SWE/draft", bulkMeta("Draft", "Globex"), nil},
		record{"SWE/sent", bulkMeta("Applied", "Initech"), nil})
	s := startLists(t, root)

	answer := s.movedTo("/pipeline", "Dismissed", "", "SWE/lead", "SWE/draft", "SWE/sent")
	says(t, answer, "Moved 2 applications to Dismissed", "skipped: only Leads and Drafts can be dismissed")
	if got := lastStatus(t, root, "SWE/sent"); got != "Applied" {
		t.Errorf("the sent Application is %s", got)
	}
	if got := lastStatus(t, root, "SWE/lead"); got != "Dismissed" {
		t.Errorf("the Lead is %s", got)
	}
	if got := lastStatus(t, root, "SWE/draft"); got != "Dismissed" {
		t.Errorf("the Draft is %s", got)
	}
}

func TestBulkSkipsWhatIsAlreadyThere(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/one", bulkMeta("Draft", "Acme"), nil},
		record{"SWE/two", bulkMeta("Draft", "Globex"), nil},
		record{"SWE/lead", bulkMeta("Lead", "Initech"), nil})
	s := startLists(t, root)

	answer := s.movedTo("/drafts", "Draft", "", "SWE/one", "SWE/two", "SWE/lead")
	says(t, answer, "Moved 1 application to Draft", "skipped: already Draft")
	if got := lastStatus(t, root, "SWE/lead"); got != "Draft" {
		t.Errorf("the Lead is %s", got)
	}
}

func TestBulkPassesOverARowThatChangedSinceTheDialog(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/acme", bulkMeta("Lead", "Acme"), nil},
		record{"SWE/globex", bulkMeta("Lead", "Globex"), nil})
	s := startLists(t, root)

	page := s.get("/bulk/move?pick=SWE%2Facme&pick=SWE%2Fglobex", "")
	seen := seenIn(t, page)

	// Another tab moves one on while this dialog is open.
	moveOn(t, root, "SWE/acme", "Applied")

	answer := s.movedTo("/leads", "Dismissed", seen, "SWE/acme", "SWE/globex")
	says(t, answer, "Moved 1 application to Dismissed", "Acme changed since it was listed")
	if got := lastStatus(t, root, "SWE/acme"); got != "Applied" {
		t.Errorf("the changed Application is %s, want it left alone", got)
	}
	if got := lastStatus(t, root, "SWE/globex"); got != "Dismissed" {
		t.Errorf("the other is %s", got)
	}
}

func TestBulkNotReadyIsRefusedThenForced(t *testing.T) {
	t.Parallel()
	pdf := "%PDF-1.4\n%%EOF\n"
	root := workspaceWith(t,
		record{"SWE/draft", bulkMeta("Draft", "Acme"), map[string]string{"resume.md": "# Sam\n"}},
		record{"SWE/ready", bulkMeta("Draft", "Globex"), map[string]string{"attached/resume/Sam.pdf": pdf, "attached/cover-letter/Let.pdf": pdf}},
		record{"SWE/sent", bulkMeta("Applied", "Initech"), nil})
	s := startLists(t, root)

	reminder := "Submit each application outside Rolecall before marking it as Applied."
	query := "/bulk/move?pick=SWE%2Fdraft&pick=SWE%2Fready&pick=SWE%2Fsent"
	single := s.get("/bulk/move?pick=SWE%2Fready&to=Applied", "")
	says(t, single, ">Mark 1 application as applied</button>", reminder)
	silent(t, single, `name="force"`)
	page := s.get(query+"&to=Applied", "")
	says(t, page, `<option value="Applied" selected>`, ">Mark 2 applications as applied</button>", reminder,
		"already Applied", "1 of these has Documents that are not Ready", `name="force"`)
	other := s.get(query+"&to=Lead", "")
	says(t, other, `<option value="Lead" selected>`, ">Confirm move</button>")
	silent(t, other, reminder, "already Applied", `name="force"`)

	seen := seenIn(t, page)
	answer := s.movedTo("/pipeline", "Applied", seen, "SWE/draft", "SWE/ready", "SWE/sent")
	says(t, answer, ">Mark 2 applications as applied</button>", reminder,
		"Documents are not Ready", `name="force"`, "autofocus", "Tick the box")
	silent(t, answer, "Moved 2")
	for _, id := range []string{"SWE/draft", "SWE/ready"} {
		if got := lastStatus(t, root, id); got != "Draft" {
			t.Errorf("a refused batch wrote: %s is %s", id, got)
		}
	}

	values := url.Values{"to": {"Applied"}, "seen": {seen}, "force": {"1"}, "pick": {"SWE/draft", "SWE/ready", "SWE/sent"}}
	if w := s.bulkRequest("/pipeline", "/bulk/move", values); w.Code != http.StatusOK {
		t.Fatalf("the forced batch: status %d", w.Code)
	} else {
		says(t, w.Body.String(), "Moved 2 applications to Applied", "skipped: already Applied")
	}
	if got := lastStatus(t, root, "SWE/draft"); got != "Applied" {
		t.Errorf("after the yes the Draft is %s", got)
	}
}

func TestBulkRefusesAHostileOrMissingID(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/lead", bulkMeta("Lead", "Acme"), nil})
	s := startLists(t, root)

	// A hostile pick is named, not followed, and the good one still moves.
	answer := s.movedTo("/leads", "Dismissed", "", "SWE/../..", "SWE/nope", "", "SWE/lead")
	says(t, answer, "Moved 1 application to Dismissed", "skipped: not in this Workspace")
	if got := lastStatus(t, root, "SWE/lead"); got != "Dismissed" {
		t.Errorf("the good pick is %s", got)
	}

	// Nothing readable at all: nothing is moved.
	answer = s.movedTo("/leads", "Dismissed", "", "SWE/nope")
	says(t, answer, "Nothing was changed")
	silent(t, answer, "Moved ")
}

func TestBulkNeedsThePageToken(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/lead", bulkMeta("Lead", "Acme"), nil})
	s := startLists(t, root)
	before := lastStatus(t, root, "SWE/lead")
	values := url.Values{"pick": {"SWE/lead"}, "to": {"Dismissed"}}
	for _, token := range []string{"", strings.Repeat("0", 64)} {
		if w := s.bulkWith(token, "/leads", "/bulk/move", values); w.Code != http.StatusForbidden {
			t.Errorf("POST without a good token: status %d, want 403", w.Code)
		}
	}
	if got := lastStatus(t, root, "SWE/lead"); got != before {
		t.Errorf("a change without the page's token was written: %s", got)
	}
}

func TestBulkDoubleSubmitWritesOnce(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/acme", bulkMeta("Lead", "Acme"), nil},
		record{"SWE/globex", bulkMeta("Lead", "Globex"), nil})
	s := startLists(t, root)
	token := pageToken.FindStringSubmatch(s.get("/leads", ""))
	if token == nil {
		t.Fatal("no page token")
	}
	values := url.Values{"to": {"Dismissed"}, "seen": {"SWE%2Facme=Lead&SWE%2Fglobex=Lead"}}
	values.Add("pick", "SWE/acme")
	values.Add("pick", "SWE/globex")

	var wg sync.WaitGroup
	pages := make([]string, 4)
	for i := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pages[i] = s.bulkWith(token[1], "/leads", "/bulk/move", values).Body.String()
		}()
	}
	wg.Wait()

	moved := 0
	for _, page := range pages {
		if strings.Contains(page, "Undo last change<small>") {
			moved++
		}
	}
	if moved != 1 {
		t.Errorf("%d of four submits offered Undo, want 1", moved)
	}
	if got := lastStatus(t, root, "SWE/acme"); got != "Dismissed" {
		t.Errorf("Acme is %s", got)
	}
	says(t, s.form(address(t, s.get("/leads", ""), "hx-post", "/undo"), nil),
		"Undone · Moved 2 applications to Dismissed")
}

// A Draft offers to be recorded as applied. The button is the page's main one only when its
// files are ready, and a Lead has none.
func TestADraftOffersToBeRecordedAsApplied(t *testing.T) {
	t.Parallel()
	pdf := "%PDF-1.4\n%%EOF\n"
	covered := map[string]string{"attached/resume/Sam.pdf": pdf, "attached/cover-letter/Let.pdf": pdf}
	root := workspaceWith(t,
		record{"SWE/ready", bulkMeta("Draft", "Acme"), covered},
		record{"SWE/partial", bulkMeta("Draft", "Globex"), map[string]string{"attached/resume/Sam.pdf": "x"}},
		record{"SWE/lead", bulkMeta("Lead", "Initech"), covered})
	s := startLists(t, root)

	if got := bulkPicks(s.get("/pipeline?view=ready", "")); len(got) != 2 || !slices.Contains(got, "SWE/ready") || !slices.Contains(got, "SWE/lead") {
		t.Fatalf("derived Ready rows %v", got)
	}
	page := pane(t, s.get("/drafts?app=SWE%2Fready", ""))
	says(t, page, `id="do-record" class="button button-primary"`, "Record as applied", `to=Applied`)
	says(t, s.get("/move?app=SWE%2Fready&to=Applied", ""), "Change the Status of Acme", "Record as applied")

	partial := pane(t, s.get("/drafts?app=SWE%2Fpartial", ""))
	says(t, partial, "Record as applied")
	silent(t, partial, `id="do-record" class="button button-primary"`)
	silent(t, pane(t, s.get("/leads?app=SWE%2Flead", "")), "Record as applied")
}

// A file change is written and its Undo recorded under one lock, so a move from another tab
// in that instant cannot slip between them and leave the button naming the wrong change.
func TestAFileChangeAndAMoveKeepTheUndoHonest(t *testing.T) {
	t.Parallel()
	var records []record
	for i := range 10 {
		records = append(records, record{fmt.Sprintf("SWE/app%d", i), bulkMeta("Lead", fmt.Sprintf("Co %d", i)), nil})
	}
	root := workspaceWith(t, records...)
	s := startLists(t, root)
	token := pageToken.FindStringSubmatch(s.get("/drafts", ""))
	if token == nil {
		t.Fatal("no page token")
	}
	// A slow attach, so the move lands in the moment between its write and its record.
	contentType, body := multipartFile(t, "Sam.pdf", make([]byte, 4<<20))

	for i := range records {
		slug, id := fmt.Sprintf("app%d", i), fmt.Sprintf("SWE/app%d", i)
		attach := "/files/attach?app=" + url.QueryEscape(id) + "&document=resume"
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			s.raw(token[1], "/leads", attach, contentType, bytes.NewReader(body))
		}()
		time.Sleep(2 * time.Millisecond)
		go func() {
			defer wg.Done()
			s.raw(token[1], "/leads", "/move", "application/x-www-form-urlencoded",
				strings.NewReader(url.Values{"app": {id}, "to": {"Draft"}, "seen": {url.Values{id: {"Lead"}}.Encode()}}.Encode()))
		}()
		wg.Wait()

		// The Undo the last change left must be the one it names: an attach takes the file
		// away, a move puts the Status back, and neither does the other's work.
		page := s.get("/leads", "")
		label := between(t, page, `<button type="button" hx-post="`, "</button>")
		s.form(address(t, page, "hx-post", "/undo"), nil)
		held := len(files(t, filepath.Join(root, "jobs", "SWE", slug, "attached", "resume"))) > 0
		switch {
		case strings.Contains(label, "attached"):
			if held {
				t.Fatalf("round %d: the Undo names an attach but put the Status back", i)
			}
		case strings.Contains(label, "Moved"):
			if lastStatus(t, root, id) != "Lead" {
				t.Fatalf("round %d: the Undo names a move but took the file away", i)
			}
		default:
			t.Fatalf("round %d: the Undo in the spine names nothing: %s", i, label)
		}
	}
}

// multipartFile is the body of one file upload, and its content type.
func multipartFile(t *testing.T, filename string, content []byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	part, err := w.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

func TestPipelineFilteredBulk(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/a", bulkMeta("Draft", "Fern") + "fit: Strong\nsource: board\nwork_arrangement: remote\ncloses: 2027-01-15\npay_min: 90000\n", nil},
		record{"SWE/b", bulkMeta("Lead", "Orbit"), nil},
		record{"SWE/c", bulkMeta("Rejected", "Closed Co") + "close_reason: after-screen\n", nil},
		record{"SWE/d", bulkMeta("Dismissed", "Pass"), nil})
	s := startLists(t, root)
	page := s.get("/pipeline", "")
	if got := bulkPicks(page); len(got) != 2 {
		t.Fatalf("active %v", got)
	}
	says(t, page, "<table", "Preparing", "Interest", "Salary", "Arrangement", "Deadline", "Source")
	says(t, s.get("/pipeline?view=closed", ""), "Rejected · After screen")
	if got := bulkPicks(s.get("/pipeline?view=inactive", "")); len(got) != 4 {
		t.Fatalf("including inactive %v", got)
	}
	on := "/pipeline?view=preparing&fit=High&interest=Unassessed&source=board&deadline=2027-01-15&arrangement=remote&track=t%3ASWE&q=Fern&salary=Known"
	picks := bulkPicks(s.get(on, ""))
	if !slices.Equal(picks, []string{"SWE/a"}) {
		t.Fatalf("filtered %v", picks)
	}
	dialog := s.get("/bulk/move?pick=SWE%2Fa&to=Shortlisted", "")
	s.movedTo(on, "Shortlisted", seenIn(t, dialog), picks...)
	if lastStatus(t, root, "SWE/a") != "Shortlisted" || lastStatus(t, root, "SWE/b") != "Lead" {
		t.Fatal("wrong selection moved")
	}
}

func TestPipelineAcrossTracks(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/one", bulkMeta("Lead", "Acme") + "pay_min: 90000\npay_unit: year\n", nil},
		record{"Cloud/two", strings.Replace(bulkMeta("Draft", "Bean"), "track: SWE", "track: Cloud", 1) + "pay_min: 150000\npay_unit: year\n", nil})
	s := startLists(t, root)
	if got := bulkPicks(s.get("/pipeline?sort=company", "")); !slices.Equal(got, []string{"SWE/one", "Cloud/two"}) {
		t.Fatalf("tracks %v", got)
	}
	if got := bulkPicks(s.get("/pipeline?salary=150000", "")); !slices.Equal(got, []string{"Cloud/two"}) {
		t.Fatalf("salary %v", got)
	}
}

func TestPipelineBulkRechecksFilterBeforeWriting(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/a", bulkMeta("Lead", "Fern") + "source: board\n", nil}, record{"SWE/b", bulkMeta("Lead", "Orbit") + "source: other\n", nil})
	s := startLists(t, root)
	dialog := s.get("/bulk/move?pick=SWE%2Fa&pick=SWE%2Fb&to=Shortlisted", "")
	answer := s.movedTo("/pipeline?source=board", "Shortlisted", seenIn(t, dialog), "SWE/a", "SWE/b")
	if lastStatus(t, root, "SWE/b") != "Lead" {
		t.Fatal("hidden row moved")
	}
	says(t, answer, "no longer matches")
}
