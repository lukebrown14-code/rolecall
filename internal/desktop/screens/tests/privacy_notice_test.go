package screens_test

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestTheOwnerIsToldWhenOthersCanReadTheWorkspace(t *testing.T) {
	root := testenv.ImportedFixture(t, "../../../../fixtures/workspace")
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrNoPermissions})
	owner := signedInMover(t, startIn(t, root), root)
	const note = "on a disk that cannot limit who reads it"
	says(t, owner.get("/today"), "privacy-notice", note)
	owner.post("/privacy-notice/dismiss", url.Values{})
	if strings.Contains(owner.get("/today"), note) {
		t.Error("the notice is back after dismissing it")
	}
	says(t, owner.get("/settings?page=backup-and-export"), "Who can read your files", note)
	rec := owner.post("/settings/backup", url.Values{"destination": {filepath.Join(t.TempDir(), "backup")}})
	says(t, rec, "Backup saved. This backup is on a disk that cannot limit who reads it")
}
