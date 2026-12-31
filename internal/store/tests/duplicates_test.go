package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func folders(apps []store.Application) []string {
	var out []string
	for _, a := range apps {
		out = append(out, filepath.Base(a.Folder))
	}
	return out
}

// Issue 628: two jobs with the same employer and title on different ad URLs of one host,
// with different ad text, are distinct postings, not one ad.
func TestLikelyDuplicatesDistinguishesPostingsOnOneHost(t *testing.T) {
	s := fixtureProfileStore(t)
	writeLead(t, s, "eng-one", "schema: 1\ntitle: Software Engineer\ncompany: Acme\ntrack: SWE\n"+
		"url: https://jobs.acme.example/careers/soft-eng-1\nstatus_log: []\n")
	// Requirement 1: same employer and title, a different URL on the same host and a
	// different ad text, is not a duplicate.
	got, err := s.LikelyDuplicates("Acme", "", "Software Engineer",
		strings.Repeat("Build the checkout pipeline. ", 30), "https://jobs.acme.example/careers/soft-eng-2")
	if err != nil || len(got) != 0 {
		t.Errorf("distinct postings on one host matched %v (%v), want none", folders(got), err)
	}
	// A job id only in the query string is a different posting too.
	if got, _ = s.LikelyDuplicates("Acme", "", "Software Engineer",
		strings.Repeat("Build the checkout pipeline. ", 30), "https://jobs.acme.example/view?id=99"); len(got) != 0 {
		t.Errorf("a different query-string job id matched %v", folders(got))
	}
}

func TestLikelyDuplicatesStillMatchesTheSameAdURL(t *testing.T) {
	s := fixtureProfileStore(t)
	writeLead(t, s, "eng-one", "schema: 1\ntitle: Software Engineer\ncompany: Acme\ntrack: SWE\n"+
		"url: https://jobs.acme.example/careers/soft-eng-1\nstatus_log: []\n")
	// Requirement 2: the same ad URL, tracking parameters and all, is still refused.
	got, err := s.LikelyDuplicates("Other Co", "", "Different Title", "",
		"http://www.jobs.acme.example/careers/soft-eng-1/?utm_source=x")
	if err != nil || len(got) != 1 {
		t.Errorf("the same ad URL matched %v (%v), want 1", folders(got), err)
	}
}

func TestLikelyDuplicatesStillMatchesTheSameAdText(t *testing.T) {
	s := fixtureProfileStore(t)
	text := strings.Repeat("Run our data platform end to end. ", 20)
	writeLead(t, s, "eng-one", "schema: 1\ntitle: Software Engineer\ncompany: Acme\ntrack: SWE\n"+
		"url: https://jobs.acme.example/careers/soft-eng-1\nstatus_log: []\n")
	if err := os.WriteFile(filepath.Join(s.Root(), "jobs", "SWE", "eng-one", "jd.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	// Requirement 3: the same ad text, even on a different host under another employer and
	// title, is still refused.
	got, err := s.LikelyDuplicates("Elsewhere", "", "Something else", strings.ToUpper(text),
		"https://boards.example.test/9")
	if err != nil || len(got) != 1 {
		t.Errorf("the same ad text matched %v (%v), want 1", folders(got), err)
	}
}

// Requirement 4: the same role on an aggregator and on the employer's own site, hosts that
// differ, is still one ad.
func TestLikelyDuplicatesStillMatchesAcrossHosts(t *testing.T) {
	s := fixtureProfileStore(t)
	writeLead(t, s, "eng-one", "schema: 1\ntitle: Software Engineer\ncompany: Acme\ntrack: SWE\n"+
		"url: https://jobs.acme.example/careers/soft-eng-1\nstatus_log: []\n")
	got, err := s.LikelyDuplicates("Acme", "", "Software Engineer",
		strings.Repeat("The aggregator copy of the same role. ", 20), "https://seek.example/job/9")
	if err != nil || len(got) != 1 {
		t.Errorf("an aggregator and employer copy of one role matched %v (%v), want 1", folders(got), err)
	}
}

// Requirement 5: with no ad URL on either side there is no way to tell two postings apart,
// so the same employer and title is still a duplicate.
func TestLikelyDuplicatesNeedsAURLToRelax(t *testing.T) {
	s := fixtureProfileStore(t)
	writeLead(t, s, "no-url", "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\nstatus_log: []\n")
	// The saved ad has no URL, and the wanted ad has none either.
	if got, _ := s.LikelyDuplicates("Acme", "", "Engineer", "", ""); len(got) != 1 {
		t.Errorf("no URL on either side matched %d, want 1", len(got))
	}
	// The saved ad has no URL, even when the wanted ad names one.
	if got, _ := s.LikelyDuplicates("Acme", "", "Engineer", "", "https://acme.example/careers/x"); len(got) != 1 {
		t.Errorf("a saved ad with no URL relaxed the rule: %d matches", len(got))
	}
}
