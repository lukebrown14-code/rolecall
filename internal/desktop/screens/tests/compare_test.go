package screens_test

import (
	"regexp"
	"strings"
	"testing"
)

// compared is the employers side by side, in order.
func compared(page string) (out []string) {
	for _, m := range regexp.MustCompile(`<th scope="col"[^>]*><a href="[^"]*">([^<]*)</a>`).FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	return out
}

func wantCompared(t *testing.T, page, want string) {
	t.Helper()
	if got := strings.Join(compared(page), ", "); got != want {
		t.Errorf("compared %s, want %s", got, want)
	}
}

func liveJobs(t *testing.T) *mover {
	m := moveStart(t,
		moveRecord{slug: "late", company: "Cedar", status: "Interviewing", lines: []string{"next_step: {at: 2026-12-10, what: Panel}", "pay_min: 90000", "pay_max: 100000", "pay_unit: year"}},
		moveRecord{slug: "offer", company: "Aster", status: "Offer", files: []string{"notes.md", "jd.md"}, lines: []string{"next_step: {at: 2026-12-05, what: Reply}", "pay_min: 120000", "pay_max: 130000", "pay_unit: year"}},
		moveRecord{slug: "soon", company: "Briar", status: "Interviewing", lines: []string{"next_step: {at: 2026-12-03, what: Call}", "pay_min: 110000", "pay_max: 140000", "pay_unit: year"}},
		moveRecord{slug: "day", company: "Dune", status: "Interviewing", lines: []string{"pay_min: 900", "pay_unit: day"}},
		moveRecord{slug: "gone", company: "Elm", status: "Rejected"},
	)
	put(t, m.folder("offer")+"/notes.md", "# Notes\n\n- They offered $125,000 on the phone.\n")
	put(t, m.folder("offer")+"/jd.md", "# Engineer\n\n## What we offer\n\n- Six weeks of <b>leave</b>\n\n## The role\n\n- Keep it running\n")
	return m
}

// The live jobs stand side by side in the order of their dates, with a line where the offer needs
// its reply.
func TestCompareDrawsTheReplyLine(t *testing.T) {
	t.Parallel()
	m := liveJobs(t)
	page := m.get("/compare")
	wantCompared(t, page, "Briar, Aster, Cedar, Dune")
	says(t, page, `colspan="2">Before Aster needs your reply`, `colspan="1" class="late-side">After your reply`, `colspan="1">No date`, `class="late-side"><a href`,
		"Showing 4 of 4", "Record your reply", "Six weeks of ", "Not on the yearly scale")
	silent(t, page, "<b>leave</b>", "Keep it running", "Elm")
	says(t, m.get("/interviews"), `href="`+m.base+`/compare"`)
	says(t, m.get("/interviews?app=SWE%2Foffer"), `href="`+m.base+`/compare"`)
}

// Pay found in a note can be recorded as the offer, and the others are then put beside it.
func TestCompareSetsPayBesideTheOffer(t *testing.T) {
	t.Parallel()
	m := liveJobs(t)
	page := m.get("/compare")
	says(t, page, "Record $125,000", "from your note")
	silent(t, page, "above the offer")
	m.postFrom("/compare", "/record/offer-pay", form("offer", "offer_pay", "125000"))
	page = m.get("/compare")
	says(t, page, `<span class="pay-figure">$125,000`, "The ad said $120k to $130k.", "Tops out $15k above the offer", "All below the offer")
	silent(t, page, "from your note")
}

func TestCompareShowsOnlyTheChosen(t *testing.T) {
	t.Parallel()
	m := liveJobs(t)
	page := m.get("/compare?chosen=1&show=SWE%2Fsoon&show=SWE%2Fgone&show=..%2F..%2Foutside")
	wantCompared(t, page, "Briar")
	says(t, page, "Showing 1 of 4")
	silent(t, page, "needs your reply")
	says(t, m.get("/compare?chosen=1"), "Nothing chosen", "Showing 0 of 4")
	none := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Interviewing"})
	silent(t, none.get("/interviews"), "/compare") // one is not a comparison
	says(t, moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Lead"}).get("/compare"), "Nothing live to compare")
}
