package sweep

import "testing"

// The Sweep skips a role already captured by employer and title, unless a later posting is
// a different job URL on the same host (issue 628): those are distinct roles to offer.
func TestCapturedRolesMatchDistinguishesPostingsOnOneHost(t *testing.T) {
	captured := capturedSet{urls: map[string]bool{}, roles: map[string]map[string]bool{
		"acme|software engineer": {"jobs.acme.example": true},
	}}
	j := Candidate{Company: "Acme", Title: "Software Engineer", URL: "https://jobs.acme.example/careers/soft-eng-2"}
	if capturedRolesMatch(captured, j) {
		t.Error("a distinct posting on the same host was treated as already captured")
	}
	// The same role on a different host (an aggregator) is already captured.
	j.URL = "https://seek.example/job/9"
	if !capturedRolesMatch(captured, j) {
		t.Error("an aggregator copy of the saved role was not treated as captured")
	}
	// A candidate with no ad URL cannot be told apart, so it is already captured.
	j.URL = ""
	if !capturedRolesMatch(captured, j) {
		t.Error("a candidate with no ad URL was not treated as captured")
	}
	// A role saved with no ad URL can never be told apart, so it stays captured.
	captured.roles["acme|software engineer"][""] = true
	if !capturedRolesMatch(captured, Candidate{Company: "Acme", Title: "Software Engineer", URL: "https://jobs.acme.example/x"}) {
		t.Error("a role saved with no ad URL did not stay captured")
	}
	// A different employer and title is never captured.
	if capturedRolesMatch(captured, Candidate{Company: "Acme", Title: "Data Engineer", URL: "https://jobs.acme.example/careers/de-1"}) {
		t.Error("a different role was treated as captured")
	}
}
