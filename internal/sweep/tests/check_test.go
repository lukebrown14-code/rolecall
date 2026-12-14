package sweep_test

// The one-Source check: a Source is read through the Sweep's own guarded transport and nothing is written.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// A check never reaches this machine or a local network.
func TestCheckSourceRefusesLocalAddresses(t *testing.T) {
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"local","type":"browser","url":"http://127.0.0.1:9/"}]}`)
	check, err := sweep.CheckSource(t.Context(), s, "local")
	if err != nil {
		t.Fatal(err)
	}
	if check.OK || !strings.Contains(check.Note, "local network address") {
		t.Fatalf("check = %+v", check)
	}
}

// An api Source's boards are collected, and the count is every posting read.
func TestCheckSourceCountsAReadableAPI(t *testing.T) {
	serve(t, func(r *http.Request) (*http.Response, error) {
		return ok(r, `{"jobs":[{"title":"A"},{"title":"B"}]}`), nil
	})
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["one","two"]}]}`)
	check, err := sweep.CheckSource(t.Context(), s, "greenhouse")
	if err != nil {
		t.Fatal(err)
	}
	if !check.OK || check.Count != 4 || check.Access != "works" {
		t.Fatalf("check = %+v", check)
	}
}

// A name the registry does not hold is an error, not an empty check.
func TestCheckSourceNeedsAListedName(t *testing.T) {
	s, _ := openWorkspace(t, `{"tracks":["SWE"],"sources":[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["one"]}]}`)
	if _, err := sweep.CheckSource(t.Context(), s, "nope"); err == nil {
		t.Fatal("checking an unlisted Source was allowed")
	}
}
