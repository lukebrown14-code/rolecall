package store_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// location and work_arrangement are optional meta.yml keys (SCHEMA.md): an Application
// without them reads as it always did.
func TestLocationAndWorkArrangementAreRead(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := writeLead(t, s, "placed", leadHead+"location: \"Melbourne, VIC\"   # head office\nwork_arrangement: hybrid\n")
	a := rescan(t, s, folder)
	if a.Malformed != nil {
		t.Fatal(a.Malformed)
	}
	if a.Location != "Melbourne, VIC" || a.WorkArrangement != store.WorkHybrid {
		t.Errorf("Location = %q, WorkArrangement = %q", a.Location, a.WorkArrangement)
	}
	bare := rescan(t, s, writeLead(t, s, "bare", leadHead))
	if bare.Malformed != nil || bare.Location != "" || bare.WorkArrangement != "" {
		t.Errorf("an Application without the keys read as %+v", bare.AdFacts)
	}
	for _, v := range store.WorkArrangements {
		f := rescan(t, s, writeLead(t, s, "arrangement-"+v, leadHead+"work_arrangement: "+v+"\n"))
		if f.Malformed != nil || f.WorkArrangement != v {
			t.Errorf("work_arrangement %q read as %q, %v", v, f.WorkArrangement, f.Malformed)
		}
	}
}

// A bad value makes the record malformed, and the error names the folder and the key, never
// the value.
func TestABadWorkArrangementIsMalformedAndNamesThePathAndKey(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	for i, v := range []string{"onsite", "Remote", "office", "yes"} {
		folder := writeLead(t, s, fmt.Sprintf("bad-%d", i), leadHead)
		if err := setColumn(t, s, folder, "work_arrangement", v); err != nil {
			t.Fatal(err)
		}
		a := rescan(t, s, folder)
		if a.Malformed == nil {
			t.Errorf("work_arrangement %q read as valid", v)
			continue
		}
		msg := a.Malformed.Error()
		if !strings.Contains(msg, folder) || !strings.Contains(msg, "invalid work_arrangement") || strings.Contains(msg, v) {
			t.Errorf("work_arrangement %q: error is %q", v, msg)
		}
	}
	if err := store.CheckFact("work_arrangement", "onsite"); err == nil {
		t.Error("CheckFact accepted onsite")
	}
	if err := store.CheckFact("work_arrangement", "remote"); err != nil {
		t.Errorf("CheckFact refused remote: %v", err)
	}
}

// Add stores the two keys when given, and none when blank.
func TestCreateWritesLocationAndWorkArrangementOnlyWhenGiven(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	folder, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "SWE", Location: "Sydney, NSW", WorkArrangement: store.WorkOnSite}, day)
	if err != nil {
		t.Fatal(err)
	}
	meta := metaText(t, s, folder)
	if !strings.Contains(meta, "location: \"Sydney, NSW\"\nwork_arrangement: \"on-site\"\n") {
		t.Errorf("meta.yml:\n%s", meta)
	}
	if a := rescan(t, s, folder); a.Location != "Sydney, NSW" || a.WorkArrangement != store.WorkOnSite {
		t.Errorf("read back %q, %q", a.Location, a.WorkArrangement)
	}
	blank, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Beta", Track: "SWE"}, day)
	if err != nil {
		t.Fatal(err)
	}
	if meta := metaText(t, s, blank); strings.Contains(meta, "location") || strings.Contains(meta, "work_arrangement") {
		t.Errorf("a blank Add wrote the keys:\n%s", meta)
	}
	if _, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Gamma", Track: "SWE", WorkArrangement: "office"}, day); err == nil {
		t.Error("Create accepted work_arrangement office")
	}
}

func TestCaptureSavesLocationAndWorkArrangement(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder, err := s.Capture(map[string]string{"title": "Engineer", "company": "Acme", "track": "SWE",
		"location": "Perth, WA", "work_arrangement": "remote"}, "The ad.\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if a := rescan(t, s, folder); a.Location != "Perth, WA" || a.WorkArrangement != store.WorkRemote {
		t.Errorf("read back %q, %q", a.Location, a.WorkArrangement)
	}
	if _, err := s.Capture(map[string]string{"title": "Engineer", "company": "Acme", "track": "SWE", "work_arrangement": "office"}, "x\n", time.Now()); err == nil {
		t.Error("Capture accepted work_arrangement office")
	}
}

// A patch of the two keys stores them; a patch of other keys leaves them unset; a refused
// patch changes nothing.
func TestPatchingLocation(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	const log = "status_log:\n  - {status: Lead, at: 2026-10-02T00:00:00Z}\n"
	folder := writeLead(t, s, "patched", leadHead+"location: Melbourne\n"+log)
	if err := s.Patch(folder, map[string]string{"location": "Brisbane, QLD", "work_arrangement": "hybrid"}); err != nil {
		t.Fatal(err)
	}
	if a := rescan(t, s, folder); a.Location != "Brisbane, QLD" || a.WorkArrangement != store.WorkHybrid {
		t.Errorf("read back %q, %q", a.Location, a.WorkArrangement)
	}
	other := writeLead(t, s, "untouched", leadHead+log)
	if err := s.Patch(other, map[string]string{"company": "Beta"}); err != nil {
		t.Fatal(err)
	}
	if got := metaText(t, s, other); strings.Contains(got, "location") || strings.Contains(got, "work_arrangement") {
		t.Errorf("an unrelated patch wrote the keys:\n%s", got)
	}
	want := metaText(t, s, folder)
	if err := s.Patch(folder, map[string]string{"work_arrangement": "office"}); err == nil {
		t.Error("Patch wrote work_arrangement office")
	}
	if got := metaText(t, s, folder); got != want {
		t.Errorf("a refused patch changed the record:\n%s", got)
	}
}
