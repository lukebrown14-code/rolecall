package screens

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestRecordSelection(t *testing.T) {
	row := func(folder, status string) entry {
		return entry{app: store.Application{Folder: folder, Status: status}}
	}
	found := listing{
		rows:    []entry{row("offer", store.StatusOffer), row("lead", store.StatusLead)},
		ready:   []entry{row("lead", store.StatusLead)},
		expired: []entry{row("expired", store.StatusLead)},
		closed:  []entry{row("closed", store.StatusRejected)},
	}
	for _, tc := range []struct {
		name, folder  string
		packet, board bool
		want          *store.Application
		source        selectionSource
	}{
		{"explicit board choice", "offer", false, true, &found.rows[0].app, selectedRow},
		{"packet wins over deadline", "lead", true, false, &found.ready[0].app, selectedPacket},
		{"expired", "expired", false, false, &found.expired[0].app, selectedExpired},
		{"closed", "closed", false, false, &found.closed[0].app, selectedClosed},
		{"moved out of list", "gone", false, false, &found.rows[0].app, selectedDefault},
		{"board fallback", "gone", false, true, &found.rows[1].app, selectedDefault},
		{"no longer ready", "offer", true, false, &found.rows[0].app, selectedRow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, source := found.selectRecord(tc.folder, tc.packet, tc.board)
			if got != tc.want || source != tc.source {
				t.Errorf("got %p from %v, want %p from %v", got, source, tc.want, tc.source)
			}
		})
	}
	if got, source := (listing{}).selectRecord("", false, true); got != nil || source != selectedDefault {
		t.Fatalf("empty board selected %v from %v", got, source)
	}
}
