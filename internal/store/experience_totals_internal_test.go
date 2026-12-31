package store

import (
	"strings"
	"testing"
	"time"
)

func TestExperienceTotals(t *testing.T) {
	now := time.Date(2024, time.June, 1, 0, 0, 0, 0, time.UTC)
	const roles = "## Experience\n\n" +
		"### Studio\n**Dates:** 2020-01 – 2020-12\n\n" +
		"### Shop\n**Dates:** 2020-07 – 2021-06\n**Work schedule:** Part-time\n\n" +
		"### School\n**Dates:** 2023 – Present\n\n" +
		"### Archive\n**Dates:** 2021 – 2021\n\n" +
		"### Library\n**Dates:** 2022\n"
	for _, tc := range []struct {
		name, claim                         string
		minimum, maximum, partTime, missing int
		warning                             bool
	}{
		{"all", "**Years:** 4", 25, 42, 12, 1, true},
		{"overlap", "**Years:** 1.5\n**Roles:** Studio | Shop", 18, 18, 12, 0, false},
		{"current", "**Years:** 1.5\n**Roles:** School", 7, 18, 0, 0, false},
		{"same year", "**Years:** 1\n**Roles:** Archive", 1, 12, 0, 0, false},
		{"missing", "**Years:** 1\n**Roles:** Library", 0, 0, 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := roles + "\n## Experience totals\n\n### Career\n" + tc.claim + "\n"
			got := ExperienceTotals(text, now)[0]
			if got.MinMonths != tc.minimum || got.MaxMonths != tc.maximum ||
				got.PartTimeMax != tc.partTime || len(got.Undated) != tc.missing || got.Warning != tc.warning {
				t.Fatalf("unexpected total: %+v", got)
			}
		})
	}
}

func TestKeptExperienceTotal(t *testing.T) {
	const profile = "## Experience\n\n### Studio\n**Dates:** 2020-01 – Present\n\n## Summary\n\nDeveloper with five years of experience.\n"
	now := time.Date(2021, time.January, 1, 0, 0, 0, 0, time.UTC)
	first := ExperienceTotals(profile, now)[0]
	if !first.Warning {
		t.Fatal("expected a warning")
	}
	kept := insertExperienceKeep(profile, first.Key)
	if ExperienceTotals(kept, now.AddDate(0, 1, 0))[0].Warning {
		t.Fatal("a kept figure warned again as time passed")
	}
	for _, change := range []string{
		strings.Replace(kept, "2020-01", "2020-02", 1),
		strings.Replace(kept, "five years", "six years", 1),
	} {
		if !ExperienceTotals(change, now)[0].Warning {
			t.Fatal("expected the warning to return after an edit")
		}
	}
}
