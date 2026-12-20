package schedule_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestDismissedIsInactiveWithoutACloseReason(t *testing.T) {
	for _, status := range store.Statuses {
		closed := status == store.StatusRejected || status == store.StatusWithdrawn
		if store.ClosedStatus(status) != closed {
			t.Errorf("%s closed = %t, want %t", status, !closed, closed)
		}
		open := !closed && status != store.StatusDismissed
		if schedule.OpenStatus(status) != open {
			t.Errorf("%s open = %t, want %t", status, !open, open)
		}
	}
}
