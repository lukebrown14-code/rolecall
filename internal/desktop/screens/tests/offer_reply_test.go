package screens_test

import "testing"

// Answering an offer answers its reply date, so the dialog does not ask what to do with it. A
// call that is booked is still asked about.
func TestReplyingToAnOfferClearsItsReplyDate(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "fern", company: "Fern", status: "Offer", lines: []string{`next_step: {at: 2026-11-25, what: "Reply to the written offer"}`}},
		moveRecord{slug: "orbit", company: "Orbit", status: "Offer", lines: []string{`next_step: {at: 2026-11-25T10:00, what: "Call about the offer"}`}})
	form := m.get("/move?app=SWE%2Ffern&opened=reply&to=Accepted")
	says(t, form, `name="booked"`)
	silent(t, form, "Reschedule")
	says(t, m.move("fern", "Accepted", "booked", "2026-11-25 Reply to the written offer"), "Accepted")
	m.wantHistory("fern", "Lead", "Offer", "Accepted")
	silent(t, m.meta("fern"), "next_step")
	says(t, m.get("/move?app=SWE%2Forbit&opened=reply&to=Accepted"), "Reschedule")
}
