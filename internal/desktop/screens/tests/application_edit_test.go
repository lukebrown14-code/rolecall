package screens_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// editMeta is an Application with what a save must keep: a booked step, a plain contact
// entry and one with both an email and a link. The Workspace imports it, so the record
// reads back in the store's own layout, which is the mover's opened text.
const editMeta = `schema: 1
title: Engineer
company: Acme
track: SWE
closes: 2026-12-01
pay_min: 100
pay_unit: hour
next_step: {at: 2026-12-03T10:30, what: "Phone screen"}
contacts:
  - {name: "Sam Lee", role: "Recruiter", email: sam.lee@example.test}
  - {name: Kim, email: jo@example.test, url: https://example.test/kim}
status_log:
  - {status: Lead, at: 2026-10-01T00:00:00Z}
  - {status: Applied, at: 2026-10-02T00:00:00Z}
`

// samLine and kimLine are the two contacts as the store writes them.
const (
	samLine = `  - {name: "Sam Lee", role: "Recruiter", email: "sam.lee@example.test"}`
	kimLine = `  - {name: "Kim", email: "jo@example.test", url: "https://example.test/kim"}`
)

// editStart is a Workspace holding one Application, acme, imported from meta. The mover's
// opened text is that record as the store writes it.
func editStart(t *testing.T, meta string) *mover {
	t.Helper()
	m := moveStart(t, moveRecord{slug: "acme", company: "Acme", status: "Lead", meta: meta})
	m.opened = m.meta("acme")
	return m
}

// editing is the Edit dialog as a browser holds it: where it posts and what it sends.
type editing struct {
	m      *mover
	page   string
	action string
	form   url.Values
}

func (m *mover) edit(slug string) *editing {
	m.t.Helper()
	return m.readForm(m.get("/edit?app=SWE%2F" + slug))
}

// readForm is the dialog's form in page, with what the browser would send from it.
func (m *mover) readForm(page string) *editing {
	m.t.Helper()
	e := &editing{m: m, page: page}
	var action string
	e.form, action = formIn(m.t, page, "/edit?")
	e.action = strings.TrimPrefix(action, m.base)
	return e
}

// set types values into fields, as name, value pairs.
func (e *editing) set(pairs ...string) *editing {
	for i := 0; i+1 < len(pairs); i += 2 {
		if !e.form.Has(pairs[i]) {
			e.m.t.Fatalf("the form has no field %q", pairs[i])
		}
		e.form.Set(pairs[i], pairs[i+1])
	}
	return e
}

// person types into row i of the People list.
func (e *editing) person(i int, part, value string) *editing {
	e.form["person_"+part][i] = value
	return e
}

// rows posts one of the People buttons and returns the redrawn form.
func (e *editing) rows(op string, row string) *editing {
	e.m.t.Helper()
	return e.m.readForm(e.m.post("/edit/people?app=SWE%2Facme&op="+op+"&row="+row, e.form))
}

func (e *editing) save() string {
	e.m.t.Helper()
	return e.m.post(e.action, e.form)
}

func (m *mover) wantMeta(want string) {
	m.t.Helper()
	if got := m.meta("acme"); got != want {
		m.t.Errorf("meta.yml is\n%s\nwant\n%s", got, want)
	}
}

func replaced(t *testing.T, text string, pairs ...string) string {
	t.Helper()
	for i := 0; i+1 < len(pairs); i += 2 {
		if !strings.Contains(text, pairs[i]) {
			t.Fatalf("no %q to replace", pairs[i])
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

// Every save changes only the lines of what was edited.
func TestEditChangesOnlyTheEditedLines(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit func(e *editing) *editing
		want []string
	}{
		"title": {func(e *editing) *editing { return e.set("title", "Staff Engineer") },
			[]string{`title: "Engineer"`, `title: "Staff Engineer"`}},
		"closes and fit": {func(e *editing) *editing { return e.set("closes", "2027-01-05", "fit", "Good") },
			[]string{`closes: "2026-12-01"`, "closes: \"2027-01-05\"\nfit: \"Good\""}},
		"cover letter": {func(e *editing) *editing { return e.set("cover_letter_requirement", "requested") },
			[]string{`pay_min: "100"`, "cover_letter_requirement: \"requested\"\npay_min: \"100\""}},
		"next step what": {func(e *editing) *editing { return e.set("next_step_what", "Onsite") },
			[]string{`what: "Phone screen"`, `what: "Onsite"`}},
		"next step date": {func(e *editing) *editing { return e.set("next_step_at", "2026-12-09 14:00") },
			[]string{"at: 2026-12-03T10:30", "at: 2026-12-09T14:00"}},
		"next step cleared": {func(e *editing) *editing { return e.set("next_step_at", "", "next_step_what", "") },
			[]string{"next_step: {at: 2026-12-03T10:30, what: \"Phone screen\"}\n", ""}},
		"a contact's role": {func(e *editing) *editing { return e.person(0, "role", "Hiring manager") },
			[]string{samLine, `  - {name: "Sam Lee", role: "Hiring manager", email: "sam.lee@example.test"}`}},
		"contacts reordered": {func(e *editing) *editing { return e.rows("down", "0") },
			[]string{samLine + "\n" + kimLine, kimLine + "\n" + samLine}},
		"a contact removed": {func(e *editing) *editing { return e.rows("remove", "0") },
			[]string{samLine + "\n", ""}},
		"a contact added": {func(e *editing) *editing {
			return e.rows("add", "").person(2, "name", "Ada").person(2, "reach", "https://example.test/ada")
		},
			[]string{kimLine, kimLine + "\n  - {name: \"Ada\", url: \"https://example.test/ada\"}"}},
		"the pay": {func(e *editing) *editing { return e.set("pay_min", "110", "pay_max", "130", "currency", "aud") },
			[]string{`pay_min: "100"`, "pay_min: \"110\"\npay_max: \"130\"", `pay_unit: "hour"`, "pay_unit: \"hour\"\ncurrency: \"AUD\""}},
		"the ad's facts and the salary answer": {func(e *editing) *editing {
			return e.set("source", "seek", "recruiter", "Hays", "employment_type", "contract", "term_months", "12",
				"extension", "possible", "sponsorship", "not-offered", "salary_expected", "160000",
				"salary_basis", "incl_super", "salary_stated_as", "$160k")
		}, []string{`closes: "2026-12-01"`, "closes: \"2026-12-01\"\nsource: \"seek\"",
			`pay_min: "100"`, `recruiter: "Hays"
employment_type: "contract"
term_months: "12"
extension: "possible"
sponsorship: "not-offered"
pay_min: "100"`,
			`pay_unit: "hour"`, `pay_unit: "hour"
salary_expected: "160000"
salary_basis: "incl_super"
salary_stated_as: "$160k"`}},
	} {
		t.Run(name, func(t *testing.T) {
			m := editStart(t, editMeta)
			out := c.edit(m.edit("acme")).save()
			says(t, out, "Acme", "Saved", `aria-label="Undo Acme · Edited"`, "Undo last change<small>Acme · Edited")
			m.wantMeta(replaced(t, m.opened, c.want...))
			// Undo puts every line back.
			says(t, m.undo(out), "Undone · Acme · Edited")
			m.wantMeta(m.opened)
		})
	}
}

func TestEditCloseReason(t *testing.T) {
	t.Parallel()
	meta := replaced(t, editMeta, "status: Applied, at: 2026-10-02T00:00:00Z}\n",
		"status: Applied, at: 2026-10-02T00:00:00Z}\n  - {status: Rejected, at: 2026-10-03T00:00:00Z}\n")
	m := editStart(t, meta)
	m.edit("acme").set("close_reason", "salary").save()
	m.wantMeta(replaced(t, m.opened, `pay_min: "100"`, "close_reason: \"salary\"\npay_min: \"100\""))
	m.edit("acme").set("close_reason", "").save()
	m.wantMeta(m.opened)

	open := editStart(t, editMeta).edit("acme")
	if open.form.Has("close_reason") {
		t.Error("an Applied Application was offered a close reason")
	}
}

func TestEditWithNothingChangedWritesNothing(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	says(t, m.edit("acme").save(), "Nothing changed")
	m.wantMeta(m.opened)
}

func TestEditRefusals(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit  func(e *editing) *editing
		field string
		says  string
	}{
		"no title":      {func(e *editing) *editing { return e.set("title", " ") }, "edit-title", "Title is required"},
		"no such date":  {func(e *editing) *editing { return e.set("closes", "30 Feb") }, "edit-closes", "Closes isn&#39;t a real date"},
		"not a link":    {func(e *editing) *editing { return e.set("url", "acme careers") }, "edit-url", "URL must start with https://"},
		"what, no date": {func(e *editing) *editing { return e.set("next_step_at", "") }, "edit-next_step_at", "Add a date, or clear What"},
		"pay in words":  {func(e *editing) *editing { return e.set("pay_min", "lots") }, "edit-pay_min", "digits only"},
		"pay reversed":  {func(e *editing) *editing { return e.set("pay_max", "50") }, "edit-pay_max", "Pay to is below Pay from"},
		"pay to alone":  {func(e *editing) *editing { return e.set("pay_min", "", "pay_max", "50") }, "edit-pay_min", "Add the lower figure"},
		"no such money": {func(e *editing) *editing { return e.set("currency", "dollars") }, "edit-currency", "three-letter"},
		"half a month":  {func(e *editing) *editing { return e.set("term_months", "1.5") }, "edit-term_months", "whole number"},
		"salary range":  {func(e *editing) *editing { return e.set("salary_expected", "150-160k") }, "edit-salary_expected", "one figure"},
		"a role and no one": {func(e *editing) *editing { return e.person(0, "name", "").person(0, "reach", "") },
			"edit-person_name-0", "Add a name or an email"},
		"not an email": {func(e *editing) *editing { return e.person(1, "reach", "kim@") }, "edit-person_reach-1", "you@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			m := editStart(t, editMeta)
			e := c.edit(m.edit("acme").set("company", "Globex"))
			out := e.save()
			says(t, out, c.says, "data-draft")
			if !strings.Contains(between(t, out, `id="`+c.field+`"`, ">"), `aria-invalid="true"`) {
				t.Errorf("%s is not marked:\n%s", c.field, out)
			}
			// Every typed value comes back, the good ones too.
			again := m.readForm(out)
			for key, want := range e.form {
				if got := again.form[key]; !slices.Equal(got, want) {
					t.Errorf("%s came back as %q, typed %q", key, got, want)
				}
			}
			m.wantMeta(m.opened)
		})
	}
}

// A value saved by hand that a rule would refuse does not block another edit.
func TestEditKeepsAnUntouchedValueItWouldRefuse(t *testing.T) {
	t.Parallel()
	meta := replaced(t, editMeta, "closes: 2026-12-01\n", "closes: 2026-12-01\nurl: acme careers page\n")
	m := editStart(t, meta)
	says(t, m.edit("acme").set("company", "Globex").save(), "Saved")
	m.wantMeta(replaced(t, m.opened, `company: "Acme"`, `company: "Globex"`))
}

func TestEditAsksWhenMetaChanged(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Staff Engineer")
	m.patch("acme", map[string]string{"company": "Initech", "title": "Developer"})
	if err := m.other().SetNextStep(m.folder("acme"), &store.NextStep{At: "2026-12-03T10:30", What: "Onsite"}); err != nil {
		t.Fatal(err)
	}
	disk := m.meta("acme")

	out := e.save()
	says(t, out, "Application changed since you opened this", "Company", "Initech", "What", "Onsite",
		"you changed this too", "Save anyway", "Reload")
	m.wantMeta(disk)
	asked := m.readForm(out)
	if got := asked.form.Get("title"); got != "Staff Engineer" {
		t.Errorf("the typed title came back as %q", got)
	}
	anyway := strings.TrimPrefix(address(t, out, "hx-post", "anyway="), m.base)

	// It changed again after the question: ask again.
	m.patch("acme", map[string]string{"recruiter": "Hays"})
	later := m.meta("acme")
	out = m.post(anyway, asked.form)
	says(t, out, "Application changed since you opened this")
	m.wantMeta(later)

	anyway = strings.TrimPrefix(address(t, out, "hx-post", "anyway="), m.base)
	says(t, m.post(anyway, m.readForm(out).form), "Saved")
	// Only what was typed is written: the other writer's company and step stand.
	m.wantMeta(replaced(t, later, `title: "Developer"`, `title: "Staff Engineer"`))
}

func TestEditReloadShowsTheNewerValues(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Staff Engineer")
	m.patch("acme", map[string]string{"company": "Initech"})
	disk := m.meta("acme")
	out := e.save()
	reload := strings.TrimPrefix(address(t, out, "hx-get", "/edit?app="), m.base)
	fresh := m.readForm(m.get(reload))
	if fresh.form.Get("company") != "Initech" || fresh.form.Get("title") != "Engineer" {
		t.Errorf("reload drew company %q, title %q", fresh.form.Get("company"), fresh.form.Get("title"))
	}
	says(t, fresh.save(), "Nothing changed")
	m.wantMeta(disk)
}

// A contact another writer added is kept when the Owner did not touch People.
func TestEditLeavesAContactAddedMeanwhile(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Staff Engineer")
	other := m.other()
	was, err := other.Rescan(m.folder("acme"))
	if err != nil {
		t.Fatal(err)
	}
	if err := other.SetContacts(m.folder("acme"), append(was.Contacts, store.Contact{Name: "Zed"})); err != nil {
		t.Fatal(err)
	}
	disk := m.meta("acme")
	out := e.save()
	says(t, out, "Application changed", "People", "Zed")
	m.post(strings.TrimPrefix(address(t, out, "hx-post", "anyway="), m.base), m.readForm(out).form)
	m.wantMeta(replaced(t, disk, `title: "Engineer"`, `title: "Staff Engineer"`))
}

func TestEditJobDescription(t *testing.T) {
	t.Parallel()
	meta := replaced(t, editMeta, "closes: 2026-12-01\n", "closes: 2026-12-01\nfit: Good\njd_completeness: summary\n")
	m := editStart(t, meta)
	jd := filepath.Join(m.folder("acme"), "jd.md")
	put(t, jd, "Old ad.\n")
	read := func() string {
		b, err := os.ReadFile(jd)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// A browser sends CRLF line breaks.
	out := m.edit("acme").set("jd", "New ad.\r\n\r\nSecond line.\r\n", "jd_completeness", "full").save()
	says(t, out, "Saved", "Good fit was judged on the earlier ad", "assess it again")
	if got := read(); got != "New ad.\n\nSecond line.\n" {
		t.Errorf("jd.md is %q", got)
	}
	m.wantMeta(replaced(t, m.opened, `jd_completeness: "summary"`, `jd_completeness: "full"`))

	// Changed since the form opened: refused, the typed text kept, nothing written.
	e := m.edit("acme").set("jd", "My edit.", "title", "Staff Engineer")
	put(t, jd, "Somebody else's ad.\n")
	out = e.save()
	says(t, out, "jd.md changed since you opened this", "My edit.", "Somebody else&#39;s ad.", "Reload")
	if got := read(); got != "Somebody else's ad.\n" {
		t.Errorf("jd.md is %q", got)
	}
	m.wantMeta(replaced(t, m.opened, `jd_completeness: "summary"`, `jd_completeness: "full"`))
	// Saving again does not get past it.
	says(t, m.readForm(out).save(), "jd.md changed since you opened this")

	// A newer ad the Owner did not touch is asked about, since a new ad changes the record's
	// revision, and is left alone when the Owner saves anyway.
	e = m.edit("acme").set("title", "Staff Engineer")
	put(t, jd, "Newest ad.\n")
	out = e.save()
	says(t, out, "Application changed since you opened this", "Job description")
	says(t, m.post(strings.TrimPrefix(address(t, out, "hx-post", "anyway="), m.base), m.readForm(out).form), "Saved")
	if got := read(); got != "Newest ad.\n" {
		t.Errorf("jd.md is %q", got)
	}

	// A Fit set in the same save is judged on the new ad, so there is no warning.
	out = m.edit("acme").set("jd", "Third ad.", "fit", "Strong").save()
	says(t, out, "Saved")
	if strings.Contains(out, "judged on the earlier ad") {
		t.Errorf("a save that sets the Fit warns about the earlier ad")
	}
}

// An ad that came while the form was open, and cannot be shown, is a changed one. What was typed
// stays in the form and never goes over it.
func TestEditNeverReplacesAnAdItCannotCompare(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("A long ad.\n", 22_000)
	for name, c := range map[string]struct {
		opened, typed, says string
		link                bool
	}{
		"too large":             {typed: "Short ad.", says: "too large to edit here"},
		"too large and cleared": {opened: "Old ad.", says: "too large to edit here"},
		"a link":                {typed: "Short ad.", says: "can’t be read", link: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := editStart(t, editMeta)
			jd := filepath.Join(m.folder("acme"), "jd.md")
			if c.opened != "" {
				put(t, jd, c.opened)
			}
			e := m.edit("acme").set("jd", c.typed, "title", "Staff Engineer")
			if c.link {
				elsewhere := filepath.Join(t.TempDir(), "ad.md")
				put(t, elsewhere, long)
				if err := os.Symlink(elsewhere, jd); err != nil {
					t.Skip(err)
				}
			} else {
				put(t, jd, long)
			}
			for range 2 { // sending it again does not get past it
				out := e.save()
				says(t, out, "jd.md changed since you opened this", c.says)
				if strings.Contains(out, "Save anyway") {
					t.Error("Save anyway is offered over an ad that cannot be compared")
				}
				e = m.readForm(out)
				if got := e.form.Get("jd"); got != c.typed {
					t.Errorf("the typed ad came back as %q, want %q", got, c.typed)
				}
			}
			m.wantMeta(m.opened)
			if b, err := os.ReadFile(jd); err != nil || string(b) != long {
				t.Errorf("jd.md holds %d bytes, %v, want the newer %d", len(b), err, len(long))
			}
		})
	}
}

func TestEditLeavesAnOversizedAdAlone(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	jd := filepath.Join(m.folder("acme"), "jd.md")
	long := strings.Repeat("A long ad.\n", 22_000)

	// It came while the form was open, and the Owner typed no ad.
	e := m.edit("acme").set("title", "Staff Engineer")
	put(t, jd, long)
	out := e.save()
	says(t, out, "Application changed since you opened this", "Job description")
	says(t, m.post(strings.TrimPrefix(address(t, out, "hx-post", "anyway="), m.base), m.readForm(out).form), "Saved")
	// It was there when the form opened.
	says(t, m.edit("acme").set("title", "Principal Engineer").save(), "Saved")
	m.wantMeta(replaced(t, m.opened, `title: "Engineer"`, `title: "Principal Engineer"`))
	if b, err := os.ReadFile(jd); err != nil || string(b) != long {
		t.Errorf("jd.md holds %d bytes, %v, want %d", len(b), err, len(long))
	}
}

// Undo of a new ad puts jd.md and the record back as they were, and leaves sent/, out/ and
// the kept .previous/ copy alone.
func TestEditUndoOfTheAd(t *testing.T) {
	t.Parallel()
	meta := replaced(t, editMeta, "closes: 2026-12-01\n", "closes: 2026-12-01\njd_completeness: summary\n")
	m := editStart(t, meta)
	folder := m.folder("acme")
	others := map[string]string{"sent/jd.md": "Old ad.\r\n", "out/Resume.pdf": "PDF", ".previous/jd.md": "An MCP client's copy.\n"}
	put(t, filepath.Join(folder, "jd.md"), "Old ad.\r\n")
	for name, text := range others {
		put(t, filepath.Join(folder, name), text)
	}
	out := m.edit("acme").set("jd", "New ad.", "jd_completeness", "full").save()
	says(t, out, "Saved", "Undo last change<small>Acme · Edited")
	says(t, m.undo(out), "Undone · Acme · Edited")
	m.wantMeta(m.opened)
	for name, want := range map[string]string{"jd.md": "Old ad.\r\n", "sent/jd.md": others["sent/jd.md"],
		"out/Resume.pdf": others["out/Resume.pdf"], ".previous/jd.md": others[".previous/jd.md"]} {
		if b, err := os.ReadFile(filepath.Join(folder, name)); err != nil || string(b) != want {
			t.Errorf("%s is %q, %v; want %q", name, b, err, want)
		}
	}
}

// A file changed since the save is never written over: the undo says which, and goes.
func TestEditUndoRefusedWhenChangedSince(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"meta.yml", "jd.md"} {
		t.Run(file, func(t *testing.T) {
			m := editStart(t, editMeta)
			out := m.edit("acme").set("title", "Staff Engineer", "jd", "New ad.").save()
			path := filepath.Join(m.folder("acme"), "jd.md")
			if file == "meta.yml" {
				m.patch("acme", map[string]string{"recruiter": "Hays"})
			} else {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				put(t, path, string(b)+"Mine.\n")
			}
			meta := m.meta("acme")
			jd, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			says(t, m.undo(out), "Acme · Not undone · "+file+" changed since you saved it.", `class="more-undo" hidden`)
			if now, _ := os.ReadFile(path); !bytes.Equal(now, jd) || m.meta("acme") != meta {
				t.Error("a refused undo wrote a file")
			}
		})
	}
}

func TestEditAdWithNoCompletenessRecordsNone(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	says(t, m.edit("acme").set("jd", "An ad.").save(), "Saved")
	b, err := os.ReadFile(filepath.Join(m.folder("acme"), "jd.md"))
	if err != nil || string(b) != "An ad.\n" {
		t.Errorf("jd.md is %q, %v", b, err)
	}
	m.wantMeta(m.opened)
}

func TestEditUnreadableShowsWhereAndNoForm(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	m.breakRecord("acme")
	out := m.get("/edit?app=SWE%2Facme")
	says(t, out, "jobs/SWE/acme")
	silent(t, out, "that Application is not in this Workspace")
	silent(t, out, "<form", "SECRET", `type="submit" class="button-primary"`)
}

func TestEditEscapesHostileText(t *testing.T) {
	t.Parallel()
	m := editStart(t, replaced(t, editMeta, "company: Acme", `company: "<script>alert(1)</script>"`,
		"name: \"Sam Lee\"", `name: "\"><img src=x onerror=alert(1)>"`))
	put(t, filepath.Join(m.folder("acme"), "jd.md"), "</textarea><script>alert(2)</script>\n")
	out := m.get("/edit?app=SWE%2Facme")
	silent(t, out, "<script", "<img", "</textarea><")
	// The text survives the round trip unchanged, so saving rewrites none of it.
	says(t, m.readForm(out).save(), "Nothing changed")
	m.wantMeta(m.opened)

	m.edit("acme").set("title", "a\"b\\c # d: e").save()
	if !strings.Contains(m.meta("acme"), `title: "a\"b\\c # d: e"`) {
		t.Errorf("the title is not quoted:\n%s", m.meta("acme"))
	}
}

func TestPeopleButtonsWriteNothing(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Typed title").person(1, "role", "Engineer")
	e = e.rows("up", "1")
	if got := e.form["person_name"]; !slices.Equal(got, []string{"Kim", "Sam Lee"}) || e.form.Get("title") != "Typed title" {
		t.Errorf("after Move up: %q, title %q", got, e.form.Get("title"))
	}
	says(t, e.page, "data-draft")
	m.wantMeta(m.opened)
	says(t, e.save(), "Saved")
	m.wantMeta(replaced(t, m.opened, `title: "Engineer"`, `title: "Typed title"`,
		samLine+"\n"+kimLine, `  - {name: "Kim", role: "Engineer", email: "jo@example.test", url: "https://example.test/kim"}`+"\n"+samLine))
}

func TestRecordOpensEdit(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "lead", company: "Acme", status: "Lead"},
		moveRecord{slug: "closed", company: "Globex", status: "Rejected"},
		moveRecord{slug: "gone", company: "Initech", status: "Dismissed"})
	for page, focus := range map[string]string{
		"/leads?app=SWE%2Flead":                  "focus=closes",
		"/pipeline?view=closed&app=SWE%2Fclosed": "focus=close_reason",
		"/leads?view=dismissed&app=SWE%2Fgone":   "",
	} {
		out := m.get(page)
		says(t, out, `id="edit-record"`, `id="edit-people"`)
		if focus == "" {
			silent(t, out, `id="edit-timing"`)
			continue
		}
		says(t, out, `id="edit-timing"`, focus)
	}
	out := m.get("/edit?app=SWE%2Fclosed&focus=close_reason")
	if !strings.Contains(between(t, out, `id="edit-close_reason"`, ">"), "autofocus") {
		t.Errorf("the close reason does not take focus:\n%s", out)
	}
}

func TestEditEchoesADate(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	says(t, m.get("/edit/when?closes=tomorrow"), "Sat 21 Nov 2026")
	says(t, m.get("/edit/when?next_step_at=2026-12-01+09%3A00"), "Tue 1 Dec 2026 09:00")
}

// A save waits for another writer of the Workspace, then reads meta.yml again: what that
// writer put there is asked about, and never written over.
func TestEditWaitsForTheWorkspaceLockAndThenReadsAgain(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Staff Engineer")
	disk := replaced(t, m.opened, `company: "Acme"`, `company: "Initech"`)

	other, err := store.OpenWorkspace(m.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	held, waiting, saved := make(chan struct{}), make(chan struct{}), make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- other.Exclusively(t.Context(), func(locked *store.Store) error {
			close(held)
			<-waiting
			return locked.Patch(m.folder("acme"), map[string]string{"company": "Initech"})
		})
	}()
	<-held
	// The save is posted while the other writer holds the lock, and waits for it.
	go func() { saved <- e.save() }()
	awaitWriter(t, m.store)
	close(waiting)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	says(t, <-saved, "Application changed since you opened this", "Initech")
	m.wantMeta(disk)
}

// Closing the window drops the page's connection. A save already sent is still made, though
// it was waiting for another writer when the page went.
func TestEditIsSavedAfterItsPageHasGone(t *testing.T) {
	t.Parallel()
	m := editStart(t, editMeta)
	e := m.edit("acme").set("title", "Staff Engineer")
	other := another(t, m.root)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- other.Exclusively(t.Context(), func(*store.Store) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	page, leave := context.WithCancel(t.Context())
	defer leave()
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		m.sendTo(http.MethodPost, m.base+e.action, func(r *http.Request) {
			*r = *r.WithContext(page)
			r.AddCookie(m.cookie)
			r.Header.Set("Origin", "http://"+m.host)
			r.Header.Set(tokenHeader, m.token)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Body = io.NopCloser(strings.NewReader(e.form.Encode()))
		})
	}()
	awaitWriter(t, m.store)
	leave()
	time.Sleep(100 * time.Millisecond) // long enough for a save that gives up to do so
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-saved
	m.wantMeta(replaced(t, m.opened, `title: "Engineer"`, `title: "Staff Engineer"`))
}
