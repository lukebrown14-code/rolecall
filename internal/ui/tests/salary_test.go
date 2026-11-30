package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withSalary is the fixture Workspace with lines added to one Lead's meta.yml.
func withSalary(t *testing.T, lines string) func(string) {
	t.Helper()
	return func(root string) {
		meta := filepath.Join(root, "jobs", "SWE", "lead-hourly", "meta.yml")
		b, err := os.ReadFile(meta)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(meta, append(b, lines...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The detail shows the salary the Owner asked for, with the words entered only when they
// say more than the figure.
func TestDetailShowsTheSalaryAskedFor(t *testing.T) {
	for _, tc := range []struct{ name, lines, want, absent string }{
		{"figure restated", "salary_expected: 160000\nsalary_basis: incl_super\nsalary_stated_as: \"$160,000\"\n",
			"YOU ASKED $160,000 incl. super", "said"},
		{"range only", "salary_basis: base\nsalary_stated_as: \"$150k - $160k\"\n",
			`YOU ASKED base · said "$150k - $160k"`, ""},
		{"figure and range", "salary_expected: \"155000\"\nsalary_stated_as: \"150k to 160k\"\n",
			`YOU ASKED $155,000 · said "150k to 160k"`, ""},
	} {
		d := newDriver(t, fixtureCopy(t, withSalary(t, tc.lines)), fixtureClock, 140, 50)
		d.Type("1")
		d.Type("/Bilby")
		d.Type("enter")
		d.Type("enter")
		view := squash(d.plain())
		if !strings.Contains(view, tc.want) || (tc.absent != "" && strings.Contains(view, tc.absent)) {
			t.Errorf("%s: want %q without %q:\n%s", tc.name, tc.want, tc.absent, d.plain())
		}
	}
}

// An Application with no salary recorded has no row for it.
func TestNoSalaryNoRow(t *testing.T) {
	d := newDriver(t, fixtureCopy(t, nil), fixtureClock, 140, 50)
	d.Type("1")
	d.Type("/Bilby")
	d.Type("enter")
	d.Type("enter")
	if strings.Contains(d.plain(), "YOU ASKED") {
		t.Errorf("salary row with nothing recorded:\n%s", d.plain())
	}
}
