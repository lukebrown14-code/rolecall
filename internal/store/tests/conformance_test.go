package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// checkVector runs one shared vector as a subtest: problems are what it got wrong.
func checkVector(t *testing.T, name string, problems func() []string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		for _, p := range problems() {
			t.Error(p)
		}
	})
}

type conformance struct {
	Base  string
	Lines []struct {
		Line  string
		Valid bool
	}
	Enums      map[string][]string
	PayPerYear map[string]float64
	PayFX      map[string]float64
	Malformed  []struct {
		Name   string
		Text   string
		Valid  bool
		Line   int
		Reason string
	}
	Slugs []struct {
		Name, Company, Title, Date, Want string
	}
}

func readConformance(t *testing.T) conformance {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "conformance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c conformance
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// legacyLead writes a meta.yml under jobs/SWE/<name> of a Workspace folder that is not
// imported, and returns the folder. Doctor and the import still read this format, which
// the shared fixture describes, so these tests read it through the read-only Store.
func legacyLead(t *testing.T, root, name, meta string) string {
	t.Helper()
	folder := filepath.Join(root, "jobs", "SWE", name)
	mkdir(t, folder)
	writeText(t, filepath.Join(folder, "meta.yml"), meta)
	return folder
}

// The store gives every fixture line the verdict SCHEMA.md does.
func TestMetaLinesMatchTheSharedConformanceFixture(t *testing.T) {
	t.Parallel()
	c := readConformance(t)
	root := t.TempDir()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for i, l := range c.Lines {
		folder := legacyLead(t, root, fmt.Sprintf("conformance-%d", i), c.Base+l.Line+"\n")
		a, err := s.Rescan(folder)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Malformed == nil; got != l.Valid {
			t.Errorf("%q: valid = %v, want %v (%v)", l.Line, got, l.Valid, a.Malformed)
		}
	}
}

// Whole meta.yml texts are malformed, on the line and for the reason the fixture names, on
// both sides.
func TestMalformedTextsMatchTheSharedConformanceFixture(t *testing.T) {
	t.Parallel()
	c := readConformance(t)
	root := t.TempDir()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for i, m := range c.Malformed {
		checkVector(t, m.Name, func() []string {
			folder := legacyLead(t, root, fmt.Sprintf("malformed-%d", i), m.Text)
			a, err := s.Rescan(folder)
			if err != nil {
				return []string{err.Error()}
			}
			if got := a.Malformed == nil; got != m.Valid {
				return []string{fmt.Sprintf("valid = %v, want %v (%v)", got, m.Valid, a.Malformed)}
			}
			if m.Valid {
				return nil
			}
			var problems []string
			var pe *store.ParseError
			if !errors.As(a.Malformed, &pe) || pe.Line != m.Line {
				problems = append(problems, fmt.Sprintf("error %v, want line %d", a.Malformed, m.Line))
			}
			if !strings.Contains(a.Malformed.Error(), m.Reason) {
				problems = append(problems, fmt.Sprintf("error %v, want it to say %q", a.Malformed, m.Reason))
			}
			return problems
		})
	}
}

// Create names a folder by SCHEMA's slug rule.
func TestFolderSlugsMatchTheSharedConformanceFixture(t *testing.T) {
	t.Parallel()
	c := readConformance(t)
	for _, v := range c.Slugs {
		checkVector(t, v.Name, func() []string {
			s := fixtureProfileStore(t)
			day, err := time.Parse(time.DateOnly, v.Date)
			if err != nil {
				return []string{err.Error()}
			}
			folder, err := s.Create(store.CreateFields{Company: v.Company, Title: v.Title, Track: "SWE"}, day.Add(12*time.Hour))
			if err != nil {
				return []string{err.Error()}
			}
			if got := filepath.Base(folder); got != v.Want {
				return []string{fmt.Sprintf("folder %q, want %q", got, v.Want)}
			}
			return nil
		})
	}
}

func TestAdFactTablesMatchTheSharedConformanceFixture(t *testing.T) {
	t.Parallel()
	c := readConformance(t)
	enums := map[string][]string{
		"work_arrangement": store.WorkArrangements,
		"employment_type":  store.EmploymentTypes, "extension": store.ExtensionValues,
		"sponsorship": store.SponsorshipValues, "pay_unit": store.PayUnits,
		"jd_completeness": store.JDCompleteness, "added_by": store.AddedByValues,
		"listing": store.ListingValues, "salary_basis": store.SalaryBases,
	}
	if !reflect.DeepEqual(enums, c.Enums) {
		t.Errorf("enums = %v, want %v", enums, c.Enums)
	}
	one := 1.0
	for unit, want := range c.PayPerYear {
		if got := store.EstimatePay(store.AdFacts{PayMin: &one, PayUnit: unit}, nil); !got.OK || got.MinAUD != want {
			t.Errorf("one %s a year = %+v, want %v", unit, got, want)
		}
	}
	for _, unit := range store.PayUnits {
		if _, ok := c.PayPerYear[unit]; !ok {
			t.Errorf("pay unit %s missing from payPerYear", unit)
		}
	}
	if !reflect.DeepEqual(store.DefaultPayFX, c.PayFX) {
		t.Errorf("DefaultPayFX = %v, want %v", store.DefaultPayFX, c.PayFX)
	}
}
