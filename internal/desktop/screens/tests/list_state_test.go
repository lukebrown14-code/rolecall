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
	at := html.UnescapeString(between(t, page, `<div id="row-list" data-url="`, `"`))
	u := parse(t, at)
	got := u.Query()
	if got.Has("track") || got.Has("sort") || got.Has("view") || len(got.Get("q")) != 200 {
		t.Errorf("the page's address is %v", got)
	}

	// An address that names an Application is that Application's page, and no list.
	rows, _ := listed(t, s.get("/leads", ""))
	picked := s.get("/leads?app="+url.QueryEscape(rows[1]), "")
	if strings.Contains(picked, `id="row-list"`) || !strings.Contains(picked, `data-rolecall-app="`+rows[1]+`"`) {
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
	spine := html.UnescapeString(between(t, s.get("/drafts", ""), `<header class="spine">`, `</header>`))
	for _, want := range []string{"q=fern", "sort=company", "view=closed"} {
		if !strings.Contains(spine, want) {
			t.Errorf("the spine lost %s", want)
		}
	}
	submitted := address(t, spine, "href", "/submitted")
	if got := parse(t, submitted).Query().Get("view"); got != "rejected" {
		t.Errorf("the Submitted link has view %q, want rejected", got)
	}
	if !strings.Contains(spine, `href="`+s.base+`/today"`) {
		t.Error("the Today link keeps a filter")
	}
}
