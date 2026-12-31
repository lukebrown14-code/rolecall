package screens_test

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestTheOwnerIsToldWhichOldRecordsChanged(t *testing.T) {
	root := testenv.ImportedFixture(t, "../../../../fixtures/old-releases/v0.7.4")
	owner := signedInMover(t, startIn(t, root), root)
	const notice = "old-records-notice"
	if strings.Contains(owner.get("/today"), notice) {
		t.Fatal("the notice is there before anything changed")
	}
	path := filepath.Join(root, "profile", "master-profile.md")
	data, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path, append(data, "From an older Rolecall\n"...), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	says(t, owner.get("/today"), notice, "<code>profile/master-profile.md</code>", "the new text is still in them")
	owner.post("/old-records-notice/dismiss", url.Values{})
	if strings.Contains(owner.get("/today"), notice) {
		t.Error("the notice is back after dismissing it")
	}
}

func TestTheOwnerIsToldThatTheDatabaseWasReplaced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not let a program replace a file that SQLite has open")
	}
	root := testenv.ImportedFixture(t, "../../../../fixtures/old-releases/v0.7.4")
	owner := signedInMover(t, startIn(t, root), root)
	path := filepath.Join(root, "rolecall.sqlite")
	data, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path+".sync", data, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".sync", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	says(t, owner.get("/today"), "database-replaced-notice", "open the Workspace again")
	backup := filepath.Join(t.TempDir(), "backup")
	says(t, owner.post("/settings/backup", url.Values{"destination": {backup}}), "nothing was saved", "Open the Workspace again")
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		t.Errorf("a backup was saved: %v", err)
	}
}
