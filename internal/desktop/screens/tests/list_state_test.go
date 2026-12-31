package screens_test

import (
	"html"
	"net/url"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestTheAddressKeepsOnlyWhatTheScreenOffers(t *testing.T) {
	t.Parallel()
	s := startLists(t, testenv.ImportedFixture(t, fixture))
	page := s.get("/leads?track=t%3ANothing&sort=sideways&view=elsewhere&q="+strings.Repeat("é", 300), "")
	at := html.UnescapeString(between(t, page, `class="record-page" data-url="`, `"`))
	u := parse(t, at)
	got := u.Query()
	if got.Has("track") || got.Has("sort") || got.Has("view") || len(got.Get("q")) != 200 {
		t.Errorf("the page's address is %v", got)
	}

	// A chosen Application is in the address; one the screen picked is marked, so that a
	// narrow window shows the list.
	first := s.get("/leads", "")
	rows, _ := listed(t, first)
	if !strings.Contains(first, `data-pane="list"`) || !strings.Contains(first, "list=1") {
		t.Error("a page with no choice does not show the list")
	}
	picked := s.get("/leads?app="+url.QueryEscape(rows[1]), "")
	if !strings.Contains(picked, `data-pane="record"`) || !strings.Contains(picked, `data-rolecall-app="`+rows[1]+`"`) {
		t.Errorf("%s is not the record", rows[1])
	}
}

// Each list comes back as it was left; Today starts fresh.
func TestListsKeepTheirFiltersBetweenScreens(t *testing.T) {
	t.Parallel()
	s := startLists(t, testenv.ImportedFixture(t, fixture))
	s.get("/leads?q=fern&sort=company", "")
	s.get("/pipeline?view=closed", "")
	s.get("/submitted?view=rejected", "")
	s.get("/today?q=fern", "")
	masthead := html.UnescapeString(between(t, s.get("/drafts", ""), `<header class="masthead">`, `</header>`))
	for _, want := range []string{"q=fern", "sort=company", "view=closed"} {
		if !strings.Contains(masthead, want) {
			t.Errorf("the masthead lost %s", want)
		}
	}
	submitted := address(t, masthead, "href", "/submitted")
	if got := parse(t, submitted).Query().Get("view"); got != "rejected" {
		t.Errorf("the Submitted link has view %q, want rejected", got)
	}
	if !strings.Contains(masthead, `href="`+s.base+`/today"`) {
		t.Error("the Today link keeps a filter")
	}
}
