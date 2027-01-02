package screens_test

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The line at the top of the Add dialog says a role the way people do.
func TestAddReadsTheRoleFromOneLine(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	cases := []struct {
		line string
		want []string
	}{
		{"Backend Engineer at Curlew Bay, closes fri", []string{`data-read-title="Backend Engineer"`, `data-read-company="Curlew Bay"`, `data-read-closes="fri"`, "Read as the Backend Engineer role at Curlew Bay."}},
		{"Curlew Bay, Backend Engineer, 2026-12-15", []string{`data-read-title="Backend Engineer"`, `data-read-company="Curlew Bay"`, `data-read-closes="2026-12-15"`}},
		{"https://example.test/jobs/7", []string{`data-read-title=""`, `data-read-company=""`, "data-read-link", "A link. Fetch the ad"}},
		{"Backend Engineer at Curlew Bay https://example.test/jobs/7", []string{`data-read-title="Backend Engineer"`, `data-read-company="Curlew Bay"`, "data-read-link"}},
		{"Curlew Bay", []string{`data-read-title=""`, `data-read-company="Curlew Bay"`, "Now the title"}},
		{"", []string{`data-read-title=""`, "Company and title are enough."}},
	}
	for _, tc := range cases {
		res := r.send(http.MethodGet, "/leads/add/line?line="+url.QueryEscape(tc.line), func(q *http.Request) {
			q.AddCookie(cookie)
			q.Header.Set("HX-Request", "true")
		})
		got := html.UnescapeString(body(t, res))
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%q reads as %q, want %q", tc.line, got, want)
			}
		}
	}
}

// The line alone is enough, and it never changes what a box already says.
func TestAddSavesTheLineAndKeepsTheBoxes(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"nonce": {nonce}, "track": {"SWE"}, "title": {""}, "company": {"Curlew Bay Limited"}, "closes": {""},
		"line": {"Backend Engineer at Curlew Bay, closes 2026-12-15 https://example.test/jobs/7"}}
	body(t, addPost(r, cookie, token, "/leads/add", form))
	meta := addMetaOf(t, root)
	for _, want := range []string{`title: "Backend Engineer"`, `company: "Curlew Bay Limited"`, "2026-12-15", "https://example.test/jobs/7"} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
}

// A refusal gives the line back as typed, and a link that is not one is refused beside it.
func TestAddKeepsTheLineWhenItIsRefused(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"nonce": {nonce}, "track": {"SWE"}, "line": {"Curlew Bay, closes soonish"}}
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	if !strings.Contains(inputTag(page, "add-line"), `value="Curlew Bay, closes soonish"`) || !strings.Contains(page, "data-draft") {
		t.Errorf("the typed line was lost: %s", inputTag(page, "add-line"))
	}
	if got := fieldError(page, "title"); got != "Title is required" {
		t.Errorf("Title error = %q", got)
	}
	if got := fieldError(page, "closes"); !strings.HasPrefix(got, "Not a date. Try one of these: ") {
		t.Errorf("Closes error = %q", got)
	}
	if apps := createdApps(t, root); len(apps) != 0 {
		t.Errorf("a refused line created %d Applications", len(apps))
	}
}
