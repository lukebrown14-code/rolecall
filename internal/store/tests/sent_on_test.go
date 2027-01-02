package store_test

import (
	"errors"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// A move to Applied can be dated with the earlier day it was sent, and no other day.
func TestMoveToAppliedOnTheDayItWasSent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, status, on, want string
		err                    error
	}{
		{"an earlier day", store.StatusApplied, "2026-01-20", "2026-01-20", nil},
		{"before it was saved", store.StatusApplied, "2025-12-20", "2025-12-20", nil},
		{"no day", store.StatusApplied, "", "2026-02-01T03:30:00Z", nil},
		{"tomorrow", store.StatusApplied, "2026-02-03", "", store.ErrSentOn},
		{"no real day", store.StatusApplied, "2026-02-31", "", store.ErrSentOn},
		{"another Status", store.StatusRejected, "2026-01-20", "", store.ErrSentOn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, folder := sentWorkspace(t, copyMap(readyFiles))
			s := openWorkspace(t, root)
			r, err := s.MoveWith(folder, tc.status, appliedAt, store.MoveDetails{SentOn: tc.on})
			if !errors.Is(err, tc.err) {
				t.Fatalf("MoveWith: %v, want %v", err, tc.err)
			}
			a, scanErr := s.Rescan(folder)
			if scanErr != nil {
				t.Fatal(scanErr)
			}
			if tc.err != nil {
				if r.Wrote || a.Status != store.StatusDraft || a.HasSent {
					t.Fatalf("a refused day still changed it: %+v, %s", r, a.Status)
				}
				return
			}
			if a.AppliedDate == nil || a.AppliedDate.At != tc.want || !a.HasSent {
				t.Fatalf("applied on %+v, want %s", a.AppliedDate, tc.want)
			}
		})
	}
}
