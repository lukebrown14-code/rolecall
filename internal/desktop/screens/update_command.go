package screens

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
)

const (
	releaseRepository = "https://github.com/lukebrown14-code/rolecall/releases/tag/"
	macOS             = "darwin"
	windowsOS         = "windows"
)

func updateCommand(tag string) (command, instructions string) {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	home, _ := os.UserHomeDir()
	var settings []debug.BuildSetting
	if build, ok := debug.ReadBuildInfo(); ok {
		settings = build.Settings
	}
	return commandForInstall(runtime.GOOS, self, home, tag, settings, filepath.EvalSymlinks)
}

func commandForInstall(system, executable, home, tag string, buildSettings []debug.BuildSetting, resolveLink func(string) (string, error)) (string, string) {
	linkCommand, terminal := "xdg-open", "a terminal"
	switch system {
	case macOS:
		linkCommand, terminal = "open", "Terminal"
	case windowsOS:
		linkCommand, terminal = "Start-Process", "PowerShell"
	}
	fallback := linkCommand + " " + shellQuote(releaseRepository+tag)
	unknown := "Rolecall could not tell how this copy was installed. Run this command in " + terminal +
		" to open the release page, then choose the same kind of install you use today."

	if (system != macOS && system != "linux") || !filepath.IsAbs(home) {
		return fallback, unknown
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
			return fallback, unknown
		}
	case strings.HasSuffix(executable, "/share/rolecall/rolecall"):
		prefix = strings.TrimSuffix(executable, "/share/rolecall/rolecall")
		link, err := resolveLink(filepath.Join(prefix, "bin", "rolecall"))
		if err != nil || link != executable || prefix == "/usr" || prefix == "" {
			return fallback, unknown
		}
		if noGUIBuild(buildSettings) {
			variant = "nogui"
		} else if system != "linux" || !strings.HasPrefix(strings.TrimPrefix(tag, "v"), "0.") {
			// The V1 script can switch older Linux desktop installs to a system package.
			return fallback, unknown
		}
	default:
		return fallback, unknown
	}

	script := "https://raw.githubusercontent.com/lukebrown14-code/rolecall/" + tag + "/scripts/install.sh"
	command := "curl -fsSL " + shellQuote(script) + " | ROLECALL_VERSION=" + shellQuote(tag) +
		" ROLECALL_VARIANT=" + variant + " ROLECALL_PREFIX=" + shellQuote(prefix)
	if appDir != "" {
		command += " ROLECALL_APP_DIR=" + shellQuote(appDir)
	}
	return command + " sh", "Copy this command, close Rolecall, then paste it into " + terminal + "."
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
