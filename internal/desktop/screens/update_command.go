package screens

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

const (
	releasePage = "https://github.com/lukebrown14-code/rolecall/releases"
	macOS       = "darwin"
	windowsOS   = "windows"
	linuxOS     = "linux"

	anyTerminal = "a terminal"

	packageQueryTimeout = 5 * time.Second
)

// commandTag is the only release name that goes into a command: a finished version, with no
// character that a shell or a web address could read as anything else.
var commandTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// updateGuide is the command for this copy of Rolecall, and what the card says beside it.
type updateGuide struct {
	Command  string
	Terminal string // what the Owner pastes it into
	Package  bool   // a system package, which needs the administrator password
	Unknown  string // why Command only opens the release page, empty when it installs
}

// A systemPackage is one the install script can update. Rolecall runs from executable, and
// query makes the package manager say that the file is its own by printing owned.
type systemPackage struct {
	kind, executable, owned string
	query                   process.Job
}

var systemPackages = []systemPackage{
	{
		kind: "deb", executable: "/opt/rolecall/rolecall", owned: "rolecall: /opt/rolecall/rolecall",
		query: process.Job{Name: "dpkg-query", Args: []string{"--search", "/opt/rolecall/rolecall"}, Env: []string{"LC_ALL=C"}},
	},
	{
		kind: "arch", executable: "/usr/lib/rolecall/rolecall", owned: "rolecall",
		query: process.Job{Name: "pacman", Args: []string{"-Qqo", "/usr/lib/rolecall/rolecall"}, Env: []string{"LC_ALL=C"}},
	},
}

// commandForPackage is the command for a copy that a package manager installed. A folder alone
// proves nothing, so anything the package manager does not claim is not ok.
func commandForPackage(system, executable, tag string, ask func(process.Job) process.CapturedResult, onPath func(string) bool) (guide updateGuide, ok bool) {
	if system != linuxOS || !commandTag.MatchString(tag) {
		return updateGuide{}, false
	}
	i := slices.IndexFunc(systemPackages, func(p systemPackage) bool { return p.executable == executable })
	if i < 0 {
		return updateGuide{}, false
	}
	p := systemPackages[i]
	if answer := ask(p.query); answer.Err != nil || strings.TrimSpace(answer.Stdout) != p.owned {
		return updateGuide{}, false
	}
	// Debian and Ubuntu desktops come with wget and not always with curl.
	download := "curl -fsSL"
	if !onPath("curl") && onPath("wget") {
		download = "wget -nv -O -"
	}
	return updateGuide{
		Command: download + " " + shellQuote(installScript(tag)) + " | ROLECALL_VERSION=" + shellQuote(tag) +
			" ROLECALL_UPDATE=" + p.kind + " sh",
		Terminal: anyTerminal, Package: true,
	}, true
}

func installScript(tag string) string {
	return "https://raw.githubusercontent.com/lukebrown14-code/rolecall/" + tag + "/scripts/install.sh"
}

func updateCommand(ctx context.Context, tag string) updateGuide {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	ask := func(job process.Job) process.CapturedResult { return process.Capture(ctx, packageQueryTimeout, job) }
	if guide, ok := commandForPackage(runtime.GOOS, self, tag, ask, process.OnPath); ok {
		return guide
	}
	home, _ := os.UserHomeDir()
	var settings []debug.BuildSetting
	if build, ok := debug.ReadBuildInfo(); ok {
		settings = build.Settings
	}
	return commandForInstall(runtime.GOOS, self, home, tag, settings, filepath.EvalSymlinks)
}

func commandForInstall(system, executable, home, tag string, buildSettings []debug.BuildSetting, resolveLink func(string) (string, error)) updateGuide {
	linkCommand, terminal := "xdg-open", anyTerminal
	switch system {
	case macOS:
		linkCommand, terminal = "open", "Terminal"
	case windowsOS:
		linkCommand, terminal = "Start-Process", "PowerShell"
	}
	page := releasePage
	if commandTag.MatchString(tag) {
		page += "/tag/" + tag
	}
	unknown := updateGuide{
		Command:  linkCommand + " " + shellQuote(page),
		Terminal: terminal,
		Unknown: "Rolecall could not tell how this copy was installed. Run this command in " + terminal +
			" to open the release page, then choose the same kind of install you use today.",
	}

	if (system != macOS && system != linuxOS) || !filepath.IsAbs(home) || !commandTag.MatchString(tag) {
		return unknown
	}
	prefix := filepath.Join(home, ".local")
	appDir := ""
	variant := "desktop"
	switch {
	case system == macOS && strings.HasSuffix(executable, "/Rolecall.app/Contents/MacOS/rolecall"):
		appDir = strings.TrimSuffix(executable, "/Rolecall.app/Contents/MacOS/rolecall")
		link, err := resolveLink(filepath.Join(prefix, "bin", "rolecall"))
		// Keep an existing link to another copy, including a broken link.
		if err != nil {
			_, err = os.Lstat(filepath.Join(prefix, "bin", "rolecall"))
		}
		if !filepath.IsAbs(appDir) || strings.HasPrefix(executable, "/Volumes/") || strings.Contains(executable, "/AppTranslocation/") || (link != executable && !os.IsNotExist(err)) {
			return unknown
		}
	case strings.HasSuffix(executable, "/share/rolecall/rolecall"):
		prefix = strings.TrimSuffix(executable, "/share/rolecall/rolecall")
		link, err := resolveLink(filepath.Join(prefix, "bin", "rolecall"))
		if err != nil || link != executable || prefix == "/usr" || prefix == "" {
			return unknown
		}
		if noGUIBuild(buildSettings) {
			variant = "nogui"
		} else if system != linuxOS || !strings.HasPrefix(strings.TrimPrefix(tag, "v"), "0.") {
			// The V1 script can switch older Linux desktop installs to a system package.
			return unknown
		}
	default:
		return unknown
	}

	command := "curl -fsSL " + shellQuote(installScript(tag)) + " | ROLECALL_VERSION=" + shellQuote(tag) +
		" ROLECALL_VARIANT=" + variant + " ROLECALL_PREFIX=" + shellQuote(prefix)
	if appDir != "" {
		command += " ROLECALL_APP_DIR=" + shellQuote(appDir)
	}
	return updateGuide{Command: command + " sh", Terminal: terminal}
}

func noGUIBuild(settings []debug.BuildSetting) bool {
	for _, setting := range settings {
		if setting.Key == "-tags" {
			return slices.Contains(strings.FieldsFunc(setting.Value, func(r rune) bool { return r == ',' || r == ' ' }), "nogui")
		}
	}
	return false
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "'\"'\"'") + "'"
}
