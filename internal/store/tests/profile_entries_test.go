package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func entriesOf(t *testing.T, heading, text string) *store.ProfileEntries {
	t.Helper()
	kind, ok := store.ProfileEntryKindOf(heading)
	if !ok {
		t.Fatalf("%s is not a list of entries", heading)
	}
	entries := store.ParseProfileEntries(kind, text)
	if got := entries.Text(); got != text {
		t.Fatalf("reading %s changes it:\n%q\nwant\n%q", heading, got, text)
	}
	return entries
}

const twoJobs = `<!-- How to fill this in. -->

### Harbour — Digital — Hobart, AU

**Dates:** 2022 – Ongoing
**Approved variants:** Backend Engineer,Platform Engineer

- Built the API,
  and ran it.
  - On call too.
- Moved 30 services.


### Fernleaf
**Dates**: 2019 to 2022  

* One

* Two`

func TestProfileEntriesReadAJob(t *testing.T) {
	t.Parallel()
	entries := entriesOf(t, "Experience", twoJobs)
	if entries.Lead != "" || len(entries.List) != 2 {
		t.Fatalf("lead %q, %d jobs", entries.Lead, len(entries.List))
	}
	job := entries.List[0]
	if job.Plain || job.Name != "Harbour — Digital" || job.Place != "Hobart, AU" || job.From != "2022" || job.To != "" || !job.Current || job.Title != "" {
		t.Errorf("the first job reads as %+v", job)
	}
	if !slices.Equal(job.Variants, []string{"Backend Engineer", "Platform Engineer"}) {
		t.Errorf("variants = %q", job.Variants)
	}
	if want := []string{"Built the API,\nand ran it.\n- On call too.", "Moved 30 services."}; !slices.Equal(job.Points, want) {
		t.Errorf("points = %q, want %q", job.Points, want)
	}
	if second := entries.List[1]; second.Plain || second.From != "2019" || second.To != "2022" || second.Current {
		t.Errorf("the second job reads as %+v", second)
	}
}

// One value changed is one line changed: the wording, joins and spacing around it stay.
func TestProfileEntryEditsChangeOnlyTheirOwnLines(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		at       int
		edit     func(*store.ProfileEntry)
		old, new string
	}{
		"place":           {0, func(e *store.ProfileEntry) { e.Place = "Perth" }, "Digital — Hobart, AU", "Digital — Perth"},
		"no place":        {0, func(e *store.ProfileEntry) { e.Place = "" }, "Digital — Hobart, AU", "Digital"},
		"start":           {0, func(e *store.ProfileEntry) { e.From = "2021" }, "2022 – Ongoing", "2021 – Ongoing"},
		"finished":        {0, func(e *store.ProfileEntry) { e.Current, e.To = false, "2024" }, "2022 – Ongoing", "2022 – 2024"},
		"other separator": {1, func(e *store.ProfileEntry) { e.To, e.Current = "", true }, "2019 to 2022  ", "2019 to Present  "},
		"no dates":        {1, func(e *store.ProfileEntry) { e.From, e.To = "", "" }, "**Dates**: 2019 to 2022  \n", ""},
		"a new title":     {0, func(e *store.ProfileEntry) { e.Title = "Engineer" }, "Ongoing\n", "Ongoing\n**Canonical title:** Engineer\n"},
		"variants":        {0, func(e *store.ProfileEntry) { e.Variants = []string{"SRE"} }, "Backend Engineer,Platform Engineer", "SRE"},
		"no variants":     {0, func(e *store.ProfileEntry) { e.Variants = nil }, "**Approved variants:** Backend Engineer,Platform Engineer\n", ""},
		"one point":       {0, func(e *store.ProfileEntry) { e.Points[1] = "Moved 31 services." }, "Moved 30", "Moved 31"},
		"point removed":   {0, func(e *store.ProfileEntry) { e.Points = e.Points[:1] }, "\n- Moved 30 services.", ""},
		"loose bullets":   {1, func(e *store.ProfileEntry) { e.Points = append(e.Points, "Three") }, "* Two", "* Two\n\n* Three"},
		"no points":       {1, func(e *store.ProfileEntry) { e.Points = nil }, "\n\n* One\n\n* Two", ""},
		"nothing":         {0, func(*store.ProfileEntry) {}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			entries := entriesOf(t, "Experience", twoJobs)
			job := entries.List[tc.at]
			job.Points = slices.Clone(job.Points)
			tc.edit(&job)
			entries.Set(tc.at, job)
			if got, want := entries.Text(), strings.Replace(twoJobs, tc.old, tc.new, 1); got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// Anything the boxes have no place for makes the entry Plain, so it is never hidden or lost.
func TestProfileEntriesOutsideTheLayoutArePlain(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"a paragraph":       "Team of five.\n\n- Built it",
		"another label":     "**Reports to:** The CTO",
		"a repeated label":  "**Dates:** 2020\n**Dates:** 2021",
		"a comment":         "<!-- check this -->\n- Built it",
		"text after points": "- Built it\n\nAnd more.",
		"a long point":      "- Built it\n\n  A second paragraph.",
		"a deeper heading":  "#### Project\n- Built it",
		"code":              "```\n### Not a job\n```",
		"mixed bullets":     "- One\n* Two",
		"hidden characters": "- One\u202e",
	} {
		t.Run(name, func(t *testing.T) {
			entries := entriesOf(t, "Experience", "### **Acme** — Perth\n\n"+body)
			if len(entries.List) != 1 || !entries.List[0].Plain || entries.List[0].Name != "Acme — Perth" {
				t.Errorf("reads as %+v", entries.List)
			}
		})
	}
	for _, line := range []string{"- just text", "- **a** and **b**", "### queue\n\nA tool."} {
		if entries := entriesOf(t, "Projects", line); !entries.List[0].Plain {
			t.Errorf("%q reads as %+v", line, entries.List[0])
		}
	}
	entries := entriesOf(t, "Experience", "Worked at two places.")
	if len(entries.List) != 0 || entries.Lead != "Worked at two places." {
		t.Errorf("text with no job reads as %+v", entries)
	}
}

func TestProfileEntriesAddMoveAndRemove(t *testing.T) {
	t.Parallel()
	entries := entriesOf(t, "Experience", twoJobs)
	entries.MoveUp(1)
	if got := entries.Text(); strings.Index(got, "Fernleaf") > strings.Index(got, "Harbour") || !strings.Contains(got, "* Two\n\n\n### Harbour") {
		t.Errorf("moved: %s", got)
	}
	entries.MoveUp(1)
	if got := entries.Text(); got != twoJobs {
		t.Errorf("moved back: %q", got)
	}
	entries.Remove(1)
	if got := entries.Text(); got != strings.TrimRight(twoJobs[:strings.Index(twoJobs, "### Fernleaf")], "\n") {
		t.Errorf("removed: %q", got)
	}

	entries = entriesOf(t, "Education", "<!-- hint -->")
	entries.Add(store.ProfileEntry{Name: "BSc", Place: "Eastbrook", From: "2016", To: "2018", Points: []string{"Honours"}})
	if got, want := entries.Text(), "<!-- hint -->\n\n### BSc — Eastbrook\n\n**Dates:** 2016 – 2018\n\n- Honours"; got != want {
		t.Errorf("a first course: %q, want %q", got, want)
	}
	entries = entriesOf(t, "Experience", "### Acme")
	entries.Add(store.ProfileEntry{Name: "Bolt", From: "2024", Current: true, Title: "Engineer"})
	if got, want := entries.Text(), "### Bolt\n\n**Dates:** 2024 – Present\n**Canonical title:** Engineer\n\n### Acme"; got != want {
		t.Errorf("a newer job: %q, want %q", got, want)
	}
}

func TestProfileEntriesReadProjects(t *testing.T) {
	t.Parallel()
	text := "- **queue-lens** — a tool\n  in Go.\n- **tram-times:** a service\n- **bare**"
	entries := entriesOf(t, "Projects", text)
	if len(entries.List) != 3 || entries.List[0].Name != "queue-lens" || entries.List[0].Text != "a tool\nin Go." || entries.List[1].Text != "a service" || entries.List[2].Text != "" {
		t.Fatalf("projects read as %+v", entries.List)
	}
	for i, e := range entries.List {
		e.Text += "!"
		entries.Set(i, e)
	}
	entries.Add(store.ProfileEntry{Name: "new", Text: "thing"})
	want := "- **new** — thing\n- **queue-lens** — a tool\n  in Go.!\n- **tram-times:** a service!\n- **bare** — !"
	if got := entries.Text(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestProfileEntrySourceKeepsItsHeading(t *testing.T) {
	t.Parallel()
	entries := entriesOf(t, "Experience", "### One\n\n### Two")
	if err := entries.SetSource(1, "Two"); !errors.Is(err, store.ErrProfileEntryHeading) {
		t.Errorf("a job with no heading: %v", err)
	}
	for _, open := range []string{"### Two\n\n## Three", "### Two\n\n```\ncode", "### Two\n\n```\ncode\n```\n## Three\n~~~"} {
		if err := entries.SetSource(1, open); !errors.Is(err, store.ErrProfileEntryOpen) {
			t.Errorf("%q: %v", open, err)
		}
	}
	if err := entries.SetSource(1, "\r\n### Two\r\n\r\nProse.\r\n"); err != nil || entries.Text() != "### One\n\n### Two\n\nProse." {
		t.Errorf("%v %q", err, entries.Text())
	}
}

func TestAddProfileSectionKeepsEveryOtherByte(t *testing.T) {
	t.Parallel()
	const master = "# Me\r\n\r\n## Contact\r\n\r\n| Name | Sam |\r\n"
	s := profileWriteStore(t, master)
	doc, err := s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddProfileSection("Projects", "- **a**", "stale"); !errors.Is(err, store.ErrProfileChanged) {
		t.Errorf("a stale revision: %v", err)
	}
	before, wrote, err := s.AddProfileSection("Projects", "- **a**\n- **b**", doc.Revision())
	if err != nil || string(before) != master {
		t.Fatalf("%v, before %q", err, before)
	}
	doc, err = s.ReadMasterProfile()
	if want := master + "\r\n## Projects\r\n\r\n- **a**\r\n- **b**\r\n"; err != nil || string(doc.Bytes()) != want || doc.Revision() != wrote {
		t.Errorf("%v %q, want %q", err, doc.Bytes(), want)
	}
	if body, ok := store.ProfileSectionText(string(doc.Bytes()), 1); !ok || body != "- **a**\n- **b**" {
		t.Errorf("the section reads %q %v", body, ok)
	}
	if _, ok := store.ProfileSectionText(master, 1); ok {
		t.Error("a section that is not there has text")
	}
}
