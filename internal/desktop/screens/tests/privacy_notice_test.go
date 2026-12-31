package screens_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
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

func TestASavedSettingSaysWhenOthersCanReadIt(t *testing.T) {
	r := startMachineSettings(t)
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrLinked})
	r.post("/settings/config", url.Values{"key": {"text_size"}, "value": {"120"}})
	if !strings.Contains(r.configText(), "text_size = 120") {
		t.Errorf("not saved:\n%s", r.configText())
	}
	says(t, r.page("/today"), "privacy-notice", "settings folder could not be made private")
}

// The daily check saves its time in the settings, with nobody at a form to tell.
func TestTheDailyUpdateCheckSaysWhenOthersCanReadTheSettings(t *testing.T) {
	releases := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(releases.Close)
	home := t.TempDir()
	machine := screens.Machine{Path: config.Path(home), Read: func() (config.Config, error) { return config.Load(home, "") }}
	if _, err := config.Patch(machine.Path, "automatic_update_checks", true); err != nil {
		t.Fatal(err)
	}
	s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.0.0", releases.URL))
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrLinked})
	serveUpdateTest(t, s)
	says(t, s.get("/today"), "privacy-notice", "settings folder could not be made private")
}

func TestReminderReceiptsArePrivateFromTheStart(t *testing.T) {
	root := restartWorkspace(t)
	importWorkspace(t, root)
	ws := migratedStore(t, root)
	now := time.Date(2026, 12, 22, 9, 50, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "config.toml")
	r := startWithStore(t, ws, screens.WithClock(func() time.Time { return now }), screens.WithMachine(screens.Machine{Path: path,
		Read: func() (config.Config, error) { return config.Config{InterviewAlert: "15", AssessmentAlert: "0"}, nil }}))
	if _, err := ws.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{Kind: "interview", Title: "Private round", At: "2026-12-22T10:00"}); err != nil {
		t.Fatal(err)
	}
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	sent := 0
	r.server.CheckReminders(context.Background(), func(string) error { sent++; return nil })
	dir := filepath.Join(filepath.Dir(path), "reminders")
	if sent != 1 || !slices.Contains(k.NewFolders, dir) || len(k.NewFiles) != 1 || filepath.Dir(k.NewFiles[0]) != dir {
		t.Errorf("sent %d, made private %q and %q", sent, k.NewFolders, k.NewFiles)
	}
}

func TestDownloadedUpdatesArePrivateFromTheStart(t *testing.T) {
	u := newUpdating(t)
	app := u.open()
	app.checkFinds()
	k := testenv.UseKeeper(t, &testenv.Keeper{})
	app.updates()
	made := func(paths []string, name string) bool {
		return slices.ContainsFunc(paths, func(path string) bool { return strings.HasPrefix(filepath.Base(path), name) })
	}
	if !made(k.NewFolders, "update-downloads-v1") {
		t.Errorf("folders made private = %q", k.NewFolders)
	}
	for _, name := range []string{".rolecall-update-use", "active-download.tmp", "rolecall-update-"} {
		if !made(k.NewFiles, name) {
			t.Errorf("%s is not among %q", name, k.NewFiles)
		}
	}
	// The folder is there by now, and may have been made by an earlier release.
	k.Err = private.ErrRules
	app = u.open()
	app.checkFinds()
	if told, err := app.click(); err != nil {
		t.Fatal(told, err)
	}
	if !made(k.Folders, "update-downloads-v1") {
		t.Errorf("folders looked at = %q", k.Folders)
	}
	res := app.get("/today")
	defer func() { _ = res.Body.Close() }()
	page, err := io.ReadAll(res.Body)
	if err != nil || !strings.Contains(string(page), "The folder that Rolecall downloads updates to could not be made private") {
		t.Errorf("the Owner was not told: %v", err)
	}
}

func TestTheLeftoverWarningStaysAwayAndSettingsNamesEveryFolder(t *testing.T) {
	root := testenv.ImportedFixture(t, "../../../../fixtures/workspace")
	for i := range 25 {
		if err := os.Mkdir(filepath.Join(filepath.Dir(root), fmt.Sprintf(".rolecall-retiring-%d", 100+i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testenv.UseKeeper(t, &testenv.Keeper{})
	owner := signedInMover(t, startIn(t, root), root)
	const note = "temporary copy from an earlier Rolecall"
	says(t, owner.get("/today"), "privacy-notice", "lists them all")
	owner.post("/privacy-notice/dismiss", url.Values{})
	owner = signedInMover(t, startIn(t, root), root)
	if strings.Contains(owner.get("/today"), note) {
		t.Error("the notice is back after a restart")
	}
	page := owner.get("/settings?page=backup-and-export")
	says(t, page, "Who can read your files", ".rolecall-retiring-124")
}
