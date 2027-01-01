package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// withoutFit is the record text with its fit line left out.
func withoutFit(text string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "fit:") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func TestPatchChangesOnlyThatKey(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := filepath.Join(s.Root(), "jobs/SWE/orbit")
	before := metaText(t, s, folder)
	if err := s.Patch(folder, map[string]string{"fit": "Poor"}); err != nil {
		t.Fatal(err)
	}
	after := metaText(t, s, folder)
	if !strings.Contains(after, "fit: \"Poor\"\n") || withoutFit(after) != withoutFit(before) {
		t.Fatalf("patch changed more than Fit:\n%s\nwas\n%s", after, before)
	}
}

func TestAppendStatus(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := filepath.Join(s.Root(), "jobs/SWE/orbit")
	if _, err := s.AppendStatus(folder, "Offer", time.Date(2026, 11, 11, 1, 2, 3, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	b := metaText(t, s, folder)
	if !strings.Contains(b, "  - {status: Offer, at: 2026-11-11T01:02:03Z}\n") {
		t.Fatal(b)
	}
	if _, err := s.AppendStatus(folder, "Offer", time.Now()); err != nil {
		t.Fatal(err)
	}
	if after := metaText(t, s, folder); after != b {
		t.Fatal("duplicate changed the record")
	}
}

func TestWritesRefuseMalformedAndInvalidValues(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	malformed := filepath.Join(s.Root(), "jobs/SWE/fern")
	if err := setColumn(t, s, malformed, "fit", "nonsense"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fern", "orbit"} {
		folder := filepath.Join(s.Root(), "jobs/SWE", name)
		before := recordRevision(t, s, folder)
		if _, err := s.AppendStatus(folder, "invalid", time.Now()); err == nil {
			t.Fatal("accepted invalid Status")
		}
		if name == "fern" {
			if err := s.Patch(folder, map[string]string{"fit": "Good"}); err == nil {
				t.Fatal("patched malformed")
			}
			if _, err := s.AppendStatus(folder, "Offer", time.Now()); err == nil {
				t.Fatal("appended malformed")
			}
		}
		if recordRevision(t, s, folder) != before {
			t.Fatal("changed rejected write")
		}
	}
}

// A patch builds on the record as it is now, not as the Store last read it, so another
// writer's change is kept.
func TestPatchRereadsTheRecord(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	if _, err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(s.Root(), "jobs/SWE/orbit")
	if err := openWorkspace(t, s.Root()).Patch(folder, map[string]string{"company": "Changed externally"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Patch(folder, map[string]string{"title": "Senior Engineer", "fit": "Good"}); err != nil {
		t.Fatal(err)
	}
	got := metaText(t, s, folder)
	for _, want := range []string{"title: \"Senior Engineer\"\n", "company: \"Changed externally\"\n", "fit: \"Good\"\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("record lacks %s:\n%s", want, got)
		}
	}
}

// followed_up is set as one patched key, read back, and removed again leaving the record
// as it was. A value that is not a date reads as unset, not malformed.
func TestSetFollowedUp(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := filepath.Join(s.Root(), "jobs/SWE/orbit")
	before := metaText(t, s, folder)
	if err := s.SetFollowedUp(folder, "2026-11-16"); err != nil {
		t.Fatal(err)
	}
	if b := metaText(t, s, folder); !strings.Contains(b, "followed_up: \"2026-11-16\"\nstatus_log:") {
		t.Fatalf("followed_up not written before status_log:\n%s", b)
	}
	a, err := s.Rescan(folder)
	if err != nil || a == nil || a.FollowedUp != "2026-11-16" {
		t.Fatalf("read back %+v (%v)", a, err)
	}
	if err := s.SetFollowedUp(folder, "16 Nov"); err == nil {
		t.Fatal("a non-date was written")
	}
	if err := s.SetFollowedUp(folder, ""); err != nil {
		t.Fatal(err)
	}
	if after := metaText(t, s, folder); after != before {
		t.Fatalf("removing followed_up did not restore the record:\n%s", after)
	}
	if err := setColumn(t, s, folder, "followed_up", "soon"); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Rescan(folder); err != nil || a.Malformed != nil || a.FollowedUp != "" {
		t.Fatalf("an unreadable followed_up: %+v (%v)", a, err)
	}
}

func TestRecordChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	folder, err := s.Create(store.CreateFields{Title: "Analyst", Company: "Paper Kite", Track: "SWE", CoverLetterRequirement: store.LetterRequired}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ legacy, explicit, want string }{
		{"false", "", store.LetterRequired},
		{"true", "", store.LetterOmitted},
		{"false", "", store.LetterRequested},
		{"true", store.LetterUnclear, store.LetterUnclear},
	} {
		keys := map[string]string{"resume_only": tc.legacy}
		if tc.explicit != "" {
			keys[store.KeyCoverLetterRequirement] = tc.explicit
		}
		if err := s.Patch(folder, keys); err != nil {
			t.Fatal(err)
		}
		if got := read(t, s, folder).LetterRequirement(); got != tc.want || keys[store.KeyCoverLetterRequirement] != tc.explicit {
			t.Fatalf("patch %+v: got %s, want %s", keys, got, tc.want)
		}
	}
	if wrote, err := s.DismissByRule(folder, store.FilterExpired, "old posting", now); err != nil || !wrote {
		t.Fatalf("dismiss: %v, %v", wrote, err)
	}
	move := func(status string) {
		t.Helper()
		if wrote, err := s.AppendStatus(folder, status, now); err != nil || !wrote {
			t.Fatalf("move to %s: %v, %v", status, wrote, err)
		}
	}
	move(store.StatusLead)
	a := read(t, s, folder)
	if !a.FilterOverruled || a.FilterReason != "" || a.FilterNote != "" {
		t.Fatal("restoring must overrule the filter and clear the reason and note")
	}
	move(store.StatusRejected)
	if err := s.SetCloseReason(folder, "no-response"); err != nil {
		t.Fatal(err)
	}
	move(store.StatusWithdrawn)
	if read(t, s, folder).CloseReason != "no-response" {
		t.Fatal("lost reason while closed")
	}
	move(store.StatusInterviewing)
	if read(t, s, folder).CloseReason != "" {
		t.Fatal("kept reason after reopening")
	}
}
