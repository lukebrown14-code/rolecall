package screens_test

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// openRows is the Leads whose summary the page shows.
func openRows(page string) (out []string) {
	for _, m := range regexp.MustCompile(`id="about-row-([^"]*)"`).FindAllStringSubmatch(page, -1) {
		out = append(out, strings.TrimPrefix(m[1], "SWE/"))
	}
	return out
}

func wantOpen(t *testing.T, page string, want ...string) {
	t.Helper()
	if got := openRows(page); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("open: %v, want %v", got, want)
	}
}

// A Lead opens under its own row with enough to decide on, and one at a time.
func TestALeadOpensInItsRow(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", status: "Lead", files: []string{"jd.md"}, lines: []string{"closes: 2026-12-01", "location: Brisbane", "fit: Strong"}},
		moveRecord{slug: "b", company: "Briar", status: "Lead", lines: []string{"closes: 2026-12-02"}},
	)
	put(t, m.folder("a")+"/jd.md", "# Engineer\n\nLook after the <b>fictional</b> ferry bookings.\n\n- Keep it running\n- Write it down\n- Share the roster\n- Never listed here\n")
	closed := m.get("/leads")
	wantOpen(t, closed)
	page := m.get("/leads?open=SWE%2Fa")
	wantOpen(t, page, "a")
	about := between(t, page, `id="about-row-SWE/a"`, "</tr>")
	says(t, about, "Look after the &lt;b&gt;fictional&lt;/b&gt; ferry bookings.", "<li>Keep it running</li>", "<li>Share the roster</li>", "Brisbane", "Not stated", "Read the whole ad")
	silent(t, about, "Never listed here")
	says(t, page, `id="name-row-SWE/a" aria-expanded="true" aria-controls="about-row-SWE/a"`, `id="name-row-SWE/b" aria-expanded="false"`)
	page = m.get("/leads?open=SWE%2Fb")
	wantOpen(t, page, "b")
	says(t, between(t, page, `id="about-row-SWE/b"`, "</tr>"), "No text from the ad is saved.", "Not assessed yet.", "Open its page")
	wantOpen(t, m.get("/leads?open=SWE%2F..%2F..%2Fprofile"))
}

// A decision goes on to the next Lead, and from the last back to the one before it.
func TestADecisionOpensTheNextLead(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", status: "Lead", lines: []string{"closes: 2026-12-01"}},
		moveRecord{slug: "b", company: "Briar", status: "Lead", lines: []string{"closes: 2026-12-02"}},
		moveRecord{slug: "c", company: "Cedar", status: "Lead", lines: []string{"closes: 2026-12-03"}},
	)
	page := m.dismiss("/leads?open=SWE%2Fa", "a")
	wantRows(t, page, "b", "c")
	wantOpen(t, page, "b")
	page = m.dismiss("/leads?open=SWE%2Fc", "c")
	wantRows(t, page, "b")
	wantOpen(t, page, "b")
	// Decided with none open, none opens.
	m.undo(page)
	wantOpen(t, m.dismiss("/leads", "b"))
}

// Several are decided at once from the foot, and brought back from Dismissed the same way.
func TestSeveralLeadsAreDecidedAndRestored(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Lead"}, moveRecord{slug: "b", company: "Briar", status: "Lead"})
	send := func(on, to string, slugs ...string) string {
		values := url.Values{"to": {to}}
		for _, slug := range slugs {
			values.Add("pick", "SWE/"+slug)
		}
		return m.postFrom(on, "/bulk/move", values)
	}
	says(t, send("/leads", "Dismissed", "a", "b"), "Dismissed 2 Leads", "No Leads to decide")
	says(t, m.get("/leads?view=dismissed"), `id="bulk-restore"`)
	says(t, send("/leads?view=dismissed", "Lead", "a", "b"), "Restored 2 Leads", "Nothing dismissed")
	says(t, send("/leads", "Shortlisted", "a"), "Shortlisted 1 Lead")
	m.wantHistory("a", "Lead", "Dismissed", "Lead", "Shortlisted")
}

// Leads with low Fit or Interest are a click away to clear out. With the last gone, the filter goes.
func TestLowFitLeadsAreOffered(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", status: "Lead", lines: []string{"fit: Strong"}},
		moveRecord{slug: "b", company: "Briar", status: "Lead", lines: []string{"fit: Poor"}},
	)
	says(t, m.get("/leads"), `id="show-weak"`)
	weak := m.get("/leads?fit=weak")
	wantRows(t, weak, "b")
	page := m.dismiss("/leads?fit=weak", "b")
	wantRows(t, page, "a")
	silent(t, page, "No matches")
}

// The sidebar counts the Leads to decide, as the list does.
func TestTheSidebarCountsLeads(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", status: "Lead"},
		moveRecord{slug: "b", company: "Briar", status: "Lead"},
		moveRecord{slug: "c", company: "Cedar", status: "Applied"},
	)
	says(t, m.get("/today"), `>2<span class="visually-hidden"> to decide</span>`)
	m.move("a", "Dismissed")
	says(t, m.get("/leads/count"), `>1<span class="visually-hidden"> to decide</span>`)
}

// Search ranks a name above a mention, says where a mention is, and pages a long answer.
func TestSearchRanksAndPages(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "kelp", company: "Kelp Ferries", status: "Rejected"},
		moveRecord{slug: "other", company: "Aster", status: "Applied", files: []string{"notes.md"}},
	)
	put(t, m.folder("other")+"/notes.md", "They used to work at Kelp.\n")
	blank := m.get("/search")
	says(t, blank, "Looks through every application")
	silent(t, blank, `class="results"`)
	page := m.get("/search?q=kelp")
	says(t, page, "2 matches", "By name", "Mentioned in notes, interviews and ads", "work at <mark>Kelp</mark>")
	if strings.Index(page, `id="found-SWE/kelp"`) > strings.Index(page, `id="found-SWE/other"`) {
		t.Error("a mention comes before the name")
	}
	says(t, m.get("/search?q=backup"), "In Rolecall", "/settings?page=")
	part := m.as("/search?q=kelp", "row-list")
	says(t, part, `id="row-list"`, `hx-swap-oob="innerHTML:#list-count"`)
	silent(t, part, "<html")

	var many []moveRecord
	for n := range 23 {
		many = append(many, moveRecord{slug: "r" + strconv.Itoa(n), company: "Kelp " + strconv.Itoa(n), status: "Lead"})
	}
	long := moveStart(t, many...)
	for page, want := range map[string]int{"/search?q=kelp": 20, "/search?q=kelp&page=2": 3, "/search?q=kelp&page=9": 3} {
		if got := strings.Count(long.get(page), `<a id="found-`); got != want {
			t.Errorf("%s shows %d, want %d", page, got, want)
		}
	}
}

// An address that opened a record on Search goes to the record, which leads back to Search.
func TestAnOldSearchAddressOpensTheRecord(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Applied"})
	s := signed{m.run, m.cookie}
	res, _ := s.fetch(m.base + "/search?app=SWE%2Fa")
	to := res.Header.Get("Location")
	if res.StatusCode != 303 || !strings.Contains(to, "app=SWE%2Fa") || !strings.Contains(to, "from=search") {
		t.Fatalf("status %d to %q", res.StatusCode, to)
	}
	_, page := s.fetch(to)
	says(t, pane(t, page), `id="record-back"`, "Search")
}
