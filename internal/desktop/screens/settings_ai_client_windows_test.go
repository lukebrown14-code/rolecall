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

// One copy of this test binary plays four roles, chosen by where it runs and what it is named:
//
//   - A stand-in for a program named claude, codex, gemini, opencode or node records its arguments
//     to the file in recordFileEnv. That needs the file set and a name in standInNames.
//   - A copy with a file named trapFile beside it writes ran-<name>.txt and fails. A test
//     that finds one has run a program from the current folder. Paths are not compared: Windows
//     can give one folder a short name and a long one.
const (
	recordFileEnv = "ROLECALL_TEST_CLIENT_ARGS"
	trapFile      = "this-folder-is-a-trap"
	// setVariable is the part of the command that stops cmd.exe searching the current folder.
	setVariable = "set " + noCurrentDirectoryEnv + "=1& "
)

var standInNames = map[string]bool{"claude": true, "codex": true, "gemini": true, "opencode": true, "node": true}

func init() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	name := strings.TrimSuffix(filepath.Base(self), ".exe")
	if !standInNames[name] {
		return
	}
	dir := filepath.Dir(self)
	if _, err := os.Stat(filepath.Join(dir, trapFile)); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "ran-"+name+".txt"), nil, 0o600)
		os.Exit(1)
	}
	file := os.Getenv(recordFileEnv)
	if file == "" {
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
// parentheses, an ampersand, non-English letters, caret and exclamation mark. A percent sign is
// not here, because cmd.exe expands it even inside quotes.
const specialWorkspace = `C:\Fictional Workspace's (&) Résumé 求人 ^!`

type shell struct{ name, exe string }

// shells are the PowerShells a Windows Owner may have: Windows PowerShell 5.1 always, and pwsh.
// On GitHub Actions pwsh must be there, so its cases cannot quietly disappear.
func shells(t *testing.T) []shell {
	t.Helper()
	found := []shell{{"powershell", "powershell"}}
	if exe, err := exec.LookPath("pwsh"); err == nil {
		found = append(found, shell{"pwsh", exe})
	} else if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Fatal("pwsh is not installed on this CI runner, so the PowerShell 7 cases cannot run")
	} else {
		t.Log("pwsh is not installed; testing Windows PowerShell only")
	}
	return found
}

// runShell runs script in sh, from dir when it is set, under the Restricted execution policy.
// The script is base64-encoded so no quoting reaches the command line.
func runShell(t *testing.T, sh shell, dir, script string) ([]byte, error) {
	t.Helper()
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	cmd := exec.CommandContext(t.Context(), sh.exe, "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Restricted", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

// withoutTheVariable has the shell start without the variable, as an Owner's does: whatever runs the
// tests may have set it, and then the command's own setting would prove nothing.
func withoutTheVariable(t *testing.T) {
	t.Helper()
	t.Setenv(noCurrentDirectoryEnv, "")
	if err := os.Unsetenv(noCurrentDirectoryEnv); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func copyTestBinary(t *testing.T, to string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o700); err != nil {
		t.Fatal(err)
	}
}

// fixture is one client's stand-ins.
//   - exeDir holds the client's .exe and a node.exe, both recording.
//   - cmdDir holds an npm-style client .cmd that starts `node` by name, and nothing else.
//   - dir is the working directory, which the test's PowerShell runs from. It holds the traps
//     named: programs that each fail and leave a marker.
type fixture struct {
	id                  string
	exeDir, cmdDir, dir string
}

// npmStyleCmd starts node by name, as npm's global launcher does when no node.exe sits beside it.
const npmStyleCmd = "@ECHO off\r\nSETLOCAL\r\nIF EXIST \"%~dp0\\node.exe\" (SET \"_prog=%~dp0\\node.exe\") ELSE (SET \"_prog=node\")\r\n\"%_prog%\" \"%~dp0\\claude-cli.js\" %*\r\n"

func newFixture(t *testing.T, id string, traps ...string) fixture {
	t.Helper()
	f := fixture{id: id, exeDir: t.TempDir(), cmdDir: t.TempDir(), dir: t.TempDir()}
	copyTestBinary(t, filepath.Join(f.exeDir, id+".exe"))
	copyTestBinary(t, filepath.Join(f.exeDir, "node.exe"))
	writeFile(t, f.cmdDir, id+".cmd", npmStyleCmd)
	writeFile(t, f.cmdDir, "claude-cli.js", "")
	writeFile(t, f.dir, trapFile, "")
	for _, name := range traps {
		if name == id+".cmd" {
			writeFile(t, f.dir, name, "@ECHO off\r\n>\"%~dp0ran-"+name+".txt\" ECHO ran\r\nEXIT /B 1\r\n")
		} else {
			copyTestBinary(t, filepath.Join(f.dir, name))
		}
	}
	return f
}

// markers lists the ran-* files a trap left in the working directory.
func (f fixture) markers(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(f.dir, "ran-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// launch runs script in sh from the working directory, with the client's stand-ins on PATH:
// the .exe alone, or the npm-style .cmd first (its node.exe is found by name from exeDir).
// It returns the arguments the stand-in received, minus the npm script path when a .cmd ran.
// On a failure it reports the output and the command.
func (f fixture) launch(t *testing.T, sh shell, launcher, script string) (received []string, out []byte) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "args.json")
	pathDirs := f.exeDir
	if launcher == "cmd" {
		pathDirs = f.cmdDir + string(os.PathListSeparator) + f.exeDir
	}
	t.Setenv(recordFileEnv, file)
	withoutTheVariable(t)
	t.Setenv("PATH", pathDirs+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The command must succeed, and leave the Owner's window as it was.
	out, err := runShell(t, sh, f.dir, script+"\nif ($LASTEXITCODE -ne 0) { exit 8 }\nif (Test-Path Env:"+noCurrentDirectoryEnv+") { exit 9 }\n")
	data, readErr := os.ReadFile(file)
	if readErr != nil {
		t.Fatalf("%s/%s: the client received no arguments (%v; command failed: %v)\ncommand: %s\noutput: %s\nmarkers: %v",
			sh.name, launcher, readErr, err, script, out, f.markers(t))
	}
	if err != nil {
		t.Fatalf("%s/%s: %v (8: the command failed, 9: it left the variable set)\ncommand: %s\noutput: %s", sh.name, launcher, err, script, out)
	}
	if err := json.Unmarshal(data, &received); err != nil {
		t.Fatalf("%s/%s: arguments %q: %v", sh.name, launcher, data, err)
	}
	if launcher == "cmd" {
		if len(received) == 0 || !strings.HasSuffix(received[0], "claude-cli.js") {
			t.Fatalf("%s/cmd: node did not start the npm script first: %q", sh.name, received)
		}
		received = received[1:]
	}
	return received, out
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
// version, from a folder holding programs of the same names. The separator, the Workspace path
// and any `!` arrive intact, and no stand-in in the folder runs.
func TestWindowsSetupCommandsReachEachClient(t *testing.T) {
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			if expectedAddArgs(client.id, "x") == nil {
				t.Fatalf("no expected arguments for %s", client.id)
			}
			f := newFixture(t, client.id, client.id+".exe", client.id+".cmd", "node.exe")
			for _, sh := range shells(t) {
				for _, launcher := range []string{"exe", "cmd"} {
					for _, workspace := range []string{`C:\Rolecall Files\Workspace`, specialWorkspace} {
						t.Run(sh.name+"/"+launcher+"/"+workspace, func(t *testing.T) {
							if !windowsPathSafe(workspace) {
								t.Fatalf("%q is not a path the command can carry", workspace)
							}
							command := addMCPCommand(client.add, workspace, true)
							got, out := f.launch(t, sh, launcher, command)
							want := expectedAddArgs(client.id, workspace)
							if !slices.Equal(got, want) {
								t.Errorf("client received %q, want %q\ncommand: %s\noutput: %s", got, want, command, out)
							}
							if m := f.markers(t); len(m) > 0 {
								t.Errorf("a program in the current folder ran: %v\ncommand: %s", m, command)
							}
						})
					}
				}
			}
		})
	}
}

// Without the variable the current folder wins. These controls prove each trap works: the same
// command, minus the variable, must run the one program planted in the folder.
func TestWindowsWithoutTheVariableTheCurrentFolderWins(t *testing.T) {
	const workspace = `C:\Rolecall Files\Workspace`
	for _, client := range aiClients {
		whole := addMCPCommand(client.add, workspace, true)
		command := strings.Replace(whole, setVariable, "", 1)
		if command == whole {
			t.Fatal("the command does not set the variable, so the control cannot be built")
		}
		for _, trap := range []struct{ program, marker string }{
			{client.id + ".exe", "ran-" + client.id + ".txt"},
			{client.id + ".cmd", "ran-" + client.id + ".cmd.txt"},
			// The trusted npm-style .cmd on PATH starts, and then finds node in the folder.
			{"node.exe", "ran-node.txt"},
		} {
			for _, sh := range shells(t) {
				t.Run(client.id+"/"+trap.program+"/"+sh.name, func(t *testing.T) {
					f := newFixture(t, client.id, trap.program)
					t.Setenv(recordFileEnv, filepath.Join(t.TempDir(), "args.json"))
					withoutTheVariable(t)
					t.Setenv("PATH", strings.Join([]string{f.cmdDir, f.exeDir, os.Getenv("PATH")}, string(os.PathListSeparator)))
					out, err := runShell(t, sh, f.dir, command)
					if got, want := f.markers(t), []string{filepath.Join(f.dir, trap.marker)}; !slices.Equal(got, want) {
						t.Errorf("markers = %q, want %q; the trap cannot prove the variable works\ncommand: %s\nerror: %v\noutput: %s", got, want, command, err, out)
					}
				})
			}
		}
	}
}

// The commands in docs/harnesses.md are the ones Settings shows, so a copied guide command runs
// what the app would show.
func TestWindowsGuideCommandsAreTheSettingsCommands(t *testing.T) {
	guide := readGuide(t)
	const guidePath = `C:\Rolecall Files\Workspace`
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			command := addMCPCommand(client.add, guidePath, true)
			if !strings.Contains(guide, "\n"+command+"\n") {
				t.Fatalf("docs/harnesses.md has no line %q", command)
			}
			f := newFixture(t, client.id, client.id+".exe", client.id+".cmd", "node.exe")
			for _, sh := range shells(t) {
				for _, launcher := range []string{"exe", "cmd"} {
					got, out := f.launch(t, sh, launcher, command)
					if want := expectedAddArgs(client.id, guidePath); !slices.Equal(got, want) {
						t.Errorf("%s/%s: client received %q, want %q\noutput: %s", sh.name, launcher, got, want, out)
					}
				}
			}
		})
	}
}

// The skill links with the Owner's home folder as $HOME, for Claude Code's folder and the shared
// one, with a Plugin folder whose name holds the special characters.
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

				if out, err := runShell(t, sh, "", installSkillCommand(dir, skill, true)); err != nil {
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
	var snippet string
	for _, block := range powershellBlocks(readGuide(t)) {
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
		if out, err := runShell(t, sh, "", script); err != nil {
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
