package store_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestScanFixture(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../../../fixtures/expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected []struct {
		store.Application
		MalformedExpected bool
	}
	var want []store.Application
	if err = json.Unmarshal(b, &expected); err != nil {
		t.Fatal(err)
	}
	for _, e := range expected {
		want = append(want, e.Application)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	got, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	// The attached files are the Go store's alone, so expected.json does not hold them.
	attached := map[string]string{}
	for i := range got {
		for document, a := range map[string]*store.Attached{"resume": got[i].AttachedResume, "cover-letter": got[i].AttachedCoverLetter} {
			if a != nil {
				attached[got[i].Title+" "+document] = a.Name
			}
		}
		got[i].AttachedResume, got[i].AttachedCoverLetter = nil, nil
		if (got[i].Malformed != nil) != expected[i].MalformedExpected {
			t.Fatalf("unexpected malformed error: %v", got[i].Malformed)
		}
		got[i].Malformed = nil
		got[i].Folder = ""
		if got[i].Revision == "" {
			t.Fatalf("missing revision for %s", got[i].Title)
		}
		got[i].Revision = "" // Opaque revisions are excluded from JSON.
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if want := map[string]string{"docs-none resume": "Owner Resume Cover Letter.txt", "docs-partial cover-letter": "Letter to Fictional Labs.md"}; !reflect.DeepEqual(attached, want) {
		t.Fatalf("attached = %v, want %v", attached, want)
	}
}

func TestRepeatedStatusEntriesNamesEachRepeatOnce(t *testing.T) {
	t.Parallel()
	a := store.Application{StatusLog: []store.StatusEntry{
		{Status: "Applied", At: "2026-03-01"},
		{Status: "Lead", At: "2026-03-05"},
		{Status: "Applied", At: "2026-03-01"},
		{Status: "Applied", At: "2026-03-01"},
		{Status: "Interviewing", At: "2026-04-01T00:00:00Z"},
	}}

	got := a.RepeatedStatusEntries()

	want := []store.StatusEntry{{Status: "Applied", At: "2026-03-01"}}
	if !slices.Equal(got, want) {
		t.Errorf("RepeatedStatusEntries = %v, want %v", got, want)
	}
	if (store.Application{}).RepeatedStatusEntries() != nil {
		t.Error("an empty log has no repeats")
	}
}
