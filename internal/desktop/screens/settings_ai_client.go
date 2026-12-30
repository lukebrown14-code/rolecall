package screens

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const agentsSkillDir = ".agents"

var aiClients = []struct {
	id, name, add, skillDir string
}{
	{"claude", "Claude Code", "claude mcp add --scope user rolecall -- rolecall mcp --dir ", ".claude"},
	{"codex", "Codex", "codex mcp add rolecall -- rolecall mcp --dir ", agentsSkillDir},
	{"gemini", "Gemini CLI", "gemini mcp add --scope user rolecall rolecall mcp -- --dir ", agentsSkillDir},
	{"opencode", "opencode", "opencode mcp add rolecall --global -- rolecall mcp --dir ", agentsSkillDir},
}

type connectAIView struct {
	Clients          []deskLink
	Shell, Workspace string
	MCP, Skill       string
	SkillDir, Config string
	OnPath           bool
	StatusURL        string
	Last             *store.ClientConnection
}

func (v connectAIView) ConnectedAt() string {
	return v.Last.At.Local().Format("2 Jan 2006, 15:04 MST")
}

func (v connectAIView) ISOTime() string { return v.Last.At.Format(time.RFC3339) }

func (a *app) connectAIPage(id string, read *settingsRead) *connectAIView {
	chosen := aiClients[0]
	for _, client := range aiClients {
		if client.id == id {
			chosen = client
			break
		}
	}
	windows := runtime.GOOS == "windows"
	v := &connectAIView{
		Shell:     "a terminal",
		Workspace: a.workspace.Root(),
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
	v.MCP = chosen.add + shellPath(v.Workspace, windows)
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
	return v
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

// shellPath quotes one literal argument for a POSIX shell or PowerShell.
func shellPath(path string, windows bool) string {
	if windows {
		return "'" + strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’").Replace(path) + "'"
	}
	return "'" + strings.ReplaceAll(path, "'", "'\"'\"'") + "'"
}
