package screens_test

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func TestWhatsNewAfterOpenUsesMachineVersionAndShowsOfflineNotes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := config.Path(home)
	machine := screens.Machine{Path: path, Read: func() (config.Config, error) { return config.Load(home, "") }}

	t.Run("first run records a baseline without a popup", func(t *testing.T) {
		s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.0.0", ""))
		if got := s.post("/updates/after-open", nil); got != "" {
			t.Fatalf("first run popup = %q", got)
		}
		cfg, err := config.Load(home, "")
		if cfg.LastOpenedVersion != "v1.0.0" {
			t.Fatalf("baseline = %q, %v", cfg.LastOpenedVersion, err)
		}
		assertConfigUnchanged(t, path, func() { _ = s.post("/updates/after-open", nil) })
	})

	t.Run("upgrade shows once and links to local notes", func(t *testing.T) {
		if _, err := config.Patch(path, "last_opened_version", "v1.0.0"); err != nil {
			t.Fatal(err)
		}
		s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", ""))
		popup := s.post("/updates/after-open", nil)
		if !strings.Contains(popup, "Rolecall was updated") || !strings.Contains(popup, "Settings → What&#39;s new") || !strings.Contains(popup, "/settings?page=whats-new") {
			t.Fatalf("upgrade popup missing its message or notes link: %s", popup)
		}
		if again := s.post("/updates/after-open", nil); again != "" {
			t.Fatalf("second window received the pending update notice: %s", again)
		}
		if got := s.answer(s.request("/updates/notice/claim", url.Values{"receipt": {popupReceipt(t, popup)}})); got.Code != http.StatusOK {
			t.Fatalf("claim shown update notice status = %d", got.Code)
		}
		if again := s.post("/updates/after-open", nil); again != "" {
			t.Fatalf("same run showed a second popup: %s", again)
		}
		assertConfigUnchanged(t, path, func() {
			reopened := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", ""))
			if again := reopened.post("/updates/after-open", nil); again != "" {
				t.Fatalf("same version showed after reopening: %s", again)
			}
		})
		page := s.get("/settings?page=whats-new")
		if !strings.Contains(page, "Rolecall 1.1.0") || !strings.Contains(page, "Release notes for this version") || !strings.Contains(page, "This computer") {
			t.Fatalf("What's new is missing its current version or Settings placement: %s", page)
		}
		if strings.Contains(page, "Your records") {
			t.Fatal("What's new exposed the draft 1.0.0 notes")
		}
	})

	t.Run("read-only settings do not stop the app", func(t *testing.T) {
		roHome := t.TempDir()
		roPath := config.Path(roHome)
		parent := filepath.Dir(roPath)
		if err := os.MkdirAll(parent, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(roPath, []byte("last_opened_version = \"v1.0.0\"\n"), 0o400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(parent, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
		if probe, err := os.CreateTemp(parent, "write-probe-"); err == nil {
			_ = probe.Close()
			_ = os.Remove(probe.Name())
			t.Skip("test user can write to mode 0500 directory")
		}
		machine := screens.Machine{Path: roPath, Read: func() (config.Config, error) { return config.Load(roHome, "") }}
		s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.0.0", ""))
		if got := s.post("/updates/after-open", nil); got != "" {
			t.Fatalf("notice = %q", got)
		}
		if !strings.Contains(s.get("/today"), "Today") {
			t.Fatal("app did not open")
		}
	})

	t.Run("same version and downgrade do not show", func(t *testing.T) {
		if _, err := config.Patch(path, "last_opened_version", "v1.1.0"); err != nil {
			t.Fatal(err)
		}
		for _, version := range []string{"v1.1.0", "v1.0.0"} {
			s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates(version, ""))
			if got := s.post("/updates/after-open", nil); got != "" {
				t.Errorf("version %s popup = %q", version, got)
			}
		}
	})

	t.Run("damaged settings do not stop the app", func(t *testing.T) {
		if err := config.Ensure(path); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Patch(path, "last_opened_version", "v1.0.0"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("not valid toml = ["), 0o600); err != nil {
			t.Fatal(err)
		}
		s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", ""))
		if got := s.post("/updates/after-open", nil); got != "" {
			t.Fatalf("damaged settings popup = %q", got)
		}
		if !strings.Contains(s.get("/today"), "Today") {
			t.Fatal("app did not open with damaged Settings")
		}
	})

	t.Run("settings that cannot be read or written do not stop the app", func(t *testing.T) {
		blockedHome := t.TempDir()
		blockedPath := config.Path(blockedHome)
		if err := os.MkdirAll(filepath.Dir(blockedPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(blockedPath, 0o700); err != nil {
			t.Fatal(err)
		}
		blocked := screens.Machine{Path: blockedPath, Read: func() (config.Config, error) { return config.Load(blockedHome, "") }}
		s := settingsStart(t, screens.WithMachine(blocked), screens.WithUpdates("v1.1.0", ""))
		if got := s.post("/updates/after-open", nil); got != "" {
			t.Fatalf("unwritable settings popup = %q", got)
		}
		if !strings.Contains(s.get("/today"), "Today") {
			t.Fatal("app did not open when Settings could not be read or written")
		}
	})

	t.Run("development build does not claim a release version", func(t *testing.T) {
		devHome := t.TempDir()
		devPath := config.Path(devHome)
		devMachine := screens.Machine{Path: devPath, Read: func() (config.Config, error) { return config.Load(devHome, "") }}
		s := settingsStart(t, screens.WithMachine(devMachine), screens.WithUpdates("dev", ""))
		if got := s.post("/updates/after-open", nil); got != "" {
			t.Fatalf("development build popup = %q", got)
		}
		cfg, _ := config.Load(devHome, "")
		if cfg.LastOpenedVersion != "" {
			t.Fatalf("development build recorded %q as opened", cfg.LastOpenedVersion)
		}
	})

}

func popupReceipt(t *testing.T, popup string) string {
	t.Helper()
	_, rest, ok := strings.Cut(popup, `data-notice-receipt="`)
	if !ok {
		t.Fatalf("pop-up has no receipt: %s", popup)
	}
	receipt, _, ok := strings.Cut(rest, `"`)
	if !ok || receipt == "" {
		t.Fatalf("empty pop-up receipt: %s", popup)
	}
	return receipt
}

func assertConfigUnchanged(t *testing.T, path string, action func()) {
	t.Helper()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	action()
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	afterContents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || string(contents) != string(afterContents) {
		t.Fatal("no-op open rewrote Settings")
	}
}

func TestLegacyFirstOpenBackupShowsWhatsNewButStarterWorkspaceDoesNot(t *testing.T) {
	legacyHome := t.TempDir()
	legacyMachine := screens.Machine{Path: config.Path(legacyHome), Read: func() (config.Config, error) { return config.Load(legacyHome, "") }}
	legacyRoot := testenv.BeforeV1Workspace(t, "../../../../fixtures")
	legacy := startIn(t, legacyRoot, screens.WithMachine(legacyMachine), screens.WithUpdates("v1.0.0", ""))
	owner := signedInMover(t, legacy, legacyRoot)
	if page := owner.get("/today"); !strings.Contains(page, "first-backup-notice") {
		t.Fatal("first-backup notice was not visible")
	}
	popup := owner.post("/updates/after-open", nil)
	if !strings.Contains(popup, "Rolecall was updated") {
		t.Fatalf("legacy Owner had no update notice: %s", popup)
	}
	if page := owner.get("/today"); !strings.Contains(page, "first-backup-notice") {
		t.Fatal("update notice hid first-backup notice")
	}

	newHome := t.TempDir()
	newRoot := filepath.Join(newHome, ".rolecall", "workspace")
	created, err := tracker.CreateWorkspace(newHome, newRoot, tracker.CreateWorkspaceOptions{})
	if err != nil || !created.Created {
		t.Fatalf("create starter Workspace = %+v, %v", created, err)
	}
	newMachine := screens.Machine{Path: created.ConfigPath, Read: func() (config.Config, error) { return config.Load(newHome, "") }}
	newRun := startIn(t, newRoot, screens.WithMachine(newMachine), screens.WithUpdates("v1.0.0", ""))
	if backup := newRun.store.FirstOpenBackup(); backup.Backup != "" || backup.Seen || backup.Gone {
		t.Fatalf("starter has first-open backup: %+v", backup)
	}
	newOwner := signedInMover(t, newRun, newRoot)
	if got := newOwner.request("/updates/after-open", "", newOwner.token, url.Values{}).Code; got != http.StatusNoContent {
		t.Fatalf("new Owner after-open status = %d", got)
	}
}

func TestWhatsNewPendingNoticeExpires(t *testing.T) {
	home := t.TempDir()
	path := config.Path(home)
	if _, err := config.Patch(path, "last_opened_version", "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	machine := screens.Machine{Path: path, Read: func() (config.Config, error) { return config.Load(home, "") }}
	s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", ""), screens.WithClock(func() time.Time { return now }))
	if first := s.post("/updates/after-open", nil); !strings.Contains(first, "Rolecall was updated") {
		t.Fatalf("first candidate = %s", first)
	}
	if pending := s.answer(s.request("/updates/after-open", nil)); pending.Code != http.StatusNoContent {
		t.Fatalf("pending candidate status = %d", pending.Code)
	}
	now = now.Add(6 * time.Second)
	if retry := s.post("/updates/after-open", nil); !strings.Contains(retry, "Rolecall was updated") {
		t.Fatalf("expired pending candidate = %s", retry)
	}
}
