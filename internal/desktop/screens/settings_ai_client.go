package screens

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	agentsSkillDir = ".agents"
	opencodeClient = "opencode"
)

var aiClients = []struct {
	id, name, add, skillDir string
}{
	{"claude", "Claude Code", "claude mcp add --scope user rolecall -- rolecall mcp --dir ", ".claude"},
	{"codex", "Codex", "codex mcp add rolecall -- rolecall mcp --dir ", agentsSkillDir},
	{"gemini", "Gemini CLI", "gemini mcp add --scope user rolecall rolecall mcp -- --dir ", agentsSkillDir},
	{opencodeClient, opencodeClient, "opencode mcp add rolecall --global -- rolecall mcp --dir ", agentsSkillDir},
}

type connectAIView struct {
	Clients          []deskLink
	Shell, Workspace string
	MCP, Skill       string
	SkillDir, Config string
	OnPath           bool
	// Fallback is set when no command is safe for this Workspace's path on Windows: the
	// Owner adds the server through the client's settings file instead. GuideURL is the
	// guide section that gives the entries to write.
	Fallback         bool
	GuideURL         string
	Claude, OpenCode bool
	StatusURL        string
	Last             *store.ClientConnection
}

func (v connectAIView) ConnectedAt() string {
	return v.Last.At.Local().Format("2 Jan 2006, 15:04 MST")
}

func (v connectAIView) ISOTime() string { return v.Last.At.Format(time.RFC3339) }

func (a *app) connectAIPage(id string, read *settingsRead) (*connectAIView, error) {
	chosen := aiClients[0]
	for _, client := range aiClients {
		if client.id == id {
			chosen = client
			break
		}
	}
	workspace, err := filepath.Abs(a.workspace.Root())
	if err != nil {
		return nil, err
	}
	windows := runtime.GOOS == windowsOS
	v := &connectAIView{
		Shell:     "a terminal",
		Workspace: workspace,
		Claude:    chosen.id == "claude",
		OpenCode:  chosen.id == opencodeClient,
		StatusURL: a.addressOf(settingsScreen.Path, paramPage, pageConnectAI, paramClient, chosen.id),
		Config:    a.setup.ConfigPath,
	}
	if windows {
		v.Shell = "PowerShell"
	}
	for _, client := range aiClients {
		v.Clients = append(v.Clients, deskLink{
			Name: client.name, Href: a.addressOf(settingsScreen.Path, paramPage, pageConnectAI, paramClient, client.id),
			Current: client.id == chosen.id,
		})
	}
	if a.lookup == nil {
		v.OnPath = process.OnPath("rolecall")
	} else {
		path, err := a.lookup("rolecall")
		v.OnPath = err == nil && path != ""
	}
	if windows && !windowsPathSafe(v.Workspace) {
		v.Fallback = true
		v.GuideURL = fallbackGuideURL
	} else {
		v.MCP = addMCPCommand(chosen.add, v.Workspace, windows)
	}
	plugin := a.setup.Plugin
	if a.machine != nil && read.cfgErr == nil {
		plugin = read.cfg.Plugin
	}
	v.SkillDir = "~/" + chosen.skillDir + "/skills"
	if skill := installedSkill(plugin); skill != "" {
		v.Skill = installSkillCommand(chosen.skillDir, skill, windows)
	}
	if last, ok := a.workspace.LastClientConnection(); ok {
		v.Last = &last
	}
	return v, nil
}

func installedSkill(plugin string) string {
	if plugin == "" {
		return ""
	}
	skill, err := filepath.Abs(filepath.Join(plugin, "skills", "rolecall"))
	if err != nil {
		return ""
	}
	info, err := os.Stat(filepath.Join(skill, "SKILL.md"))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return skill
}

func installSkillCommand(dir, skill string, windows bool) string {
	target := "$HOME/" + dir + "/skills"
	source := shellPath(skill, windows)
	if windows {
		return `$skills = "` + target + `"` + "\n" +
			"New-Item -ItemType Directory -Force -Path $skills | Out-Null\n" +
			`New-Item -ItemType Junction -Path "$skills/rolecall" -Target ` + source
	}
	return `mkdir -p "` + target + `" && ln -s ` + source + ` "` + target + `"`
}

// shellPath quotes one literal argument for a POSIX shell, fish or PowerShell.
func shellPath(path string, windows bool) string {
	if windows {
		return "'" + strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛").Replace(path) + "'"
	}
	return "'" + strings.NewReplacer(`\`, `'\\'`, `'`, `'\''`).Replace(path) + "'"
}

// noCurrentDirectoryEnv tells cmd.exe and CreateProcess not to search the current folder for
// programs. Without it, a downloaded project's own claude.exe, claude.cmd or node.exe there would
// run before the client on PATH.
const noCurrentDirectoryEnv = "NoDefaultCurrentDirectoryInExePath"

// fallbackGuideURL is the guide section for a path that cannot go in a Windows command.
const fallbackGuideURL = doctor.HarnessDocsURL + "#when-a-path-cannot-go-in-a-command"

// windowsPathSafe reports whether a Workspace path can sit in the Windows command. cmd.exe
// expands %name% even inside double quotes, and a trailing backslash would escape the closing
// quote. Windows file names cannot hold a double quote, so those need no check.
func windowsPathSafe(path string) bool {
	return !strings.Contains(path, "%") && !strings.HasSuffix(path, `\`)
}

// addMCPCommand is the command that adds the server. On Windows it runs the client through
// cmd.exe, which finds the client's .exe or .cmd and never a PowerShell .ps1 script, so the
// Owner's execution policy does not matter. The current folder is not searched: cmd.exe sets that
// for itself, so it ends with the command and the Owner's own window is unchanged. /v:off keeps
// cmd.exe from reading `!` as a variable. /d skips AutoRun. `--%` makes PowerShell pass the rest
// of the line on unchanged, so the quotes reach cmd.exe as written. Callers check
// windowsPathSafe first.
func addMCPCommand(prefix, workspace string, windows bool) string {
	if windows {
		return "cmd /d /v:off /c --% set " + noCurrentDirectoryEnv + "=1& " + prefix + `"` + workspace + `"`
	}
	return prefix + shellPath(workspace, windows)
}
