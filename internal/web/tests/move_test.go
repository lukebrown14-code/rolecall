package web_test

import (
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

	"github.com/lukebrown14-code/rolecall/internal/web"
)

// moveNow is the day these tests run on.
var moveNow = time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)

// mover is one run over a temp Workspace these tests fill, with what a browser holds.
type mover struct {
	*run
	root   string
	cookie *http.Cookie
	token  string
}

// moveRecord is one Application the tests start with: its folder under jobs/SWE, its Status
// and any other meta.yml lines.
type moveRecord struct {
	slug, company, status string
	lines                 []string
	files                 []string // made under the folder, each holding its own path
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
		put(t, filepath.Join(folder, "meta.yml"), strings.Join(lines, "\n")+"\n"+log)
		for _, name := range r.files {
			put(t, filepath.Join(folder, filepath.FromSlash(name)), name)
		}
	}
	r := startIn(t, root, web.WithClock(func() time.Time { return moveNow }))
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

// move posts the Move dialog's form for slug, with extra fields as name, value pairs.
func (m *mover) move(slug, to string, extra ...string) string {
	m.t.Helper()
	return m.post("/move", form(slug, append([]string{"to", to}, extra...)...))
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
	b, err := os.ReadFile(filepath.Join(m.folder(slug), "meta.yml"))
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

func TestRecordOffersItsActions(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "applied", company: "Globex", status: "Applied"},
		moveRecord{slug: "offer", company: "Initech", status: "Offer"})
	for _, c := range []struct {
		page                    string
		dismiss, followUp, move bool
	}{
		{"/leads?app=SWE%2Flead", true, false, true},
		{"/pipeline?app=SWE%2Fapplied", false, true, true},
		{"/pipeline?app=SWE%2Foffer", false, false, true},
	} {
		page := m.get(c.page)
		actions := between(t, page, `<div class="lede-actions">`, `data-focus-record`)
		timing := between(t, page, `<div class="rail-block rail-first">`, `</section>`)
		for _, b := range []struct {
			part, want string
			on         bool
		}{{actions, `>Dismiss</button>`, c.dismiss}, {actions, `id="record-move"`, c.move}, {timing, `>Record follow-up</button>`, c.followUp}} {
			if strings.Contains(b.part, b.want) != b.on {
				t.Errorf("%s: %q shown %v, want %v", c.page, b.want, !b.on, b.on)
			}
		}
	}
}

func TestMoveDialogOffersWhatEachStatusAllows(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "draft", company: "Acme", status: "Draft", files: []string{"attached/resume/Ada.pdf"}},
		moveRecord{slug: "ready", company: "Hooli", status: "Draft", files: readyFiles},
		moveRecord{slug: "applied", company: "Globex", status: "Applied"},
		moveRecord{slug: "kept", company: "Initech", status: "Rejected", lines: []string{"close_reason: salary"}, files: []string{"sent/resume.md"}})
	before := m.meta("draft")

	page := m.get("/move?app=SWE%2Fdraft")
	says(t, page, "Move Acme", "Currently Draft", "Mark as applied", "Nothing will be sent by Rolecall",
		"Ada.pdf", "No file", "Missing cover letter", "Its Documents are not Ready", `name="force"`, `name="application_id"`)
	silent(t, page, `name="close_reason"`, "checked></label>")
	if strings.Contains(page, `name="force" value="1" checked`) {
		t.Error("the yes to a move that isn't Ready is ticked for the Owner")
	}
	if got := offeredTargets(page); !slices.Contains(got, "Dismissed") || !slices.Contains(got, "Lead") || slices.Contains(got, "Draft") {
		t.Errorf("a Draft is offered %v", got)
	}

	says(t, m.get("/move?app=SWE%2Fready"), "built PDF")
	silent(t, m.get("/move?app=SWE%2Fready"), `name="force"`, "Missing")

	page = m.get("/move?app=SWE%2Fapplied")
	if got := offeredTargets(page); slices.Contains(got, "Dismissed") || !slices.Equal(got[:3], []string{"Interviewing", "Rejected", "Withdrawn"}) {
		t.Errorf("an Applied Application is offered %v", got)
	}
	silent(t, page, `name="close_reason"`, "Recorded as sent")
	says(t, m.get("/move?app=SWE%2Fapplied&to=Rejected"), `name="close_reason"`, "Close reason · optional", "No response", "Move to Rejected")

	// A closed one keeps its reason in the field, and a kept sent/ takes no new ID.
	says(t, m.get("/move?app=SWE%2Fkept&to=Withdrawn"), `name="close_reason" value="salary"`)
	page = m.get("/move?app=SWE%2Fkept&to=Applied")
	says(t, page, "A sent copy is already saved")
	silent(t, page, `name="application_id"`, "Recorded as sent")

	// What was typed is carried to the next target, and closing then asks.
	says(t, m.get("/move?app=SWE%2Fapplied&to=Withdrawn&close_reason=moved+abroad"), `value="moved abroad"`, "data-draft hidden")
	says(t, m.get("/move?app=SWE%2Fdraft&to=Lead&application_id=REQ-7"), `<input type="hidden" name="application_id" value="REQ-7">`, "data-draft hidden")

	if m.meta("draft") != before {
		t.Error("opening the dialog wrote meta.yml")
	}
}

func TestMoveToAppliedAsksThenRecordsWhatWasSent(t *testing.T) {
	m := moveStart(t, moveRecord{slug: "draft", company: "Acme", status: "Draft", files: []string{"resume.md", "jd.md", "attached/resume/Ada.pdf"}})

	page := m.move("draft", "Applied", "application_id", "REQ-42")
	says(t, page, "Documents are not Ready (Resume PDF and Cover Letter PDF not built)", "Tick the box", `value="REQ-42"`, `id="move-to-Applied"`)
	silent(t, page, "Moved to")
	m.wantHistory("draft", "Lead", "Draft")
	if m.exists("draft", "sent") {
		t.Fatal("a refused move froze sent/")
	}

	page = m.postFrom("/drafts?app=SWE%2Fdraft", "/move", form("draft", "to", "Applied", "application_id", "REQ-42", "force", "1"))
	says(t, page, "Acme · Moved to Applied", "Undo last change", `id="row-list"`)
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

func TestMoveToAppliedKeepsAnEarlierSentCopy(t *testing.T) {
	m := moveStart(t, moveRecord{slug: "ready", company: "Hooli", status: "Draft",
		files: append([]string{"sent/old.txt"}, readyFiles...)})

	page := m.move("ready", "Applied", "application_id", "REQ-1")
	says(t, page, "the application ID cannot be recorded")
	m.wantHistory("ready", "Lead", "Draft")

	says(t, m.move("ready", "Applied"), "Moved to Applied (earlier sent copy kept)")
	m.wantHistory("ready", "Lead", "Draft", "Applied")
	if m.exists("ready", "sent/resume.md") || !m.exists("ready", "sent/old.txt") {
		t.Error("the sent/ that was there changed")
	}
}

func TestMoveRecordsAndUndoesACloseReason(t *testing.T) {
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
	m := moveStart(t,
		moveRecord{slug: "applied", company: "Globex", status: "Applied"},
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "gone", company: "Vandelay", status: "Lead"},
		moveRecord{slug: "broken", company: "Umbrella", status: "Lead"})
	applied := m.meta("applied")

	says(t, m.move("applied", "Dismissed"), "Only Leads and Drafts can be dismissed")
	says(t, m.post("/move/dismiss", form("applied")), "Not dismissed · only Leads and Drafts can be dismissed")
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
	says(t, m.post("/move/dismiss", form("gone")), "Nothing was changed")

	// A meta.yml that cannot be read is named, never quoted.
	put(t, filepath.Join(m.folder("broken"), "meta.yml"), "schema: 1\nstatus_log: SECRET\n  - nonsense\n")
	page := m.move("broken", "Applied")
	says(t, page, "can’t read jobs/SWE/broken/meta.yml")
	silent(t, page, "SECRET", "nonsense")
}

func TestMoveNeedsThePageToken(t *testing.T) {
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

func TestMoveStillHappensWhenTheStatusChangedUnderTheDialog(t *testing.T) {
	m := moveStart(t, moveRecord{slug: "lead", company: "Acme", status: "Lead"})
	m.get("/move?app=SWE%2Flead&to=Draft")
	put(t, filepath.Join(m.folder("lead"), "meta.yml"), m.meta("lead")+"  - {status: Interviewing, at: 2026-10-03T00:00:00Z}\n")
	says(t, m.move("lead", "Draft"), "Moved to Draft")
	if h := m.history("lead"); h[len(h)-1] != "Draft" {
		t.Errorf("status_log ends %v, want Draft", h)
	}
}

func TestADoubleSubmitWritesOnce(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "move", company: "Acme", status: "Draft", files: readyFiles},
		moveRecord{slug: "dismiss", company: "Globex", status: "Lead"},
		moveRecord{slug: "follow", company: "Initech", status: "Applied"})

	twice := func(target string, values url.Values) (pages []string) {
		var wg sync.WaitGroup
		out := make(chan string, 4)
		for range 4 {
			wg.Go(func() { out <- m.request(target, "/pipeline", m.token, values).Body.String() })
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
		{"/move", form("move", "to", "Applied"), "move", []string{"Lead", "Draft", "Applied"}},
		{"/move/dismiss", form("dismiss"), "dismiss", []string{"Lead", "Dismissed"}},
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

func TestFollowUpAndDismissAreUndone(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "applied", company: "Globex", status: "Applied", lines: []string{"followed_up: 2026-10-05"}},
		moveRecord{slug: "lead", company: "Acme", status: "Lead"})

	page := m.postFrom("/today", "/move/followed-up", form("applied"))
	says(t, page, "Globex · Follow-up recorded · All follow-ups recorded", "Undo last change<small>Globex · Follow-up recorded")
	says(t, m.meta("applied"), moveNow.Format(time.DateOnly))
	says(t, m.post("/move/followed-up", form("applied")), "already recorded today")
	// The Undo button is under More on every page, so any tab can press it.
	says(t, m.get("/stats"), "Undo last change<small>Globex · Follow-up recorded")
	says(t, m.undo(page), "Undone · Globex · Follow-up recorded", `<div id="more-undo" class="more-undo" hidden>`)
	says(t, m.meta("applied"), "followed_up: \"2026-10-05\"")

	page = m.post("/move/dismiss", form("lead"))
	says(t, page, "Acme · Dismissed")
	m.wantHistory("lead", "Lead", "Dismissed")
	says(t, m.undo(page), "Undone · Acme · Dismissed")
	m.wantHistory("lead", "Lead", "Dismissed", "Lead")
	says(t, m.undo(page), "no longer the last one")
	m.wantHistory("lead", "Lead", "Dismissed", "Lead")
}

func TestUndoRefusesAStaleButton(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "one", company: "Acme", status: "Lead"},
		moveRecord{slug: "two", company: "Globex", status: "Lead"})
	first := m.post("/move/dismiss", form("one"))
	second := m.post("/move/dismiss", form("two"))
	says(t, m.undo(first), "no longer the last one")
	m.wantHistory("one", "Lead", "Dismissed")
	m.wantHistory("two", "Lead", "Dismissed")

	// A change of another kind takes the slot too.
	says(t, m.post("/settings/search/remote", url.Values{"remote": {"anywhere"}}), "Undo last change<small>")
	says(t, m.undo(second), "no longer the last one")
	m.wantHistory("two", "Lead", "Dismissed")
}

func TestUndoAfterAnotherProgramEditedTheFile(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "moved", company: "Acme", status: "Lead"},
		moveRecord{slug: "noted", company: "Globex", status: "Lead"},
		moveRecord{slug: "broken", company: "Initech", status: "Lead"},
		moveRecord{slug: "followed", company: "Hooli", status: "Applied"})
	edit := func(slug, old, new string) {
		put(t, filepath.Join(m.folder(slug), "meta.yml"), strings.Replace(m.meta(slug), old, new, 1))
	}

	// Its Status moved on: the undo is refused, nothing is written and the button goes.
	page := m.post("/move/dismiss", form("moved"))
	edit("moved", "status: Dismissed", "status: Draft")
	changed := m.meta("moved")
	says(t, m.undo(page), "Acme · Not undone · its Status changed since the move", `class="more-undo" hidden`)
	if m.meta("moved") != changed {
		t.Error("a refused undo wrote meta.yml")
	}

	// Another key changed: the undo only appends, and keeps the edit.
	page = m.post("/move/dismiss", form("noted"))
	edit("noted", "title: Engineer", "title: Principal Engineer")
	says(t, m.undo(page), "Undone · Globex · Dismissed")
	says(t, m.meta("noted"), "title: Principal Engineer")
	m.wantHistory("noted", "Lead", "Dismissed", "Lead")

	// The file cannot be read: it is named, and Undo stays until it can be.
	page = m.post("/move/dismiss", form("broken"))
	good := m.meta("broken")
	put(t, filepath.Join(m.folder("broken"), "meta.yml"), "schema: 1\nstatus_log: SECRET\n  - nonsense\n")
	answer := m.undo(page)
	says(t, answer, "Initech · Not undone · can’t read jobs/SWE/broken/meta.yml")
	silent(t, answer, "SECRET")
	put(t, filepath.Join(m.folder("broken"), "meta.yml"), good)
	says(t, m.undo(page), "Undone · Initech · Dismissed")

	page = m.post("/move/followed-up", form("followed"))
	edit("followed", moveNow.Format(time.DateOnly), "2026-11-19")
	says(t, m.undo(page), "Hooli · Not undone · another follow-up was recorded since")
	says(t, m.meta("followed"), "2026-11-19")
}

func TestMoveAsksAboutAnAppointment(t *testing.T) {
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

	says(t, m.move("role", "Offer", "plan", "keep", "booked", seen), "Moved to Offer")
	says(t, m.meta("role"), booked)

	m = start()
	page = m.move("role", "Withdrawn", "plan", "clear", "booked", seen)
	says(t, page, "Moved to Withdrawn · appointment cleared")
	silent(t, m.meta("role"), "next_step")
	says(t, m.undo(page), "Undone · Relay · Moved to Withdrawn")
	says(t, m.meta("role"), booked)

	m = start()
	page = m.move("role", "Offer", "plan", "reschedule", "booked", seen, "new_at", "19 Dec 15:00", "new_what", "Decision")
	says(t, page, "Moved to Offer · appointment moved")
	says(t, m.meta("role"), `next_step: {at: 2026-12-19T15:00, what: "Decision"}`)
	says(t, m.undo(page), "Undone")
	says(t, m.meta("role"), booked)

	// A booking made since is not overwritten by the undo.
	m = start()
	page = m.move("role", "Offer", "plan", "clear", "booked", seen)
	put(t, filepath.Join(m.folder("role"), "meta.yml"), strings.Replace(m.meta("role"), "status_log:", "next_step: {at: 2027-01-05}\nstatus_log:", 1))
	says(t, m.undo(page), "Undone")
	says(t, m.meta("role"), "next_step: {at: 2027-01-05}")

	says(t, m.get("/move/when?new_at=19+Dec+15:00"), "19 Dec 2026 · 15:00 · In 29 days")
	if got := m.get("/move/when?new_at=%3Cb%3E"); got != "" {
		t.Errorf("an unreadable date echoes %q", got)
	}
}

func TestDismissAsksWhenAnAppointmentIsBooked(t *testing.T) {
	m := moveStart(t, moveRecord{slug: "lead", company: "Acme", status: "Lead", lines: []string{"next_step: {at: 2026-12-03}"}})
	w := m.request("/move/dismiss", "", m.token, form("lead"))
	if w.Header().Get("HX-Retarget") != "#dialog-body" || w.Header().Get("HX-Reswap") != "innerHTML" {
		t.Errorf("the dialog is not sent to the dialog: %v", w.Header())
	}
	says(t, w.Body.String(), "Move Acme", "Appointment · 3 Dec", "Move to Dismissed")
	m.wantHistory("lead", "Lead")
	says(t, m.move("lead", "Dismissed", "plan", "clear", "booked", "2026-12-03 "), "Moved to Dismissed")
}

var selected = regexp.MustCompile(`id="record-body"[^>]*?data-rolecall-app="([^"]*)"`)

func TestAChangeChoosesTheNextRow(t *testing.T) {
	m := moveStart(t,
		moveRecord{slug: "a", company: "Alpha Co", status: "Lead"},
		moveRecord{slug: "b", company: "Beta Co", status: "Lead"},
		moveRecord{slug: "c", company: "Gamma Co", status: "Lead"},
		moveRecord{slug: "other", company: "Zorg", status: "Lead", lines: []string{"fit: Poor"}})

	next := func(page, want string) {
		t.Helper()
		found := selected.FindStringSubmatch(page)
		if found == nil {
			t.Fatalf("the answer chooses no row:\n%s", page)
		}
		if found[1] != want {
			t.Errorf("chose %s, want %s", found[1], want)
		}
		says(t, page, `id="row-list"`, `hx-swap-oob="true"`, `id="queue-foot"`, `id="selects"`, `id="pane-name"`)
	}
	// The filter and sort stay, and the row after the one that left is chosen.
	on := "/leads?q=Co&sort=company&app=SWE%2Fa"
	page := m.postFrom(on, "/move/dismiss", form("a"))
	next(page, "SWE/b")
	silent(t, page, `id="row-SWE/a"`, `id="row-SWE/other"`)
	says(t, page, `id="row-SWE/c"`, "2 applications")
	if !strings.Contains(page, `value="SWE/b"`) {
		t.Error("the filter form does not carry the new choice")
	}
	// The last row leaving chooses the one before it.
	next(m.postFrom("/leads?q=Co&sort=company&app=SWE%2Fc", "/move/dismiss", form("c")), "SWE/b")
	// A row that stays stays chosen.
	next(m.postFrom("/search?app=SWE%2Fb", "/move/dismiss", form("b")), "SWE/b")
	// The last one leaves an empty list that says so.
	says(t, m.postFrom("/leads?q=Zorg&app=SWE%2Fother", "/move/dismiss", form("other")), "No matching applications")
}
