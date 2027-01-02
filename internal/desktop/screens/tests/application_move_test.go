package screens_test

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// moveNow is the day these tests run on.
var moveNow = time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)

// mover is one run over a temp Workspace these tests fill, with what a browser holds.
type mover struct {
	*run
	root   string
	cookie *http.Cookie
	token  string
	opened string // the record acme as editStart found it, in the store's layout
}

// moveRecord is one Application the tests start with: its folder under jobs/SWE, its Status
// and any other meta.yml lines.
type moveRecord struct {
	slug, company, status string
	lines                 []string
	files                 []string // made under the folder, each holding its own path
	meta                  string   // the whole meta.yml, in place of the lines above
}

func moveStart(t *testing.T, records ...moveRecord) *mover {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	for _, r := range records {
		folder := filepath.Join(root, "jobs", "SWE", r.slug)
		status := r.status
		log := "status_log:\n  - {status: Lead, at: 2026-10-01T00:00:00Z}\n"
		if status != "Lead" {
			log += "  - {status: " + status + ", at: 2026-10-02T00:00:00Z}\n"
		}
		lines := append([]string{"schema: 1", "title: Engineer", "company: " + r.company, "track: SWE"}, r.lines...)
		text := strings.Join(lines, "\n") + "\n" + log
		if r.meta != "" {
			text = r.meta
		}
		put(t, filepath.Join(folder, "meta.yml"), text)
		for _, name := range r.files {
			put(t, filepath.Join(folder, filepath.FromSlash(name)), name)
		}
	}
	r := startIn(t, root, screens.WithClock(func() time.Time { return moveNow }))
	return signedInMover(t, r, root)
}

func signedInMover(t *testing.T, r *run, root string) *mover {
	t.Helper()
	m := &mover{run: r, root: root, cookie: r.signIn()}
	found := pageToken.FindStringSubmatch(m.get("/leads"))
	if found == nil {
		t.Fatal("no page token")
	}
	m.token = found[1]
	return m
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (m *mover) get(target string) string {
	m.t.Helper()
	res := m.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(m.cookie) })
	if res.StatusCode != http.StatusOK {
		m.t.Fatalf("GET %s: status %d, want 200", target, res.StatusCode)
	}
	return body(m.t, res)
}

// request is a POST as htmx sends it from the page at on, "" for none.
func (m *mover) request(target, on, token string, values url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, m.base+target, strings.NewReader(values.Encode()))
	req.Host = m.host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+m.host)
	req.Header.Set(tokenHeader, token)
	if on != "" {
		req.Header.Set("HX-Current-URL", "http://"+m.host+m.base+on)
	}
	req.AddCookie(m.cookie)
	w := httptest.NewRecorder()
	m.handler.ServeHTTP(w, req)
	return w
}

func (m *mover) post(target string, values url.Values) string {
	m.t.Helper()
	return m.postFrom("", target, values)
}

func (m *mover) postFrom(on, target string, values url.Values) string {
	m.t.Helper()
	w := m.request(target, on, m.token, values)
	if w.Code != http.StatusOK {
		m.t.Fatalf("POST %s: status %d", target, w.Code)
	}
	b, err := io.ReadAll(w.Result().Body)
	if err != nil {
		m.t.Fatal(err)
	}
	return string(b)
}

// move posts the Move dialog's form for slug, as the dialog drawn now sends it, with extra
// fields as name, value pairs.
func (m *mover) move(slug, to string, extra ...string) string {
	m.t.Helper()
	return m.post("/move", m.shown(slug, append([]string{"to", to}, extra...)...))
}

// shown is the form for slug with the Status its Move dialog shows now, as the dialog and the
// Dismiss button carry it, then extra fields as name, value pairs.
func (m *mover) shown(slug string, extra ...string) url.Values {
	m.t.Helper()
	return form(slug, append([]string{"seen", seenIn(m.t, m.get("/move?app=SWE%2F"+slug))}, extra...)...)
}

// dismiss presses slug's Dismiss button on the page at on, "" for none.
func (m *mover) dismiss(on, slug string) string {
	m.t.Helper()
	return m.postFrom(on, "/move/dismiss", m.shown(slug))
}

func form(slug string, extra ...string) url.Values {
	v := url.Values{"app": {"SWE/" + slug}}
	for i := 0; i+1 < len(extra); i += 2 {
		v.Set(extra[i], extra[i+1])
	}
	return v
}

func (m *mover) folder(slug string) string { return filepath.Join(m.root, "jobs", "SWE", slug) }

func (m *mover) meta(slug string) string {
	m.t.Helper()
	b, err := m.store.ReadText(m.folder(slug), "meta.yml")
	if err != nil {
		m.t.Fatal(err)
	}
	return string(b)
}

var statusEntry = regexp.MustCompile(`\{status: (\w+),`)

// history is the Statuses of an Application's status_log.
func (m *mover) history(slug string) (out []string) {
	m.t.Helper()
	for _, e := range statusEntry.FindAllStringSubmatch(m.meta(slug), -1) {
		out = append(out, e[1])
	}
	return out
}

func (m *mover) wantHistory(slug string, want ...string) {
	m.t.Helper()
	if got := m.history(slug); !slices.Equal(got, want) {
		m.t.Errorf("%s status_log is %v, want %v", slug, got, want)
	}
}

// other is the Workspace opened a second time, as another program that writes it.
func (m *mover) other() *store.Store {
	m.t.Helper()
	return another(m.t, m.root)
}

// patch is another program setting scalar keys of slug's record.
func (m *mover) patch(slug string, keys map[string]string) {
	m.t.Helper()
	if err := m.other().Patch(m.folder(slug), keys); err != nil {
		m.t.Fatal(err)
	}
}

// breakRecord makes slug's record one the store cannot read. mendRecord puts it right.
func (m *mover) breakRecord(slug string) {
	m.t.Helper()
	damage(m.t, m.root, "SWE/"+slug)
}

func (m *mover) mendRecord(slug string) {
	m.t.Helper()
	mend(m.t, m.root, "SWE/"+slug)
}

func (m *mover) exists(slug, name string) bool {
	_, err := os.Stat(filepath.Join(m.folder(slug), name))
	return err == nil
}

func (m *mover) undo(page string) string {
	m.t.Helper()
	return m.post("/undo?n="+undoSeq(m.t, page), nil)
}

func says(t *testing.T, page string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("the answer does not say %q:\n%s", w, page)
		}
	}
}

func silent(t *testing.T, page string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(page, w) {
			t.Errorf("the answer says %q and should not:\n%s", w, page)
		}
	}
}

var targetRadio = regexp.MustCompile(`name="to" value="(\w+)"`)

func offeredTargets(page string) (out []string) {
	for _, m := range targetRadio.FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	return out
}

var readyFiles = []string{"out/Ada Resume Role.pdf", "out/Ada Role Cover Letter.pdf", "resume.md", "jd.md"}

// actionIDs are the buttons and links beside a record's name, in order, the filled one starred,
// then what is behind More.
func actionIDs(t *testing.T, page string) (shown, menu []string) {
	t.Helper()
	head, more, _ := strings.Cut(between(t, page, `<div class="actions">`, `</details>`), `<div class="menu-list">`)
	read := func(part string) (out []string) {
		for _, m := range regexp.MustCompile(`<(?:button|a)[^>]* id="([^"]+)"[^>]*>`).FindAllStringSubmatch(part, -1) {
			id := m[1]
			if strings.Contains(m[0], "button-primary") {
				id += "*"
			}
			out = append(out, id)
		}
		return out
	}
	return read(head), read(more)
}

// Each Status has its own next action, filled, and the same Edit and More after it.
func TestRecordOffersItsActions(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "draft", company: "Hooli", status: "Draft"},
		moveRecord{slug: "ready", company: "Umbrella", status: "Draft", files: readyFiles},
		moveRecord{slug: "late", company: "Soylent", status: "Draft", lines: []string{"closes: 2026-11-01"}},
		moveRecord{slug: "due", company: "Globex", status: "Applied"},
		moveRecord{slug: "chased", company: "Stark", status: "Applied", lines: []string{"followed_up: " + moveNow.AddDate(0, 0, -1).Format(time.DateOnly)}},
		moveRecord{slug: "offer", company: "Initech", status: "Offer"},
		moveRecord{slug: "answer", company: "Wayne", status: "Offer", lines: []string{"next_step: {at: 2026-12-03, what: Reply}"}},
		moveRecord{slug: "closed", company: "Cyberdyne", status: "Rejected"},
		moveRecord{slug: "aside", company: "Tyrell", status: "Dismissed"})
	for _, c := range []struct{ slug, shown, menu string }{
		{"lead", "do-record* dismiss-record edit-record", "add-event record-move"},
		{"draft", "do-record edit-record", "dismiss-record add-event record-move"},
		{"ready", "do-record* edit-record", "dismiss-record add-event record-move"},
		{"late", "dismiss-record* date-record edit-record", "add-event record-move"},
		{"due", "also-record* talk-record edit-record", "date-follow-SWE/due quiet-follow-SWE/due no-record add-event record-move"},
		{"chased", "also-record talk-record edit-record", "date-follow-SWE/chased quiet-follow-SWE/chased no-record add-event record-move"},
		{"offer", "do-record* reply-record compare edit-record", "no-record add-event record-move"},
		{"answer", "reply-record* compare edit-record", "redate-record no-record add-event record-move"},
		{"closed", "edit-record", "record-move"},
		{"aside", "do-record* edit-record", "record-move"},
	} {
		shown, menu := actionIDs(t, m.get("/applications?app=SWE%2F"+c.slug))
		if got := strings.Join(shown, " "); got != c.shown {
			t.Errorf("%s offers %s, want %s", c.slug, got, c.shown)
		}
		if got := strings.Join(menu, " "); got != c.menu {
			t.Errorf("%s has %s behind More, want %s", c.slug, got, c.menu)
		}
	}
}

func TestMoveDialogOffersWhatEachStatusAllows(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "draft", company: "Acme", status: "Draft", files: []string{"attached/resume/Ada.pdf"}},
		moveRecord{slug: "ready", company: "Hooli", status: "Draft", files: readyFiles},
		moveRecord{slug: "applied", company: "Globex", status: "Applied"},
		moveRecord{slug: "kept", company: "Initech", status: "Rejected", lines: []string{"close_reason: salary"}, files: []string{"sent/resume.md"}})
	before := m.meta("draft")

	// Nothing is chosen for the Owner, and each Status says what it means.
	page := m.get("/move?app=SWE%2Fdraft")
	says(t, page, "Change the Status of Acme", "It is at Draft.", "You sent it", ">Save</button>")
	silent(t, page, " checked", `name="force"`, `name="application_id"`, "Recorded as sent")
	says(t, m.post("/move", m.shown("draft")), "Choose a Status first.")

	page = m.get("/move?app=SWE%2Fdraft&to=Applied")
	says(t, page, "Record as applied", "Nothing will be sent by Rolecall",
		"Ada.pdf · attached", "No attachment or built PDF", "Missing cover letter", "Its Documents are not Ready", `name="force"`, `name="application_id"`)
	silent(t, page, `name="close_reason"`, "checked></label>")
	if strings.Contains(page, `name="force" value="1" checked`) {
		t.Error("the yes to a move that isn't Ready is ticked for the Owner")
	}
	if got := offeredTargets(page); !slices.Contains(got, "Dismissed") || !slices.Contains(got, "Lead") || slices.Contains(got, "Draft") {
		t.Errorf("a Draft is offered %v", got)
	}

	says(t, m.get("/move?app=SWE%2Fready&to=Applied"), "Ada Resume Role.pdf · built PDF", "Ada Role Cover Letter.pdf · built PDF")
	silent(t, m.get("/move?app=SWE%2Fready&to=Applied"), `name="force"`, "Missing")

	page = m.get("/move?app=SWE%2Fapplied")
	if got := offeredTargets(page); slices.Contains(got, "Dismissed") || !slices.Equal(got[:3], []string{"Interviewing", "Offer", "Rejected"}) {
		t.Errorf("an Applied Application is offered %v", got)
	}
	silent(t, page, `name="close_reason"`, "Recorded as sent")
	says(t, m.get("/move?app=SWE%2Fapplied&to=Rejected"), `name="close_reason"`, "Why did it end?", "No response", "Move to Rejected")

	// A closed one keeps its reason in the field, and one with a sent/ says what becomes of it.
	says(t, m.get("/move?app=SWE%2Fkept&to=Withdrawn"), `name="close_reason" value="salary"`)
	page = m.get("/move?app=SWE%2Fkept&to=Applied")
	says(t, page, "A sent copy is already saved", `name="application_id"`, "Recorded as sent")

	// What was typed is carried to the next target, and closing then asks.
	says(t, m.get("/move?app=SWE%2Fapplied&to=Withdrawn&close_reason=moved+abroad"), `value="moved abroad"`, "data-draft hidden")
	says(t, m.get("/move?app=SWE%2Fdraft&to=Lead&application_id=REQ-7"), `<input type="hidden" name="application_id" value="REQ-7">`, "data-draft hidden")

	if m.meta("draft") != before {
		t.Error("opening the dialog wrote meta.yml")
	}
}

func TestMoveToAppliedAsksThenRecordsWhatWasSent(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "draft", company: "Acme", status: "Draft", files: []string{"resume.md", "jd.md", "attached/resume/Ada.pdf"}})

	page := m.move("draft", "Applied", "application_id", "REQ-42")
	says(t, page, "Documents are not Ready (Resume PDF and Cover Letter PDF not built)", "Tick the box", `value="REQ-42"`, `id="move-to-Applied"`)
	silent(t, page, "Moved to")
	m.wantHistory("draft", "Lead", "Draft")
	if m.exists("draft", "sent") {
		t.Fatal("a refused move froze sent/")
	}

	page = m.postFrom("/preparing?app=SWE%2Fdraft", "/move", m.shown("draft", "to", "Applied", "application_id", "REQ-42", "force", "1"))
	says(t, page, "Acme · Moved to Applied", "Undo last change", `id="record-body"`)
	m.wantHistory("draft", "Lead", "Draft", "Applied")
	manifest, err := os.ReadFile(filepath.Join(m.folder("draft"), "sent", "manifest.yml"))
	if err != nil {
		t.Fatal(err)
	}
	says(t, string(manifest), `application_id: "REQ-42"`, "Ada.pdf", "resume.md", "jd.md")

	// Undo sets the sent/ this move made aside, so a real application freezes afresh.
	says(t, m.undo(page), "Undone · Acme · Moved to Applied · its sent copy set aside")
	m.wantHistory("draft", "Lead", "Draft", "Applied", "Draft")
	if m.exists("draft", "sent") || !m.exists("draft", "sent.undone-"+moveNow.Format(time.DateOnly)) {
		t.Error("undo did not set sent/ aside")
	}
}

func TestSentPreviewUsesNewestBuiltPDF(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "ready", company: "Acme", status: "Draft",
		lines: []string{"cover_letter_requirement: omitted"}, files: []string{
			"out/Ada Resume Role.pdf", "out/resume-acme.pdf",
		}})
	old := moveNow.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(m.root, "jobs", "SWE", "ready", "out", "Ada Resume Role.pdf"), old, old); err != nil {
		t.Fatal(err)
	}
	page := m.get("/move?app=SWE%2Fready&to=Applied")
	says(t, page, "resume-acme.pdf · built PDF")
	silent(t, page, "Ada Resume Role.pdf")
}

func TestSentPreviewIncludesOptionalAndOtherPDFs(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "ready", company: "Hooli", status: "Draft",
		lines: []string{"cover_letter_requirement: omitted"}, files: []string{
			"out/Ada Resume Role.pdf", "out/Ada Role Cover Letter.pdf", "out/Portfolio.pdf", "attached/cover-letter/Intro.pdf",
		}})
	page := m.get("/move?app=SWE%2Fready&to=Applied")
	says(t, page, "Ada Resume Role.pdf · built PDF", "Cover letter · Optional", "Intro.pdf · attached",
		"Ada Role Cover Letter.pdf · built PDF", "Other PDFs", "Portfolio.pdf")
	silent(t, page, `name="force"`, "Missing cover letter")
	if m.exists("ready", "sent") {
		t.Fatal("the preview made a sent copy")
	}
}

func TestMoveToAppliedSaysWhereAnEarlierSentCopyIs(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "ready", company: "Hooli", status: "Draft",
		files: append([]string{"sent/old.txt"}, readyFiles...)})

	page := m.move("ready", "Applied", "application_id", "REQ-1")
	const aside = "sent.earlier-2026-11-20"
	says(t, page, "Moved to Applied · the earlier sent copy is now in "+aside)
	m.wantHistory("ready", "Lead", "Draft", "Applied")
	if !m.exists("ready", "sent/resume.md") || m.exists("ready", "sent/old.txt") || !m.exists("ready", aside+"/old.txt") {
		t.Error("the earlier sent copy was not set aside")
	}
	says(t, m.undo(page), "its sent copy set aside")
	if m.exists("ready", "sent/resume.md") || !m.exists("ready", "sent/old.txt") {
		t.Error("the earlier sent copy did not come back")
	}
}

func TestMoveRecordsAndUndoesACloseReason(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "applied", company: "Globex", status: "Applied"})

	page := m.move("applied", "Rejected", "close_reason", "after-screen")
	says(t, page, "Globex · Moved to Rejected")
	says(t, m.meta("applied"), `close_reason: "after-screen"`)
	says(t, m.move("applied", "Withdrawn", "close_reason", `took "another": offer`), "Moved to Withdrawn")
	says(t, m.meta("applied"), `close_reason: "took \"another\": offer"`)

	// A newline cannot make a second key.
	m.move("applied", "Rejected", "close_reason", "x\nstatus: Offer")
	silent(t, m.meta("applied"), "\nstatus: Offer")

	page = m.move("applied", "Applied", "force", "1", "close_reason", "ignored")
	silent(t, m.meta("applied"), "close_reason")
	says(t, m.undo(page), "Undone · Globex · Moved to Applied")
	says(t, m.meta("applied"), "close_reason")
}

func TestMoveRefusals(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "applied", company: "Globex", status: "Applied"},
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "gone", company: "Vandelay", status: "Lead"},
		moveRecord{slug: "broken", company: "Umbrella", status: "Lead"})
	applied := m.meta("applied")

	says(t, m.move("applied", "Dismissed"), "Only Leads and Drafts can be dismissed")
	says(t, m.dismiss("", "applied"), "Not dismissed · only Leads and Drafts can be dismissed")
	says(t, m.move("applied", "Archived"), "can’t move to that Status")
	says(t, m.move("applied", "Applied"), "Already Applied")
	says(t, m.post("/move/followed-up", form("lead")), "Follow-up not recorded · only Applied and Interviewing")
	for _, id := range []string{"", "../workspace.json", "SWE/../..", "SWE/nope", "/etc"} {
		says(t, m.post("/move", url.Values{"app": {id}, "to": {"Applied"}}), "Nothing was changed")
		says(t, m.post("/move/dismiss", url.Values{"app": {id}}), "Nothing was changed")
	}
	if m.meta("applied") != applied {
		t.Error("a refused change wrote meta.yml")
	}
	m.wantHistory("lead", "Lead")
	silent(t, m.get("/leads"), "Undo last change<small>")

	if err := os.RemoveAll(m.folder("gone")); err != nil {
		t.Fatal(err)
	}
	says(t, m.post("/move/dismiss", form("gone", "seen", "SWE%2Fgone=Lead")), "Nothing was changed")

	// A record that cannot be read is named, never quoted.
	values := m.shown("broken", "to", "Applied")
	m.breakRecord("broken")
	page := m.post("/move", values)
	says(t, page, "can’t read jobs/SWE/broken")
	silent(t, page, "SECRET", "that Application is not in this Workspace")
}

func TestMoveNeedsThePageToken(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "applied", company: "Globex", status: "Applied"})
	lead, applied := m.meta("lead"), m.meta("applied")
	for target, values := range map[string]url.Values{
		"/move":             form("lead", "to", "Draft"),
		"/move/dismiss":     form("lead"),
		"/move/followed-up": form("applied"),
		"/undo?n=1":         nil,
	} {
		for _, token := range []string{"", strings.Repeat("0", 64)} {
			if w := m.request(target, "", token, values); w.Code != http.StatusForbidden {
				t.Errorf("POST %s with a bad token: status %d, want 403", target, w.Code)
			}
		}
		// A GET changes nothing.
		m.send(http.MethodGet, target+"?"+values.Encode(), func(q *http.Request) { q.AddCookie(m.cookie) })
	}
	if m.meta("lead") != lead || m.meta("applied") != applied {
		t.Error("a change without the page's token was written")
	}
}

// elsewhere is another program appending status to slug's status_log while a dialog is open.
func (m *mover) elsewhere(slug, status string) {
	m.t.Helper()
	if _, err := m.other().AppendStatus(m.folder(slug), status, time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)); err != nil {
		m.t.Fatal(err)
	}
}

// The Move dialog carries the Status it showed, and a move of one changed since is refused
// as a bulk move's is: nothing is written over the other program's move.
func TestAStaleMoveIsRefused(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "same", company: "Globex", status: "Lead"},
		moveRecord{slug: "sent", company: "Initech", status: "Lead"})

	dialog := m.shown("lead", "to", "Draft")
	m.elsewhere("lead", "Applied")
	changed := m.meta("lead")
	page := m.postFrom("/leads?app=SWE%2Flead", "/move", dialog)
	says(t, page, "Not moved · changed to Applied elsewhere · Acme", `id="record-body"`)
	silent(t, page, "Moved to", "Undo last change<small>")
	if m.meta("lead") != changed {
		t.Errorf("a stale move wrote meta.yml:\n%s", m.meta("lead"))
	}

	// Moved elsewhere to where the dialog would have put it: already there.
	dialog = m.shown("same", "to", "Draft")
	m.elsewhere("same", "Draft")
	says(t, m.post("/move", dialog), "Globex · Already Draft. Nothing more was written.")
	m.wantHistory("same", "Lead", "Draft")

	// A target the new Status does not take is still named as a change made elsewhere.
	dialog = m.shown("sent", "to", "Dismissed")
	m.elsewhere("sent", "Applied")
	says(t, m.post("/move", dialog), "Not moved · changed to Applied elsewhere · Initech")
	m.wantHistory("sent", "Lead", "Applied")

	// A form that does not say what it showed moves nothing.
	says(t, m.post("/move", form("lead", "to", "Offer")), "Nothing was changed · that form is out of date")
	m.wantHistory("lead", "Lead", "Applied")

	// Drawn again, the dialog shows where it is now and moves from there.
	says(t, m.get("/move?app=SWE%2Flead"), "It is at Applied.")
	says(t, m.move("lead", "Interviewing"), "Acme · Moved to Interviewing")
	m.wantHistory("lead", "Lead", "Applied", "Interviewing")
}

// Dismiss carries the Status the record showed: a Lead made a Draft elsewhere could still be
// dismissed, but not by a button drawn for the Lead.
func TestAStaleDismissIsRefused(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "lead", company: "Acme", status: "Lead"})

	actions := between(t, m.get("/leads?app=SWE%2Flead"), `<div class="actions">`, `</details>`)
	seen := seenIn(t, actions)
	if seen != "SWE%2Flead=Lead" {
		t.Fatalf("the Dismiss button carries %q, want the Lead it shows", seen)
	}
	m.elsewhere("lead", "Draft")
	changed := m.meta("lead")
	page := m.postFrom("/leads?app=SWE%2Flead", "/move/dismiss", form("lead", "seen", seen))
	says(t, page, "Not dismissed · changed to Draft elsewhere · Acme")
	silent(t, page, "· Dismissed", "Undo last change<small>")
	if m.meta("lead") != changed {
		t.Errorf("a stale Dismiss wrote meta.yml:\n%s", m.meta("lead"))
	}
	says(t, m.post("/move/dismiss", form("lead")), "Nothing was changed · that form is out of date")
	m.wantHistory("lead", "Lead", "Draft")

	// Drawn again, it dismisses the Draft.
	says(t, m.dismiss("", "lead"), "Acme · Dismissed")
	m.wantHistory("lead", "Lead", "Draft", "Dismissed")
}

// meta.yml changed under an open dialog while its Status stayed: the move goes ahead from
// what is there now, keeping the other program's change, and a close reason the Owner left as
// the dialog showed it is not written over the newer one.
func TestAMoveKeepsWhatChangedInMetaYml(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "kept", company: "Acme", status: "Rejected", lines: []string{"close_reason: salary"}},
		moveRecord{slug: "typed", company: "Globex", status: "Rejected", lines: []string{"close_reason: salary"}},
		moveRecord{slug: "titled", company: "Initech", status: "Lead"})
	dialog := m.shown("kept", "to", "Withdrawn")
	says(t, m.get("/move?app=SWE%2Fkept&to=Withdrawn"), `name="close_reason" value="salary"`, `name="close_reason_seen" value="salary"`)
	dialog.Set("close_reason", "salary") // left as the dialog showed it
	dialog.Set("close_reason_seen", "salary")
	m.patch("kept", map[string]string{"close_reason": "role-closed"})
	says(t, m.post("/move", dialog), "Acme · Moved to Withdrawn")
	m.wantHistory("kept", "Lead", "Rejected", "Withdrawn")
	says(t, m.meta("kept"), `close_reason: "role-closed"`)

	// A reason the Owner typed is theirs, and is written.
	dialog = m.shown("typed", "to", "Withdrawn", "close_reason", "after-interview", "close_reason_seen", "salary")
	m.patch("typed", map[string]string{"close_reason": "role-closed"})
	says(t, m.post("/move", dialog), "Globex · Moved to Withdrawn")
	says(t, m.meta("typed"), `close_reason: "after-interview"`)

	// Another key changed: the move appends, and keeps it.
	dialog = m.shown("titled", "to", "Draft")
	m.patch("titled", map[string]string{"title": "Principal Engineer"})
	says(t, m.post("/move", dialog), "Initech · Moved to Draft")
	m.wantHistory("titled", "Lead", "Draft")
	says(t, m.meta("titled"), `title: "Principal Engineer"`)
}

// A refused stale move takes no Undo slot: the change before it can still be undone.
func TestUndoAfterAStaleRefusal(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "one", company: "Acme", status: "Lead"},
		moveRecord{slug: "two", company: "Globex", status: "Lead"})
	page := m.dismiss("", "one")
	dialog := m.shown("two", "to", "Draft")
	m.elsewhere("two", "Applied")
	says(t, m.post("/move", dialog), "Not moved · changed to Applied elsewhere · Globex")
	says(t, m.get("/stats"), "Undo last change<small>Acme · Dismissed")
	says(t, m.undo(page), "Undone · Acme · Dismissed")
	m.wantHistory("one", "Lead", "Dismissed", "Lead")
	m.wantHistory("two", "Lead", "Applied")
}

var nowIn = regexp.MustCompile(`now in <a href="/[^"]*?(/[a-z]+)\?([^"]*)">([^<]*)</a>`)

// where is the screen address, its query and the words of a "now in" link, or nil.
func where(page string) []string {
	if found := nowIn.FindStringSubmatch(page); found != nil {
		return []string{found[1], html.UnescapeString(found[2]), found[3]}
	}
	return nil
}

// A move or Undo that takes the record out of the list on screen says where it went and
// links to it there; one that leaves it in the list does not.
func TestAMoveSaysWhereTheRecordWent(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "draft", company: "Globex", status: "Draft", files: readyFiles},
		moveRecord{slug: "found", company: "Initech", status: "Lead"})
	want := func(page string, place ...string) {
		t.Helper()
		if got := where(page); !slices.Equal(got, place) {
			t.Errorf("the answer says it went to %q, want %q", got, place)
		}
	}

	page := m.dismiss("/leads", "lead")
	says(t, page, "Acme · Dismissed")
	want(page) // leaving is what a decision does, and the tab beside it counts one more

	// Undone from where it went, it leaves that view again.
	undo := m.postFrom("/leads?view=dismissed", "/undo?n="+undoSeq(t, page), nil)
	says(t, undo, "Undone · Acme · Dismissed")
	want(undo, "/leads", "app=SWE%2Flead", "Leads")

	page = m.postFrom("/preparing", "/move", m.shown("draft", "to", "Applied"))
	want(page, "/waiting", "app=SWE%2Fdraft", "Waiting to hear")
	// Undone on the screen it came from, it is back in view.
	undo = m.postFrom("/preparing", "/undo?n="+undoSeq(t, page), nil)
	says(t, undo, "Undone · Globex · Moved to Applied")
	want(undo)

	// Search still lists it, its own page still shows it, and a move with no list on
	// screen has none to leave.
	want(m.postFrom("/leads?app=SWE%2Ffound", "/move", m.shown("found", "to", "Shortlisted")))
	want(m.postFrom("/search", "/move", m.shown("found", "to", "Draft")))
	want(m.move("found", "Lead"))
}

func TestADoubleSubmitWritesOnce(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "move", company: "Acme", status: "Draft", files: readyFiles},
		moveRecord{slug: "dismiss", company: "Globex", status: "Lead"},
		moveRecord{slug: "follow", company: "Initech", status: "Applied"})

	twice := func(target string, values url.Values) (pages []string) {
		var wg sync.WaitGroup
		out := make(chan string, 4)
		for range 4 {
			wg.Go(func() { out <- m.request(target, "/applications", m.token, values).Body.String() })
		}
		wg.Wait()
		close(out)
		for p := range out {
			pages = append(pages, p)
		}
		return pages
	}
	written := func(pages []string) (n int) {
		for _, p := range pages {
			if strings.Contains(p, "Undo last change<small>") && !strings.Contains(p, "Already") && !strings.Contains(p, "already") {
				n++
			}
		}
		return n
	}
	for _, c := range []struct {
		target string
		values url.Values
		slug   string
		want   []string
	}{
		{"/move", m.shown("move", "to", "Applied"), "move", []string{"Lead", "Draft", "Applied"}},
		{"/move/dismiss", m.shown("dismiss"), "dismiss", []string{"Lead", "Dismissed"}},
		{"/move/followed-up", form("follow"), "follow", []string{"Lead", "Applied"}},
	} {
		pages := twice(c.target, c.values)
		m.wantHistory(c.slug, c.want...)
		already := 0
		for _, p := range pages {
			if strings.Contains(p, "Already") || strings.Contains(p, "already recorded") {
				already++
			}
		}
		if already != 3 {
			t.Errorf("%s four times: %d said it was already done, want 3 (%d offered Undo)", c.target, already, written(pages))
		}
	}
	if got := strings.Count(m.meta("follow"), "followed_up:"); got != 1 {
		t.Errorf("followed_up written %d times", got)
	}
}

// A follow-up recorded on Today is ticked in its place, and its own Undo brings it back there.
func TestUndoRestoresFollowUpInToday(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "first", company: "Globex", status: "Applied", lines: []string{"followed_up: 2026-10-05"}},
		moveRecord{slug: "next", company: "Acme", status: "Applied", lines: []string{"followed_up: 2026-10-06"}})
	m.get("/today")
	page := m.postFrom("/today", "/move/followed-up", form("first"))
	says(t, page, "Globex · Follow-up recorded", `id="today" class="today"`)
	row := between(t, page, `<li id="follow-SWE/first"`, "</li>")
	says(t, row, `class="done fresh"`, "Followed up. Next due Fri 4 Dec.", `aria-label="Undo Globex · Follow-up recorded" autofocus>Undo`)
	if strings.Index(page, "follow-SWE/first") > strings.Index(page, "follow-SWE/next") {
		t.Error("the finished follow-up lost its place")
	}
	restored := m.postFrom("/today", "/undo?n="+undoSeq(t, page), nil)
	says(t, restored, "Undone · Globex · Follow-up recorded")
	row = between(t, restored, `<li id="follow-SWE/first"`, "</li>")
	says(t, row, "autofocus>Globex", ">Followed up</button>")

	// A page opened afresh lists what was done today, not where it was.
	m.postFrom("/today", "/move/followed-up", form("first"))
	page = m.get("/today")
	silent(t, page, `id="follow-SWE/first"`)
	says(t, between(t, page, `id="done"`, "</section>"), "Globex", "Followed up.")
}

func TestFollowUpAndDismissAreUndone(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "applied", company: "Globex", status: "Applied", lines: []string{"followed_up: 2026-10-05"}},
		moveRecord{slug: "lead", company: "Acme", status: "Lead"})

	page := m.postFrom("/today", "/move/followed-up", form("applied"))
	says(t, page, "Globex · Follow-up recorded · All follow-ups recorded", "Undo last change<small>Globex · Follow-up recorded")
	says(t, m.meta("applied"), moveNow.Format(time.DateOnly))
	says(t, m.post("/move/followed-up", form("applied")), "already recorded today")
	// The Undo button is in the spine on every page, so any tab can press it.
	says(t, m.get("/stats"), "Undo last change<small>Globex · Follow-up recorded")
	says(t, m.undo(page), "Undone · Globex · Follow-up recorded", `<div id="undo-last" class="undo-last" hidden>`)
	says(t, m.meta("applied"), "followed_up: \"2026-10-05\"")

	page = m.dismiss("", "lead")
	says(t, page, "Acme · Dismissed")
	m.wantHistory("lead", "Lead", "Dismissed")
	says(t, m.undo(page), "Undone · Acme · Dismissed")
	m.wantHistory("lead", "Lead", "Dismissed", "Lead")
	says(t, m.undo(page), "no longer the last one")
	m.wantHistory("lead", "Lead", "Dismissed", "Lead")
}

func TestUndoRefusesAStaleButton(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "one", company: "Acme", status: "Lead"},
		moveRecord{slug: "two", company: "Globex", status: "Lead"})
	first := m.dismiss("", "one")
	second := m.dismiss("", "two")
	says(t, m.undo(first), "no longer the last one")
	m.wantHistory("one", "Lead", "Dismissed")
	m.wantHistory("two", "Lead", "Dismissed")

	// A change of another kind takes the slot too.
	says(t, m.post("/settings/preference", url.Values{"key": {"remote"}, "value": {"anywhere"}}), "Undo last change<small>")
	says(t, m.undo(second), "no longer the last one")
	m.wantHistory("two", "Lead", "Dismissed")
}

func TestUndoAfterAnotherProgramEditedTheFile(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "moved", company: "Acme", status: "Lead"},
		moveRecord{slug: "noted", company: "Globex", status: "Lead"},
		moveRecord{slug: "broken", company: "Initech", status: "Lead"},
		moveRecord{slug: "followed", company: "Hooli", status: "Applied"})
	// Its Status moved on: the undo is refused, nothing is written and the button goes.
	page := m.dismiss("", "moved")
	m.elsewhere("moved", "Draft")
	changed := m.meta("moved")
	says(t, m.undo(page), "Acme · Not undone · it was moved, or its sent copy changed, since the move", `class="undo-last" hidden`)
	if m.meta("moved") != changed {
		t.Error("a refused undo wrote meta.yml")
	}

	// Another key changed: the undo only appends, and keeps the edit.
	page = m.dismiss("", "noted")
	m.patch("noted", map[string]string{"title": "Principal Engineer"})
	says(t, m.undo(page), "Undone · Globex · Dismissed")
	says(t, m.meta("noted"), `title: "Principal Engineer"`)
	m.wantHistory("noted", "Lead", "Dismissed", "Lead")

	// The file cannot be read: it is named, and Undo stays until it can be.
	page = m.dismiss("", "broken")
	m.breakRecord("broken")
	answer := m.undo(page)
	says(t, answer, "Initech · Not undone · can’t read jobs/SWE/broken")
	silent(t, answer, "SECRET")
	m.mendRecord("broken")
	says(t, m.undo(page), "Undone · Initech · Dismissed")

	page = m.post("/move/followed-up", form("followed"))
	if err := m.other().SetFollowedUp(m.folder("followed"), "2026-11-19"); err != nil {
		t.Fatal(err)
	}
	says(t, m.undo(page), "Hooli · Not undone · another follow-up was recorded since")
	says(t, m.meta("followed"), "2026-11-19")
}

func TestMoveAsksAboutAnAppointment(t *testing.T) {
	t.Parallel()
	const booked = `next_step: {at: 2026-12-03T10:30, what: "Phone screen"}`
	start := func() *mover {
		return moveStart(t, moveRecord{slug: "role", company: "Relay", status: "Interviewing", lines: []string{booked}})
	}
	const seen = "2026-12-03T10:30 Phone screen"

	m := start()
	page := m.get("/move?app=SWE%2Frole&to=Offer")
	says(t, page, "Appointment · 3 Dec · 10:30 · Phone screen", `value="keep">Keep`, `value="reschedule">Reschedule`, `value="clear">Clear`)
	silent(t, page, `value="keep" checked`, `value="clear" checked`)
	says(t, m.move("role", "Offer", "booked", seen), "Choose Keep, Reschedule or Clear")
	says(t, m.move("role", "Offer", "plan", "keep", "booked", "another"), "The appointment changed since this was opened")
	says(t, m.move("role", "Offer", "plan", "reschedule", "booked", seen, "new_at", "soonish"), "Enter a real date", `aria-invalid="true"`, `value="soonish"`)
	says(t, m.move("role", "Offer", "plan", "reschedule", "booked", seen, "new_at", "2026-12-03 10:30", "new_what", "Phone screen"), "Enter a different date")
	m.wantHistory("role", "Lead", "Interviewing")

	// An offer's next step is the day it needs an answer, so an appointment kept becomes a
	// date of its own.
	dates := func(m *mover) (out []string) {
		events, err := m.other().ApplicationEvents("SWE/role")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			if !e.TakenBack() {
				out = append(out, e.At+" "+e.Title+" "+e.Outcome)
			}
		}
		return out
	}
	page = m.move("role", "Offer", "plan", "keep", "booked", seen, "reply_day", "2026-12-03")
	says(t, page, "Moved to Offer · reply by")
	says(t, m.meta("role"), `next_step: {at: 2026-12-03, what: "Reply to the offer"}`)
	if got := dates(m); !slices.Equal(got, []string{"2026-12-03T10:30 Phone screen "}) {
		t.Errorf("an appointment kept beside an offer: %q", got)
	}
	// Both fall on one day, and the record shows both.
	record := m.get("/applications?app=SWE%2Frole")
	says(t, record, "reply due", "Phone screen")
	silent(t, record, "no reply date")
	says(t, m.undo(page), "Undone · Relay · Moved to Offer")
	says(t, m.meta("role"), booked)
	if got := dates(m); len(got) != 0 {
		t.Errorf("Undo left %q", got)
	}

	m = start()
	page = m.move("role", "Withdrawn", "plan", "clear", "booked", seen)
	says(t, page, "Moved to Withdrawn · appointment cleared")
	silent(t, m.meta("role"), "next_step")
	says(t, m.undo(page), "Undone · Relay · Moved to Withdrawn")
	says(t, m.meta("role"), booked)

	m = start()
	page = m.move("role", "Applied", "force", "1", "plan", "reschedule", "booked", seen, "new_at", "19 Dec 15:00", "new_what", "Decision")
	says(t, page, "Moved to Applied · appointment moved")
	says(t, m.meta("role"), `next_step: {at: 2026-12-19T15:00, what: "Decision"}`)
	says(t, m.undo(page), "Undone")
	says(t, m.meta("role"), booked)

	// A booking made since is not overwritten by the undo.
	m = start()
	page = m.move("role", "Offer", "plan", "clear", "booked", seen)
	if err := m.other().SetNextStep(m.folder("role"), &store.NextStep{At: "2027-01-05"}); err != nil {
		t.Fatal(err)
	}
	says(t, m.undo(page), "Undone")
	says(t, m.meta("role"), "next_step: {at: 2027-01-05}")

	says(t, m.get("/move/when?new_at=19+Dec+15:00"), "19 Dec 2026 · 15:00 · In 29 days")
	if got := m.get("/move/when?new_at=%3Cb%3E"); got != "" {
		t.Errorf("an unreadable date echoes %q", got)
	}
}

func TestDismissAsksWhenAnAppointmentIsBooked(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "lead", company: "Acme", status: "Lead", lines: []string{"next_step: {at: 2026-12-03}"}})
	w := m.request("/move/dismiss", "", m.token, m.shown("lead"))
	if w.Header().Get("HX-Retarget") != "#dialog-body" || w.Header().Get("HX-Reswap") != "innerHTML" {
		t.Errorf("the dialog is not sent to the dialog: %v", w.Header())
	}
	says(t, w.Body.String(), "Change the Status of Acme", "Appointment · 3 Dec", "Move to Dismissed")
	m.wantHistory("lead", "Lead")
	says(t, m.move("lead", "Dismissed", "plan", "clear", "booked", "2026-12-03 "), "Moved to Dismissed")
}

// A change made in a list redraws the list under its filters; one made on a record redraws
// that record, wherever the change put it.
func TestAChangeRedrawsWhatItWasMadeOn(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Alpha Co", status: "Lead"},
		moveRecord{slug: "b", company: "Beta Co", status: "Lead"},
		moveRecord{slug: "c", company: "Gamma Co", status: "Lead"},
		moveRecord{slug: "other", company: "Zorg", status: "Lead", lines: []string{"fit: Poor"}})
	page := m.dismiss("/leads?q=Co&sort=company", "a")
	says(t, page, `id="row-list"`, `hx-swap-oob="true"`, `id="queue-foot"`, `id="selects"`, `id="row-SWE/b"`, `id="row-SWE/c"`, "2 of 3 Leads")
	silent(t, page, `id="row-SWE/a"`, `id="row-SWE/other"`, `id="record-body"`)

	page = m.dismiss("/leads?q=Co&sort=company&app=SWE%2Fc", "c")
	says(t, page, `id="record-body"`, `data-rolecall-app="SWE/c"`, `hx-swap-oob="true"`, "Restore to Leads")
	silent(t, page, `id="row-list"`)
	// The last one leaves an empty list that says so.
	says(t, m.dismiss("/leads?q=Zorg", "other"), "No matches")
}
