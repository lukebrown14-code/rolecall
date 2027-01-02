package screens_test

import (
	"html"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
)

// formBehind opens the dialog a button of a record asks for. It is the dialog, the address it
// saves to, and the values it was drawn with.
func (m *mover) formBehind(at, button string) (dialog, target string, values url.Values) {
	m.t.Helper()
	found := regexp.MustCompile(`id="` + regexp.QuoteMeta(button) + `"[^>]* hx-get="([^"]*)"`).FindStringSubmatch(m.get(at))
	if found == nil {
		m.t.Fatalf("%s has no %s", at, button)
	}
	dialog = m.get(strings.TrimPrefix(html.UnescapeString(found[1]), m.base))
	return dialog, strings.TrimPrefix(address(m.t, dialog, "hx-post", "/"), m.base), hiddenValues(dialog)
}

// filled is values with set, a name and its value in turn, added.
func filled(values url.Values, set ...string) url.Values {
	for i := 0; i < len(set); i += 2 {
		values.Set(set[i], set[i+1])
	}
	return values
}

// A Status recorded by mistake is put back: the history keeps both, and the Undo takes the
// correction back too.
func TestPutBackAStatusRecordedByMistake(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "acme", company: "Acme", status: "Applied"}, moveRecord{slug: "new", company: "Globex", status: "Lead"})
	const at = "/applications?app=SWE%2Facme"
	says(t, m.get("/move?app=SWE%2Facme"), "Recorded Applied by mistake?", "Put it back to Lead")
	silent(t, m.get("/move?app=SWE%2Fnew"), "by mistake?")

	page := m.postFrom(at, "/move/correct", m.shown("acme"))
	says(t, page, "Now Lead", "Applied was recorded by mistake")
	m.wantHistory("acme", "Lead", "Applied", "Lead")
	silent(t, m.get("/waiting"), `id="row-SWE/acme"`)
	says(t, m.get("/leads"), `id="row-SWE/acme"`)
	m.undo(page)
	says(t, m.get(at), "Now Applied")
}

// What the Owner says beside a move is saved with it, and taken back with it.
func TestAMoveSavesWhatWasSaidBesideIt(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "talk", company: "Acme", status: "Applied"},
		moveRecord{slug: "offer", company: "Globex", status: "Interviewing"})
	dialog, target, values := m.formBehind("/applications?app=SWE%2Ftalk", "talk-record")
	says(t, dialog, "Move to Interviewing")
	refused := m.postFrom("/applications?app=SWE%2Ftalk", target, filled(values, "to", "Interviewing", "place", "Level 3"))
	says(t, refused, "Say which day.", `value="Level 3"`)
	m.wantHistory("talk", "Lead", "Applied")
	page := m.postFrom("/applications?app=SWE%2Ftalk", target, filled(values, "day", "2026-12-03", "time", "10:30", "title", "Call with Sam"))
	says(t, page, "Call with Sam", "Level 3")
	says(t, m.meta("talk"), `next_step: {at: 2026-12-03T10:30, what: "Call with Sam"}`)
	m.undo(page)
	m.wantHistory("talk", "Lead", "Applied", "Interviewing", "Applied")
	silent(t, m.meta("talk"), "next_step")
	silent(t, recordSection(m.get("/applications?app=SWE%2Ftalk"), "dates"), "Call with Sam")

	offer := m.move("offer", "Offer", "offer_pay", "152,000", "reply_day", "2026-12-04")
	says(t, offer, "Moved to Offer")
	record := m.get("/applications?app=SWE%2Foffer")
	says(t, record, "$152,000", "4 Dec")
	m.undo(offer)
	silent(t, m.meta("offer"), "offer_pay", "next_step")

	closed := m.move("offer", "Withdrawn", "note", "The commute was too long.")
	says(t, recordSection(m.get("/applications?app=SWE%2Foffer"), "notes"), "The commute was too long.")
	m.undo(closed)
	silent(t, recordSection(m.get("/applications?app=SWE%2Foffer"), "notes"), "The commute was too long.")
}

// recordSection is a part of a record that may not be drawn.
func recordSection(page, id string) string {
	_, after, _ := strings.Cut(page, `<section class="block" id="`+id+`"`)
	part, _, _ := strings.Cut(after, "</section>")
	return part
}

// The small changes of a record are each saved, said and undone.
func TestSmallChangesOnARecord(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "fern", company: "Fern", status: "Applied"},
		moveRecord{slug: "offer", company: "Globex", status: "Offer"})
	const fern = "/applications?app=SWE%2Ffern"

	page := m.postFrom(fern, "/record/fit?app=SWE%2Ffern", url.Values{"fit": {"Strong"}})
	says(t, page, "Fit set to High.")
	says(t, m.meta("fern"), `fit: "Strong"`)
	m.undo(page)
	silent(t, m.meta("fern"), `fit: "Strong"`)
	says(t, m.postFrom(fern, "/record/fit?app=SWE%2Ffern", url.Values{"fit": {"Superb"}}), "Not saved. Choose a Fit.")

	// People.
	_, target, values := m.formBehind(fern, "add-person")
	says(t, m.postFrom(fern, target, filled(values, "email", "sam@example.test")), "Add their name.", `value="sam@example.test"`)
	says(t, m.postFrom(fern, target, filled(values, "name", "Sam Lake", "email", "nowhere")), "does not look like an email address")
	says(t, m.postFrom(fern, target, filled(values, "email", "sam@example.test")), "Added Sam Lake at Fern.", `href="mailto:sam@example.test"`)
	says(t, m.postFrom(fern, target, values), "The people changed since you opened this.")
	_, target, values = m.formBehind(fern, "edit-person-0")
	page = m.postFrom(fern, target, filled(values, "remove", "1"))
	says(t, page, "Removed Sam Lake at Fern.", "No one recorded.")
	m.undo(page)
	says(t, m.get(fern), "Sam Lake")

	// A reminder in place of a follow-up, and the day an offer needs its answer.
	_, target, values = m.formBehind(fern, "date-follow-SWE/fern")
	says(t, m.postFrom(fern, target, filled(values, "day", "")), `id="when-day-error"`)
	says(t, m.postFrom(fern, target, filled(values, "day", "2026-12-09")), "You will be reminded about Fern on")
	says(t, m.meta("fern"), `next_step: {at: 2026-12-09, what: "Follow up"}`)
	says(t, m.postFrom(fern, target, filled(values, "day", "2026-12-10")), "The date changed since you opened this.")

	const offer = "/applications?app=SWE%2Foffer"
	_, target, values = m.formBehind(offer, "do-record")
	says(t, m.postFrom(offer, target, filled(values, "day", "2026-12-11")), "Globex needs your reply by", "reply due")
	says(t, m.meta("offer"), `next_step: {at: 2026-12-11, what: "Reply to the offer"}`)

	// A figure in the Owner's own note is offered as the pay, never taken as it.
	says(t, m.postFrom(offer, "/record/note?app=SWE%2Foffer", url.Values{"was": {""}, "note": {"They offered $148,000 plus super."}}), "$148,000 in your note.")
	silent(t, m.meta("offer"), "offer_pay")
	page = m.get(offer)
	says(t, page, `id="use-offer"`, "Record $148,000 as the offer")
	says(t, m.postFrom(offer, "/record/offer-pay", form("offer", "offer_pay", "148000")), "Recorded what Globex offered.", "<strong>$148,000")
	says(t, m.meta("offer"), `offer_pay: "148000"`)
	says(t, m.postFrom(offer, "/record/offer-pay", form("offer", "offer_pay", "lots")), "Enter the pay as a number.")
}

// The day it was sent is the Owner's to give: it dates the history and the follow-up, and an Undo
// leaves no trace of it in any count.
func TestRecordAsAppliedOnAnEarlierDay(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "late", company: "Acme", status: "Draft"})
	says(t, m.get("/move?app=SWE%2Flate&to=Applied"), `name="sent_on"`, "Leave it empty if you sent it today.")

	says(t, m.move("late", "Applied", "force", "1", "sent_on", "2031-01-01"), "That day has not come yet.", `id="move-sent-on-error"`, `value="2031-01-01"`)
	says(t, m.move("late", "Applied", "force", "1", "sent_on", "soonish"), "Not a date. Try friday, 18 dec or 18/12/2026.")
	m.wantHistory("late", "Lead", "Draft")

	// A day with no year, or a weekday, is the last one there was, and reads back before it is saved.
	for typed, want := range map[string]string{"28 sep": "→ Mon 28 Sep 2026", "24 dec": "→ Wed 24 Dec 2025", "mon": "→ Mon 16 Nov 2026", "2031-01-01": "→ Wed 1 Jan 2031", "soonish": ""} {
		if got := m.get("/record/day?of=sent_on&past=1&sent_on=" + url.QueryEscape(typed)); got != want {
			t.Errorf("sent on %q reads as %q, want %q", typed, got, want)
		}
	}

	// Sent before it was saved here, on 1 October.
	page := m.move("late", "Applied", "force", "1", "sent_on", "2026-09-28")
	says(t, page, "Moved to Applied", "sent Mon 28 Sep")
	says(t, m.meta("late"), "{status: Applied, at: 2026-09-28}")
	says(t, m.get("/applications?app=SWE%2Flate"), "28 Sep")

	m.undo(page)
	m.wantHistory("late", "Lead", "Draft", "Applied", "Draft")
	says(t, m.meta("late"), "corrects: Applied")
	app, err := m.other().Rescan(filepath.Join(m.root, "jobs", "SWE", "late"))
	if err != nil {
		t.Fatal(err)
	}
	if on := schedule.AppliedDate(*app); on != nil {
		t.Errorf("after Undo it still counts as applied on %s", on.At)
	}

	// No day, or today, is the time of the move, as before.
	m.move("late", "Applied", "force", "1")
	silent(t, m.meta("late"), "{status: Applied, at: 2026-11-20}")
	m.wantHistory("late", "Lead", "Draft", "Applied", "Draft", "Applied")

	// The first day stands, so it is not asked for again.
	m.move("late", "Interviewing")
	silent(t, m.get("/move?app=SWE%2Flate&to=Applied"), `name="sent_on"`)
}
