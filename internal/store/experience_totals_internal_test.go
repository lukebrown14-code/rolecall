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
		{"all", "**Years:** 4", 25, 42, 12, 1, false},
		{"overlap", "**Years:** 1.5\n**Roles:** Studio | Shop", 18, 18, 12, 0, false},
		{"current", "**Years:** 1.5\n**Roles:** School", 7, 18, 0, 0, false},
		{"same year", "**Years:** 1\n**Roles:** Archive", 1, 12, 0, 0, false},
		{"missing", "**Years:** 1\n**Roles:** Library", 0, 0, 0, 1, false},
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

func TestExperienceReviewRegressions(t *testing.T) {
	now := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	const roles = "## Experience\n\n### Studio\n**Dates:** Sept 2015 – 2016-02\n**Work schedule:** Part time\n\n### Shop\n**Dates:** 2017-2018\n"
	for _, prose := range []string{"five-year programme", "150 year old firm", "5-7 years of experience"} {
		if got := ExperienceTotals(roles+"\n## Summary\n"+prose, now); len(got) != 1 || got[0].Stated != "" {
			t.Errorf("%q produced a claim: %+v", prose, got)
		}
	}
	for _, prose := range []string{"6+\nyears of experience", "**9+** years of experience", "9+ yrs of experience", "thirty years of experience", "Twenty-five years of experience"} {
		text := roles + "\n## Summary\n" + prose + "\n\n## Experience totals\n\n### Scoped\n**Years:** 6+\n**Roles:** Studio\n"
		if got := ExperienceTotals(text, now); len(got) != 2 || got[1].Stated != strings.Join(strings.Fields(strings.ReplaceAll(prose, "**", "")), " ") || !got[1].Warning || got[1].PartTimeMax != 6 || got[1].MaxMonths != 30 {
			t.Errorf("%q produced unexpected totals: %+v", prose, got)
		}
	}
	for _, text := range []string{
		"## Summary\n9 years of experience",
		roles + "\n## Experience totals\n### Claim\n**Years:** several",
		roles + "\n## Experience totals\n### Claim\n**Years:** 40\n**Roles:** Unknown",
	} {
		if got := ExperienceTotals(text, now); len(got) != 1 || got[0].Warning || got[0].Unchecked == "" {
			t.Errorf("expected one unchecked claim: %+v", got)
		}
	}
	text := roles + "\n## Experience totals\n### Design\n**Years:** 40\n**Roles:** Studio\n"
	kept := insertExperienceKeep(text, ExperienceTotals(text, now)[0].Key)
	renamed := strings.NewReplacer("Studio", "Workshop", "### Design", "### Design work").Replace(kept)
	if ExperienceTotals(carryExperienceKeeps(kept, renamed), now)[0].Warning {
		t.Fatal("a rename brought back the warning")
	}
}

func TestExperienceEntryWritesSchedule(t *testing.T) {
	kind, _ := ProfileEntryKindOf(ExperienceHeading)
	entries := ParseProfileEntries(kind, "")
	entries.Add(ProfileEntry{Name: "Studio", Schedule: "Part-time"})
	for _, schedule := range []string{"Part-time", "Part time", ""} {
		entries = ParseProfileEntries(kind, entries.Text())
		entry := entries.List[0]
		if entry.Schedule != schedule {
			t.Errorf("saved schedule = %q, want %q", entry.Schedule, schedule)
		}
		if schedule == "Part-time" {
			entry.Schedule = "Part time"
		} else {
			entry.Schedule = ""
		}
		entries.Set(0, entry)
	}
}

func TestExperienceKeepThroughSeparateEditsAndDateFormatting(t *testing.T) {
	now := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	const profile = "## Experience\n\n### Studio\n**Dates:** 2020-01 – 2020-12\n\n## Experience totals\n\n### Design\n**Years:** 9\n**Roles:** Studio\n"
	kept := insertExperienceKeep(profile, ExperienceTotals(profile, now)[0].Key)
	rename := carryExperienceKeeps(kept, strings.Replace(kept, "### Studio", "### Workshop", 1))
	fixed := carryExperienceKeeps(rename, strings.Replace(rename, "**Roles:** Studio", "**Roles:** Workshop", 1))
	if ExperienceTotals(fixed, now)[0].Warning {
		t.Error("renaming in two saves lost the acknowledgement")
	}
	formatted := carryExperienceKeeps(kept, strings.Replace(kept, "2020-01", "Jan 2020", 1))
	if ExperienceTotals(formatted, now)[0].Warning {
		t.Error("formatting an equivalent date lost the acknowledgement")
	}
}

func TestExperienceProseWithExplicitWording(t *testing.T) {
	for _, phrase := range []string{"9 years' experience", "9 years’ experience", "9+ years of professional experience"} {
		if got := ExperienceTotals("## Summary\n"+phrase, time.Now()); len(got) != 1 || got[0].Stated != phrase {
			t.Errorf("%q produced %+v", phrase, got)
		}
	}
}
