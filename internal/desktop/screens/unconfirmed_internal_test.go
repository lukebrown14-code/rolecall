package screens

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestTheFirstBackupNoticeSaysWhenItIsUnconfirmed(t *testing.T) {
	t.Parallel()
	for _, unconfirmed := range []bool{false, true} {
		var page strings.Builder
		if err := (&app{}).listTemplates().ExecuteTemplate(&page, "first-backup-notice", &store.FirstOpen{Backup: "/backup", Unconfirmed: unconfirmed}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(page.String(), "cannot confirm that the backup was saved"); got != unconfirmed {
			t.Errorf("unconfirmed %v: the notice is %s", unconfirmed, page.String())
		}
	}
}

func TestAnUnconfirmedFileSaysTheOldOneIsInUse(t *testing.T) {
	t.Parallel()
	if got := refusedFile(fmt.Errorf("attach: %w", store.ErrNotDurable)); !strings.Contains(got, "still in use") {
		t.Errorf("refusedFile = %q", got)
	}
}
