package screens

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// The stand-in client is a copy of this test binary, named as the client is. It records its
// arguments only when both variables are set and its own file name is the client's name, so
// no other test run is affected.
const (
	recordFileEnv = "ROLECALL_TEST_CLIENT_ARGS"
	recordNameEnv = "ROLECALL_TEST_CLIENT_NAME"
	trapMarker    = "ps1-ran.txt"
)

func init() {
	file, name := os.Getenv(recordFileEnv), os.Getenv(recordNameEnv)
	if file == "" || name == "" || strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != name {
		return
	}
	data, err := json.Marshal(os.Args[1:])
	if err == nil {
		err = os.WriteFile(file, data, 0o600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// specialWorkspace holds every character the command must carry: spaces, an apostrophe,
// parentheses, an ampersand, non-English letters and cmd.exe's caret and exclamation mark.
// A percent sign is not here, because cmd.exe expands it even inside quotes.
const specialWorkspace = `C:\Fictional Workspace's (&) Résumé 求人 ^!`

// trapScript writes trapMarker and fails. It stands beside each client, so a run that picks
// up a PowerShell script is caught by the missing-marker check and by the failed command.
const trapScript = "New-Item -ItemType File -Force -Path (Join-Path $PSScriptRoot '" + trapMarker + "') | Out-Null\r\nexit 1\r\n"

type shell struct{ name, exe string }

// shells are the PowerShells a Windows Owner may have: Windows PowerShell 5.1 always, and
// pwsh when it is installed.
func shells(t *testing.T) []shell {
	t.Helper()
	found := []shell{{"powershell", "powershell"}}
	if exe, err := exec.LookPath("pwsh"); err == nil {
		found = append(found, shell{"pwsh", exe})
	} else {
		t.Log("pwsh is not installed; testing Windows PowerShell only")
	}
	return found
}

// runShell runs script in sh under the Restricted execution policy, which refuses every .ps1
// script. The script is passed base64-encoded so no quoting reaches the command line.
func runShell(t *testing.T, sh shell, script string) ([]byte, error) {
	t.Helper()
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	return exec.CommandContext(t.Context(), sh.exe, "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Restricted", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)).CombinedOutput()
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

// standIns makes the client named id in two folders: exeDir holds its .exe, and cmdDir holds a
// .cmd that runs that .exe with the arguments it is given. Both folders hold a failing .ps1.
func standIns(t *testing.T, id string) (exeDir, cmdDir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	exeDir, cmdDir = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(exeDir, id+".exe"), data, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, cmdDir, id+".cmd", "@\""+filepath.Join(exeDir, id+".exe")+"\" %*\r\n")
	writeFile(t, exeDir, id+".ps1", trapScript)
	writeFile(t, cmdDir, id+".ps1", trapScript)
	return exeDir, cmdDir
}

// checkNoTrap fails the test if a failing .ps1 stand-in was run in dir.
func checkNoTrap(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, trapMarker)); err == nil {
		t.Errorf("a PowerShell script stand-in ran in %s; the command must reach the client through cmd.exe", dir)
	}
}

// runClientCommand runs script in sh with a stand-in client first on PATH. It returns the
// arguments the client received, failing with the output if the command did not finish.
func runClientCommand(t *testing.T, sh shell, id, pathDir, script string) []string {
	t.Helper()
	received := filepath.Join(t.TempDir(), "args.json")
	t.Setenv(recordFileEnv, received)
	t.Setenv(recordNameEnv, id)
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := runShell(t, sh, script)
	if err != nil {
		t.Fatalf("%s failed: %v\ncommand: %s\n%s", sh.name, err, script, out)
	}
	data, err := os.ReadFile(received)
	if err != nil {
		t.Fatalf("%s: the client received no arguments (%v)\ncommand: %s\n%s", sh.name, err, script, out)
	}
	var got []string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%s: arguments %q: %v", sh.name, data, err)
	}
	return got
}

// expectedAddArgs is the argument list each client must receive for workspace.
func expectedAddArgs(id, workspace string) []string {
	switch id {
	case "claude":
		return []string{"mcp", "add", "--scope", "user", "rolecall", "--", "rolecall", "mcp", "--dir", workspace}
	case "codex":
		return []string{"mcp", "add", "rolecall", "--", "rolecall", "mcp", "--dir", workspace}
	case "gemini":
		return []string{"mcp", "add", "--scope", "user", "rolecall", "rolecall", "mcp", "--", "--dir", workspace}
	case "opencode":
		return []string{"mcp", "add", "rolecall", "--global", "--", "rolecall", "mcp", "--dir", workspace}
	}
	return nil
}

// The add command Settings shows reaches each client, through each launcher and PowerShell
// version, with its separator and Workspace path intact and no PowerShell script run.
func TestWindowsSetupCommandsReachEachClient(t *testing.T) {
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			if expectedAddArgs(client.id, "x") == nil {
				t.Fatalf("no expected arguments for %s", client.id)
			}
			exeDir, cmdDir := standIns(t, client.id)
			for _, sh := range shells(t) {
				for _, launcher := range []struct{ name, dir string }{{"exe", exeDir}, {"cmd", cmdDir}} {
					for _, workspace := range []string{`C:\Rolecall Files\Workspace`, specialWorkspace} {
						t.Run(sh.name+"/"+launcher.name+"/"+workspace, func(t *testing.T) {
							if !windowsPathSafe(workspace) {
								t.Fatalf("%q is not a path the command can carry", workspace)
							}
							command := addMCPCommand(client.add, workspace, true)
							got := runClientCommand(t, sh, client.id, launcher.dir, command)
							want := expectedAddArgs(client.id, workspace)
							if !slices.Equal(got, want) {
								t.Errorf("client received %q, want %q\ncommand: %s", got, want, command)
							}
							checkNoTrap(t, exeDir)
							checkNoTrap(t, cmdDir)
						})
					}
				}
			}
		})
	}
}

// The commands in docs/harnesses.md are the ones Settings shows, so an Owner who copies the guide
// runs what the app would show. The guide's literal lines are run as written.
func TestWindowsGuideCommandsAreTheSettingsCommands(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "harnesses.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(guide)
	const guidePath = `C:\Rolecall Files\Workspace`
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			command := addMCPCommand(client.add, guidePath, true)
			if !strings.Contains(text, "\n"+command+"\n") {
				t.Fatalf("docs/harnesses.md has no line %q", command)
			}
			exeDir, _ := standIns(t, client.id)
			for _, sh := range shells(t) {
				got := runClientCommand(t, sh, client.id, exeDir, command)
				if want := expectedAddArgs(client.id, guidePath); !slices.Equal(got, want) {
					t.Errorf("%s: client received %q, want %q", sh.name, got, want)
				}
			}
		})
	}
}

// The skill links with the Owner's home folder as $HOME, for Claude Code's folder and the
// shared one, with a Plugin folder whose name holds the special characters.
func TestWindowsSkillCommandLinksThePluginSkill(t *testing.T) {
	for _, dir := range []string{".claude", ".agents"} {
		t.Run(dir, func(t *testing.T) {
			for _, sh := range shells(t) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				skill := filepath.Join(t.TempDir(), "Plugin's (&) Résumé 求人", "skills", "rolecall")
				if err := os.MkdirAll(skill, 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, skill, "SKILL.md", "---\nname: rolecall\n---\n")

				if out, err := runShell(t, sh, installSkillCommand(dir, skill, true)); err != nil {
					t.Fatalf("%s: %v\n%s", sh.name, err, out)
				}
				if _, err := os.Stat(filepath.Join(home, dir, "skills", "rolecall", "SKILL.md")); err != nil {
					t.Errorf("%s: the skill is not reachable through the junction: %v", sh.name, err)
				}
			}
		})
	}
}

// The skill snippet in docs/harnesses.md runs as written, with the Plugin path filled in.
func TestWindowsGuideSkillSnippetRuns(t *testing.T) {
	guide, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "harnesses.md"))
	if err != nil {
		t.Fatal(err)
	}
	var snippet string
	for _, block := range powershellBlocks(string(guide)) {
		if strings.Contains(block, "Junction") {
			snippet = block
		}
	}
	const placeholder = `'C:\path\to\Plugin\skills\rolecall'`
	if !strings.Contains(snippet, placeholder) {
		t.Fatalf("the guide's skill snippet has no %s placeholder:\n%s", placeholder, snippet)
	}
	for _, sh := range shells(t) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		skill := filepath.Join(t.TempDir(), "Plugin's (&) Résumé 求人", "skills", "rolecall")
		if err := os.MkdirAll(skill, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, skill, "SKILL.md", "---\nname: rolecall\n---\n")
		script := strings.Replace(snippet, placeholder, shellPath(skill, true), 1)
		if out, err := runShell(t, sh, script); err != nil {
			t.Fatalf("%s: %v\ncommand: %s\n%s", sh.name, err, script, out)
		}
		if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "rolecall", "SKILL.md")); err != nil {
			t.Errorf("%s: the guide's snippet did not link the skill: %v", sh.name, err)
		}
	}
}

// powershellBlocks returns the body of each ```powershell fence in a Markdown document.
func powershellBlocks(markdown string) []string {
	var blocks []string
	var current []string
	in := false
	for _, line := range strings.Split(markdown, "\n") {
		switch {
		case !in && line == "```powershell":
			in = true
			current = nil
		case in && line == "```":
			in = false
			blocks = append(blocks, strings.Join(current, "\n"))
		case in:
			current = append(current, line)
		}
	}
	return blocks
}

// Paths the command cannot carry fall back to the settings file: a percent sign and a trailing
// backslash. Every other path in specialWorkspace is accepted.
func TestWindowsPathsThatCannotGoInACommandFallBack(t *testing.T) {
	for _, path := range []string{`C:\Fictional %USERNAME%`, `C:\Fictional\`} {
		if windowsPathSafe(path) {
			t.Errorf("windowsPathSafe(%q) = true; the command would not carry it", path)
		}
	}
	if !windowsPathSafe(specialWorkspace) {
		t.Errorf("windowsPathSafe(%q) = false; the command must carry it", specialWorkspace)
	}
}
