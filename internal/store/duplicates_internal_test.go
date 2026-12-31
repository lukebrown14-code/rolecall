package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Every Likely-duplicate vector of the shared fixture gives sameAd the reasons SCHEMA.md
// does. A wanted ad against a saved one: an empty want means they are distinct postings.
func TestDuplicateVectorsMatchTheSharedConformanceFixture(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "conformance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Duplicates []struct {
			Name   string
			Wanted struct{ Company, Recruiter, Title, URL, JD string }
			Theirs struct{ Company, Recruiter, Title, URL, JD string }
			Want   []string
		}
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Duplicates) == 0 {
		t.Fatal("no duplicate vectors")
	}
	for _, v := range c.Duplicates {
		wanted := adKeyOf(v.Wanted.Company, v.Wanted.Recruiter, v.Wanted.Title, v.Wanted.JD, v.Wanted.URL)
		theirs := adKeyOf(v.Theirs.Company, v.Theirs.Recruiter, v.Theirs.Title, v.Theirs.JD, v.Theirs.URL)
		if got := sameAd(wanted, theirs); !slices.Equal(got, v.Want) {
			t.Errorf("%s: sameAd = %q, want %q", v.Name, got, v.Want)
		}
	}
}
