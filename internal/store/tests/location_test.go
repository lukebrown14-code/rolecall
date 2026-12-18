package store_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// location and work_arrangement are optional meta.yml keys (SCHEMA.md): an Application
// without them reads as it always did.
func TestLocationAndWorkArrangementAreRead(t *testing.T) {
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

// A bad value makes the file malformed, and the error names the file and the key, never
// the value.
func TestABadWorkArrangementIsMalformedAndNamesThePathAndKey(t *testing.T) {
	s := fixtureProfileStore(t)
	for _, v := range []string{"onsite", "Remote", "office", "yes"} {
		folder := writeLead(t, s, "bad", leadHead+"work_arrangement: "+v+"\n")
		a := rescan(t, s, folder)
		if a.Malformed == nil {
			t.Errorf("work_arrangement %q read as valid", v)
			continue
		}
		msg := a.Malformed.Error()
		if !strings.Contains(msg, filepath.Join(folder, "meta.yml")) || !strings.Contains(msg, "invalid work_arrangement") || strings.Contains(msg, v) {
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

// Add writes the two keys when given, in file order after source, and none when blank.
func TestCreateWritesLocationAndWorkArrangementOnlyWhenGiven(t *testing.T) {
	s := fixtureProfileStore(t)
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	folder, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "SWE", Location: "Sydney, NSW", WorkArrangement: store.WorkOnSite}, day)
	if err != nil {
		t.Fatal(err)
	}
	meta := readFile(t, filepath.Join(folder, "meta.yml"))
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
	if meta := readFile(t, filepath.Join(blank, "meta.yml")); strings.Contains(meta, "location") || strings.Contains(meta, "work_arrangement") {
		t.Errorf("a blank Add wrote the keys:\n%s", meta)
	}
	if _, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Gamma", Track: "SWE", WorkArrangement: "office"}, day); err == nil {
		t.Error("Create accepted work_arrangement office")
	}
}

func TestCaptureSavesLocationAndWorkArrangement(t *testing.T) {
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

// A patch of the two keys keeps the comment, the spacing and every unknown key byte for
// byte; a patch of other keys writes neither.
func TestPatchingLocationKeepsCommentsAndUnknownKeys(t *testing.T) {
	s := fixtureProfileStore(t)
	const head = "schema: 1\n# the Owner's note\ntitle:   Engineer   # as advertised\ncompany: Acme\ntrack: SWE\nmy_key:   keep this   # unknown\n"
	const log = "status_log:\n  - {status: Lead, at: 2026-10-02T00:00:00Z}\n"
	folder := writeLead(t, s, "patched", head+"location: Melbourne   # office\n"+log)
	if err := s.Patch(folder, map[string]string{"location": "Brisbane, QLD", "work_arrangement": "hybrid"}); err != nil {
		t.Fatal(err)
	}
	want := head + "location: \"Brisbane, QLD\"   # office\nwork_arrangement: \"hybrid\"\n" + log
	if got := readFile(t, filepath.Join(folder, "meta.yml")); got != want {
		t.Errorf("meta.yml is\n%q\nwant\n%q", got, want)
	}
	other := writeLead(t, s, "untouched", head+log)
	if err := s.Patch(other, map[string]string{"company": "Beta"}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(other, "meta.yml")); strings.Contains(got, "location") || strings.Contains(got, "work_arrangement") {
		t.Errorf("an unrelated patch wrote the keys:\n%s", got)
	}
	if err := s.Patch(folder, map[string]string{"work_arrangement": "office"}); err == nil {
		t.Error("Patch wrote work_arrangement office")
	}
	if got := readFile(t, filepath.Join(folder, "meta.yml")); got != want {
		t.Errorf("a refused patch changed the file:\n%s", got)
	}
}
