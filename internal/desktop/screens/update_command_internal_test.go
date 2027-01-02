package screens

import (
	"errors"
	"html"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestUpdateCommandsPreserveTheInstall(t *testing.T) {
	t.Run("Mac app", func(t *testing.T) {
		home := t.TempDir()
		appDir := filepath.Join(home, "Owner's Applications")
		self := filepath.Join(appDir, "Rolecall.app", "Contents", "MacOS", "rolecall")
		if runtime.GOOS == "windows" {
			t.Skip("macOS install paths use POSIX separators")
		}
		command := commandForInstall("darwin", self, home, "v1.2.0", nil, filepath.EvalSymlinks).Command
		for _, want := range []string{"ROLECALL_VARIANT=desktop", "ROLECALL_VERSION='v1.2.0'", `Owner'"'"'s Applications`, "/v1.2.0/scripts/install.sh"} {
			if !strings.Contains(command, want) {
				t.Errorf("Mac command must contain %q, got %q", want, command)
			}
		}
	})
	t.Run("MCP-only install in Browser mode", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Linux install paths use POSIX symlinks")
		}
		home := t.TempDir()
		prefix := filepath.Join(home, "custom prefix")
		self := filepath.Join(prefix, "share", "rolecall", "rolecall")
		if err := os.MkdirAll(filepath.Dir(self), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(self, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(self, filepath.Join(prefix, "bin", "rolecall")); err != nil {
			t.Fatal(err)
		}
		self, err := filepath.EvalSymlinks(self)
		if err != nil {
			t.Fatal(err)
		}
		command := commandForInstall("linux", self, home, "v1.2.0", []debug.BuildSetting{{Key: "-tags", Value: "another,nogui"}}, filepath.EvalSymlinks).Command
		for _, want := range []string{"ROLECALL_VARIANT=nogui", "custom prefix'", "ROLECALL_VERSION='v1.2.0'"} {
			if !strings.Contains(command, want) {
				t.Errorf("Browser mode command must contain %q, got %q", want, command)
			}
		}
		command = commandForInstall("linux", self, home, "v1.2.0", nil, filepath.EvalSymlinks).Command
		if !strings.HasPrefix(command, "xdg-open ") {
			t.Errorf("legacy Linux desktop command could switch package types: %q", command)
		}
	})
	t.Run("unknown installs", func(t *testing.T) {
		for system, opener := range map[string]string{"windows": "Start-Process", "darwin": "open", "linux": "xdg-open"} {
			guide := commandForInstall(system, "", "", "v1.2.0", nil, filepath.EvalSymlinks)
			want := opener + " 'https://github.com/lukebrown14-code/rolecall/releases/tag/v1.2.0'"
			if guide.Command != want || !strings.Contains(guide.Unknown, "could not tell how this copy was installed") {
				t.Errorf("%s must open the release page and explain the unknown install, got %+v", system, guide)
			}
		}
	})
}

func TestMacUpdateDoesNotInstallFromATemporaryBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("macOS install paths use POSIX separators")
	}
	home := t.TempDir()
	for _, executable := range []string{
		"/Volumes/Rolecall/Rolecall.app/Contents/MacOS/rolecall",
		"/Volumes/Rolecall.app/Contents/MacOS/rolecall",
		"/private/var/folders/example/AppTranslocation/id/d/Rolecall.app/Contents/MacOS/rolecall",
		"/private/var/folders/example/AppTranslocation/Rolecall.app/Contents/MacOS/rolecall",
	} {
		command := commandForInstall("darwin", executable, home, "v1.2.0", nil, filepath.EvalSymlinks).Command
		if !strings.HasPrefix(command, "open ") {
			t.Errorf("temporary bundle got an install command: %q", command)
		}
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "other-rolecall")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(bin, "rolecall")); err != nil {
		t.Fatal(err)
	}
	command := commandForInstall("darwin", "/Applications/Rolecall.app/Contents/MacOS/rolecall", home, "v1.2.0", nil, filepath.EvalSymlinks).Command
	if !strings.HasPrefix(command, "open ") {
		t.Fatalf("command could replace another copy's link: %q", command)
	}
}

func TestUpdateCommandDoesNotReplaceSystemPackageWithScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux install paths use POSIX separators")
	}
	const self = "/usr/share/rolecall/rolecall"
	command := commandForInstall("linux", self, t.TempDir(), "v1.2.0", []debug.BuildSetting{{Key: "-tags", Value: "nogui"}}, func(link string) (string, error) {
		if link != "/usr/bin/rolecall" {
			t.Fatalf("unexpected CLI path %q", link)
		}
		return self, nil
	}).Command
	if !strings.HasPrefix(command, "xdg-open ") {
		t.Fatalf("system package got a script command: %q", command)
	}
}

// packageAnswers stands in for dpkg-query and pacman.
func packageAnswers(answers map[string]string) func(process.Job) process.CapturedResult {
	return func(job process.Job) process.CapturedResult {
		asked := strings.Join(append([]string{job.Name}, job.Args...), " ")
		if out, ok := answers[asked]; ok {
			return process.CapturedResult{Stdout: out}
		}
		return process.CapturedResult{Err: errors.New("not owned")}
	}
}

const (
	debPath   = "/opt/rolecall/rolecall"
	archPath  = "/usr/lib/rolecall/rolecall"
	debQuery  = "dpkg-query --search " + debPath
	archQuery = "pacman -Qqo " + archPath
)

func everyProgram(string) bool { return true }

func TestSystemPackagesGetTheirOwnUpdateCommand(t *testing.T) {
	answers := packageAnswers(map[string]string{debQuery: "rolecall: " + debPath + "\n", archQuery: "rolecall\n"})
	const script = "'https://raw.githubusercontent.com/lukebrown14-code/rolecall/v1.2.0/scripts/install.sh'"
	for _, tc := range []struct {
		name, executable string
		curl             bool
		want             string
	}{
		{"deb", debPath, true, "curl -fsSL " + script + " | ROLECALL_VERSION='v1.2.0' ROLECALL_UPDATE=deb sh"},
		{"Arch", archPath, true, "curl -fsSL " + script + " | ROLECALL_VERSION='v1.2.0' ROLECALL_UPDATE=arch sh"},
		{"deb without curl", debPath, false, "wget -nv -O - " + script + " | ROLECALL_VERSION='v1.2.0' ROLECALL_UPDATE=deb sh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onPath := func(name string) bool { return name == "wget" || tc.curl }
			guide, ok := commandForPackage("linux", tc.executable, "v1.2.0", answers, onPath)
			if !ok || guide.Command != tc.want || guide.Unknown != "" || !guide.Package {
				t.Fatalf("want %q, got %v %+v", tc.want, ok, guide)
			}
		})
	}
}

func TestPackageCommandNeedsThePackageManagersWord(t *testing.T) {
	owned := map[string]string{debQuery: "rolecall: " + debPath + "\n", archQuery: "rolecall\n"}
	for _, tc := range []struct {
		name, system, executable string
		answers                  map[string]string
	}{
		{"copied to the package folder by hand", "linux", debPath, nil},
		{"owned by another Debian package", "linux", debPath, map[string]string{debQuery: "rolecall-506: " + debPath + "\n"}},
		{"owned by another Arch package", "linux", archPath, map[string]string{archQuery: "rolecall-git\n"}},
		{"path of the other package type", "linux", debPath, map[string]string{archQuery: "rolecall\n"}},
		{"another path", "linux", "/home/owner" + debPath, owned},
		{"another system", "darwin", debPath, owned},
		{"deleted while running", "linux", "", owned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if guide, ok := commandForPackage(tc.system, tc.executable, "v1.2.0", packageAnswers(tc.answers), everyProgram); ok {
				t.Fatalf("unproved package got a command: %q", guide.Command)
			}
		})
	}
}

// A release's name comes from the internet, and the command is pasted into a terminal.
func TestNoCommandHoldsAnUncheckedTag(t *testing.T) {
	answers := packageAnswers(map[string]string{debQuery: "rolecall: " + debPath + "\n"})
	for _, tag := range []string{"", "1.2.0", "v1.2", "v1.2.0-rc.1", "v1.2.0+build", "v1.2.0/../main", "v1.2.0'; touch x; '", "v1.2.0\nrm", "v1.2.0\n"} {
		if guide, ok := commandForPackage("linux", debPath, tag, answers, everyProgram); ok {
			t.Errorf("tag %q reached a package command: %q", tag, guide.Command)
		}
		guide := commandForInstall("linux", "", t.TempDir(), tag, nil, filepath.EvalSymlinks)
		if want := "xdg-open 'https://github.com/lukebrown14-code/rolecall/releases'"; guide.Command != want {
			t.Errorf("tag %q must open the list of releases, got %q", tag, guide.Command)
		}
	}
}

func drawnCard(t *testing.T, guide updateGuide) string {
	t.Helper()
	a := &app{workspace: &store.Store{}, postToken: strings.Repeat("0", 64)}
	w := httptest.NewRecorder()
	draw(w, a.parse(), "update-card", updateCard{
		Release: releaseInfo{Tag: "v1.2.0", Notes: []releaseNote{makeReleaseNote("v1.2.0", "`code` in the notes", time.Time{}, false)}},
		Guide:   guide, Backup: "/settings/backup-and-export",
	})
	if w.Code != 200 {
		t.Fatalf("card status %d: %s", w.Code, w.Body)
	}
	return w.Body.String()
}

func TestUpdateCardSaysWhatToDoBeforeTheCommand(t *testing.T) {
	guide, ok := commandForPackage("linux", debPath, "v1.2.0", packageAnswers(map[string]string{debQuery: "rolecall: " + debPath + "\n"}), everyProgram)
	if !ok {
		t.Fatal("no package command")
	}
	card := drawnCard(t, guide)
	steps, command, found := strings.Cut(card, "<code>")
	if !found {
		t.Fatalf("card has no command: %s", card)
	}
	last := 0
	for _, want := range []string{`Save a backup in <a href="/settings/backup-and-export">`, "Copy the command", "Close Rolecall", "Close any AI client", "administrator password"} {
		at := strings.Index(steps[last:], want)
		if at < 0 {
			t.Fatalf("the steps above the command must say %q, in order: %s", want, steps)
		}
		last += at
	}
	// Copy takes the text of the card's only <code>, so nothing else may be in one.
	shown, rest, _ := strings.Cut(command, "</code>")
	if html.UnescapeString(shown) != guide.Command || strings.Contains(rest, "<code") || !strings.Contains(rest, "data-update-copy>Copy</button>") {
		t.Errorf("shown command %q, want %q alone with a Copy button", html.UnescapeString(shown), guide.Command)
	}
	for _, forbidden := range []string{"Install and restart", "/updates/install"} {
		if strings.Contains(card, forbidden) {
			t.Errorf("card offers %q", forbidden)
		}
	}
}

func TestUnknownInstallGetsTheReleasePageAlone(t *testing.T) {
	card := drawnCard(t, commandForInstall("linux", "/home/owner/rolecall", "/home/owner", "v1.2.0", nil, filepath.EvalSymlinks))
	if !strings.Contains(card, "could not tell how this copy was installed") || !strings.Contains(card, "releases/tag/v1.2.0") ||
		strings.Contains(card, "administrator password") || strings.Contains(card, "install.sh") {
		t.Fatalf("unknown install must open the release page only: %s", card)
	}
}
