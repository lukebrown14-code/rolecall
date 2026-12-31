package sweep_test

// The one-Source check: a Source is read through the Sweep's own guarded transport and nothing is written.

import (
	"net/http"
	"strings"
	"testing"
)

// A check never reaches this machine or a local network.
func TestCheckSourceRefusesLocalAddresses(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"local","type":"browser","url":"http://127.0.0.1:9/"}]}`)
	check, err := guarded.CheckSource(t.Context(), s, "local")
	if err != nil {
		t.Fatal(err)
	}
	if check.OK || !strings.Contains(check.Note, "local network address") {
		t.Fatalf("check = %+v", check)
	}
}

// An api Source's boards are collected, and the count is every posting read.
func TestCheckSourceCountsAReadableAPI(t *testing.T) {
	t.Parallel()
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, `{"jobs":[{"title":"A"},{"title":"B"}]}`), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["one","two"]}]}`)
	check, err := web.CheckSource(t.Context(), s, "greenhouse")
	if err != nil {
		t.Fatal(err)
	}
	if !check.OK || check.Count != 4 || check.Access != "works" {
		t.Fatalf("check = %+v", check)
	}
}

// A browser Source's page just over the ad guard still checks as working: the check only
// proves access, so a page read up to the 2 MB cap is enough, not an error.
func TestCheckSourceWorksForABrowserPageOverTheAdLimit(t *testing.T) {
	t.Parallel()
	body := "<html>" + strings.Repeat("x", 3_000_000) + "</html>"
	web := serve(func(r *http.Request) (*http.Response, error) {
		return ok(r, body), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"b","type":"browser","url":"https://careers.example.test/"}]}`)
	check, err := web.CheckSource(t.Context(), s, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !check.OK || check.Access != "works" {
		t.Fatalf("check = %+v, want it to work", check)
	}
}

// A name the registry does not hold is an error, not an empty check.
func TestCheckSourceNeedsAListedName(t *testing.T) {
	t.Parallel()
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["one"]}]}`)
	if _, err := guarded.CheckSource(t.Context(), s, "nope"); err == nil {
		t.Fatal("checking an unlisted Source was allowed")
	}
}
