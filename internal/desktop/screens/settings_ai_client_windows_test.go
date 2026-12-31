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
	"testing"
	"unicode/utf16"
)

// argsFileEnv names the file where a stand-in client writes the arguments it received.
const argsFileEnv = "ROLECALL_TEST_CLIENT_ARGS"

// The stand-in client is this test binary. A PowerShell script on PATH passes its arguments on
// the way npm's launcher does, and the binary writes them to argsFileEnv's file.
func init() {
	file := os.Getenv(argsFileEnv)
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

// runPowerShell runs script in PowerShell, as Settings tells a Windows Owner to, and fails the test on an error.
func runPowerShell(t *testing.T, script string) {
	t.Helper()
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	out, err := exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)).CombinedOutput()
	if err != nil {
		t.Fatalf("PowerShell: %v\n%s", err, out)
	}
}

// The add command Settings shows for each client, run as the Owner would run it in PowerShell,
// reaches the client with its arguments as written: the separator and the Workspace path intact.
func TestWindowsSetupCommandsReachEachClient(t *testing.T) {
	const workspace = `C:\Fictional Workspace's files`
	want := map[string][]string{
		"claude":   {"mcp", "add", "--scope", "user", "rolecall", "--", "rolecall", "mcp", "--dir", workspace},
		"codex":    {"mcp", "add", "rolecall", "--", "rolecall", "mcp", "--dir", workspace},
		"gemini":   {"mcp", "add", "--scope", "user", "rolecall", "rolecall", "mcp", "--", "--dir", workspace},
		"opencode": {"mcp", "add", "rolecall", "--global", "--", "rolecall", "mcp", "--dir", workspace},
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			expected, ok := want[client.id]
			if !ok {
				t.Fatalf("no expected arguments for %s", client.id)
			}
			dir := t.TempDir()
			shim := filepath.Join(dir, client.id+".ps1")
			if err := os.WriteFile(shim, []byte("& "+shellPath(self, true)+" $args\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			received := filepath.Join(dir, "args.json")
			t.Setenv(argsFileEnv, received)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			runPowerShell(t, addMCPCommand(client.add, workspace, true))

			data, err := os.ReadFile(received)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatalf("arguments %q: %v", data, err)
			}
			if !slices.Equal(got, expected) {
				t.Errorf("client received %q, want %q", got, expected)
			}
		})
	}
}

// The skill command Settings shows makes a junction that reads the Plugin's skill, with the
// Owner's home folder as PowerShell's $HOME.
func TestWindowsSkillCommandLinksThePluginSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	skill := filepath.Join(t.TempDir(), "Plugin", "skills", "rolecall")
	if err := os.MkdirAll(skill, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: rolecall\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runPowerShell(t, installSkillCommand(".claude", skill, true))

	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "rolecall", "SKILL.md")); err != nil {
		t.Fatalf("the skill is not reachable through the junction: %v", err)
	}
}
