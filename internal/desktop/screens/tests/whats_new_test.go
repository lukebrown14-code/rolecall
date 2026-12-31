package screens_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

func TestWhatsNewAfterOpenUsesMachineVersionAndShowsOfflineNotes(t *testing.T) {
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
	})

	t.Run("upgrade shows once and links to local notes", func(t *testing.T) {
		if _, err := config.Patch(path, "last_opened_version", "v1.0.0"); err != nil {
			t.Fatal(err)
		}
		s := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", ""))
		popup := s.post("/updates/after-open", nil)
		if !strings.Contains(popup, "Rolecall was updated") || !strings.Contains(popup, "what&#39;s new") || !strings.Contains(popup, "/settings?page=whats-new") {
			t.Fatalf("upgrade popup missing its message or notes link: %s", popup)
		}
		if again := s.post("/updates/after-open", nil); again != "" {
			t.Fatalf("same run showed a second popup: %s", again)
		}
		reopened := settingsStart(t, screens.WithMachine(machine), screens.WithUpdates("v1.1.0", ""))
		if again := reopened.post("/updates/after-open", nil); again != "" {
			t.Fatalf("same version showed after reopening: %s", again)
		}
		page := s.get("/settings?page=whats-new")
		if !strings.Contains(page, "Rolecall 1.1.0") || !strings.Contains(page, "Release notes for this version") || !strings.Contains(page, "This computer") {
			t.Fatalf("What's new is missing its current version or Settings placement: %s", page)
		}
		if strings.Contains(page, "Your records") {
			t.Fatal("What's new exposed the draft 1.0.0 notes")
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
