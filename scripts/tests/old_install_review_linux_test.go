package scripts_test

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// One case for each way the review of #725 found to lose a file, or to leave an Owner or an AI
// client without a Rolecall that works.

// upgradeNogui publishes the build without a window as version, and installs it.
func (m *oldMachine) upgradeNogui(version string, settings ...string) (string, error) {
	m.t.Helper()
	files := m.noguiFiles(version)
	files[releasedList] = oldReleaseList(m.t)
	m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(m.t, files))
	return m.installV1(append([]string{"ROLECALL_VARIANT=nogui", "ROLECALL_VERSION=" + version}, settings...)...)
}

// noguiStarts are the installs that an update without a window can find.
var noguiStarts = map[string]func(*oldMachine){
	"over 0.x": func(m *oldMachine) { m.installOld("v0.11.2", smallRelease...) },
	"over V1": func(m *oldMachine) {
		if out, err := m.upgradeNogui("v0.999.0"); err != nil {
			m.t.Fatalf("first V1 install: %v\n%s", err, out)
		}
	},
}

// The check cannot see what is saved after it, so the update deletes the old folder file by file.
func TestOldInstallNoguiKeepsAFileSavedDuringTheSwap(t *testing.T) {
	t.Parallel()
	for name, start := range noguiStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			m.stub("mv", `case "$2" in */share/rolecall.previous) echo mine > "$1/notes.md" ;; esac
exec `+realTool(t, "mv")+` "$@"`)
			out, err := m.upgradeNogui(newVersion)
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			saved := m.program("") + ".previous/notes.md"
			if got, err := os.ReadFile(saved); err != nil || string(got) != "mine\n" {
				t.Fatalf("the saved file is gone: %q %v\n%s", got, err, out)
			}
			m.assertNamed(saved, out)
			if left, err := os.ReadDir(filepath.Dir(saved)); err != nil || len(left) != 1 {
				t.Errorf("want only the saved file left: %v %v\n%s", left, err, out)
			}
			m.assertNoguiWorks(out)
		})
	}
}

// The shell and the removal must read the prefix as the same folder.
func TestOldInstallNoguiRefusesAPrefixReadTwoWays(t *testing.T) {
	t.Parallel()
	for name, prefix := range map[string]string{
		"up after a link":     "HOME/link/../apps",
		"up":                  "HOME/Documents/../apps",
		"through a link":      "HOME/linked",
		"a folder below link": "HOME/linked/apps",
		"not full":            "apps",
		"a linked share":      "HOME/other",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			must(t, os.MkdirAll(m.disk("shared/x"), 0o755))
			link(t, m.disk("shared/x"), m.owner("link"))
			link(t, m.disk("shared"), m.owner("linked"))
			must(t, os.MkdirAll(m.owner("other"), 0o755))
			link(t, m.disk("shared"), m.owner("other/share"))
			write(t, m.disk("shared/apps/share/rolecall/notes.md"), "mine", 0o644)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion, "ROLECALL_PREFIX="+strings.Replace(prefix, "HOME", m.home, 1))
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
}

func TestOldInstallNoguiNeedsTheListOfAV1Release(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	write(t, m.program("notes.md"), "mine", 0o644)
	m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, m.noguiFiles(newVersion)))
	before := m.snapshot()
	out, err := m.installV1("ROLECALL_VARIANT=nogui")
	if err == nil {
		t.Errorf("want the install to stop\n%s", out)
	}
	m.assertSame(before, out)
}

// neverReleased are files that no list can make Rolecall's.
var neverReleased = []string{
	"notes.md", "config.toml", "rolecall.sqlite.bak", "jobs/example-co/cv.md", "plugin/config.toml",
	"plugin/templates/rolecall.sqlite-wal", "plugin/skills/workspace-backup-v5/cv.md", "plugin/mine/cv.md",
	"plugin/templates/config.toml", "plugin/skills/workspace.json",
}

func listLine(content, path string) string {
	return fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(content)), path)
}

// A list names only what a release can hold, whatever else it says.
func TestOldInstallKeepsWhatNoReleaseHolds(t *testing.T) {
	t.Parallel()
	for _, path := range neverReleased {
		t.Run("the package list names "+path, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			write(t, m.program(path), "mine", 0o644)
			write(t, m.packaged("opt/rolecall/"+releasedList), oldReleaseList(t)+listLine("mine", "v0.11.2/"+path), 0o644)
			out, err := m.installV1()
			if got, readErr := os.ReadFile(m.program(path)); readErr != nil || string(got) != "mine" {
				t.Errorf("%s is gone: %v %v\n%s", path, readErr, err, out)
			}
		})
		t.Run("the install note names "+path, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			noguiStarts["over V1"](m)
			write(t, m.program(path), "mine", 0o644)
			note, err := os.ReadFile(m.program("installed-files.txt"))
			must(t, err)
			write(t, m.program("installed-files.txt"), string(note)+listLine("mine", path), 0o644)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
}

// mounted says that something is mounted at each of paths.
func (m *oldMachine) mounted(paths ...string) {
	m.t.Helper()
	table := "20 1 8:1 / / rw - ext4 /dev/root rw\n"
	for i, path := range paths {
		escaped := strings.NewReplacer(`\`, `\134`, " ", `\040`).Replace(path)
		table += fmt.Sprintf("%d 20 8:1 /shared %s rw shared:1 - ext4 /dev/root rw\n", 30+i, escaped)
	}
	write(m.t, filepath.Join(m.steps, "mountinfo"), table, 0o644)
}

func TestOldInstallStaysWhenSomethingIsMountedThere(t *testing.T) {
	t.Parallel()
	mounts := map[string]func(*oldMachine) string{
		"the program folder": func(m *oldMachine) string { return m.program("") },
		"the Plugin":         func(m *oldMachine) string { return m.program("plugin") },
		"deep in the Plugin": func(m *oldMachine) string { return m.program("plugin/templates") },
		"a file":             func(m *oldMachine) string { return m.program("LICENSE") },
		"a leftover":         func(m *oldMachine) string { return m.program("") + ".previous/plugin" },
		"the launcher":       func(m *oldMachine) string { return m.launcher() },
	}
	for name, at := range mounts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newSmallOldInstall(t)
			path := at(m)
			m.mounted(path)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertNothingGoes(before, out, path)
		})
		t.Run(name+", without a window", func(t *testing.T) {
			t.Parallel()
			m := newSmallOldInstall(t)
			m.mounted(at(m))
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
	t.Run("what is mounted cannot be read", func(t *testing.T) {
		t.Parallel()
		m := newSmallOldInstall(t)
		must(t, os.Mkdir(filepath.Join(m.steps, "mountinfo"), 0o755))
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertNothingGoes(before, out, `(?i)mounted`)
	})
	t.Run("something is mounted elsewhere", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		m.mounted(m.home, m.owner(".local/share/rolecall-notes"), m.owner(".local/share"))
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertRemoved(before, out)
	})
}

// An update without a window as root cannot delete the old program, so it changes nothing.
func TestOldInstallNoguiNeverDeletesAsRoot(t *testing.T) {
	t.Parallel()
	for name, start := range noguiStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			write(t, filepath.Join(m.steps, "uid"), "0\n", 0o644)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
	t.Run("first install", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		write(t, filepath.Join(m.steps, "uid"), "0\n", 0o644)
		out, err := m.upgradeNogui(newVersion)
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertNoguiWorks(out)
		if strings.Contains(out, "removed") {
			t.Errorf("there was nothing to remove\n%s", out)
		}
	})
}

// Only the link and the launcher that a released script writes are the script's.
func TestOldInstallStaysForALinkOrLauncherThatNoScriptWrites(t *testing.T) {
	t.Parallel()
	relink := func(m *oldMachine, target string) string {
		must(m.t, os.Remove(m.command()))
		link(m.t, target, m.command())
		return m.command()
	}
	for name, change := range map[string]func(*oldMachine) string{
		"command goes up after a link": func(m *oldMachine) string {
			write(m.t, m.owner("Documents/tools/rolecall"), "#!/bin/sh\necho rolecall vmine\n", 0o755)
			must(m.t, os.Mkdir(m.owner("Documents/tools/sub"), 0o755))
			link(m.t, m.owner("Documents/tools/sub"), m.program("shortcut"))
			return relink(m, m.program("")+"/shortcut/../rolecall")
		},
		"command written another way": func(m *oldMachine) string {
			return relink(m, m.prefix+"/share/./rolecall/rolecall")
		},
		"launcher with a backslash": func(m *oldMachine) string {
			entry, err := os.ReadFile(m.launcher())
			must(m.t, err)
			changed := strings.Replace(string(entry), "/bin/rolecall\n", "/bin/role\\call\n", 1)
			if changed == string(entry) {
				m.t.Fatalf("no command in the launcher:\n%s", entry)
			}
			write(m.t, m.launcher(), changed, 0o644)
			return m.launcher()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			because := change(m)
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertNothingGoes(before, out, because)
		})
	}
}

// `rolecall old-install remove` from a copy of the package that is not installed removes nothing.
func TestOldInstallStaysWhenRunFromACopyOfThePackage(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	extracted := filepath.Join(m.dir, "extracted")
	for _, path := range []string{"rolecall", "rolecall-desktop", "plugin/README.md", releasedList} {
		info, err := os.Stat(m.packaged("opt/rolecall/" + path))
		must(t, err)
		content, err := os.ReadFile(m.packaged("opt/rolecall/" + path))
		must(t, err)
		write(t, filepath.Join(extracted, m.layout("opt/rolecall/"+path)), string(content), info.Mode())
	}
	link(t, filepath.Join(extracted, m.layout("opt/rolecall/rolecall")), filepath.Join(extracted, "usr/bin/rolecall"))
	before := m.snapshot()
	out, err := m.runInside(filepath.Join(extracted, "usr/bin/rolecall"), "old-install", "remove")
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	m.compare(before, m.snapshot(), out)
	m.assertToldNothingGoes(out)
}

func TestOldInstallStaysWhenThePersonCannotStartTheWindow(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	must(t, os.Chmod(m.packaged("opt/rolecall/rolecall-desktop"), 0o601))
	before := m.snapshot()
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.assertNothingGoes(before, out, `(?i)incomplete`)
}

// What leads to the old Plugin, or may, keeps it.
func TestOldInstallKeepsAPluginThatMayBeUsed(t *testing.T) {
	t.Parallel()
	const config = ".config/rolecall/config.toml"
	server := func(m *oldMachine) string {
		return `{"mcpServers": {"rolecall": {"command": "rolecall", "env": {"ROLECALL_PLUGIN": "` + m.program("plugin") + `"}}}}`
	}
	project := func(path string) func(*oldMachine) string {
		return func(m *oldMachine) string {
			write(m.t, m.owner(".rolecall/workspace/"+path), server(m), 0o600)
			return m.owner(".rolecall/workspace/" + path)
		}
	}
	for name, tc := range map[string]struct {
		use    func(*oldMachine) string // returns what the Owner is told of
		unsure bool
	}{
		"Claude Code in the Workspace": {use: project(".mcp.json")},
		"Gemini CLI in the Workspace":  {use: project(".gemini/settings.json")},
		"opencode in the Workspace":    {use: project("opencode.json")},
		"skill link in the Workspace": {use: func(m *oldMachine) string {
			path := m.owner(".rolecall/workspace/.claude/skills/rolecall")
			link(m.t, m.program("plugin/skills/rolecall"), path)
			return path
		}},
		"project in a Workspace of another name": {use: func(m *oldMachine) string {
			write(m.t, m.owner(config), "workspace = \"~/jobs\"\n", 0o600)
			write(m.t, m.owner("jobs/.mcp.json"), server(m), 0o600)
			return m.owner("jobs/.mcp.json")
		}},
		"skills behind a closed folder": {unsure: true, use: func(m *oldMachine) string {
			link(m.t, m.program("plugin/skills/rolecall"), m.owner("Documents/closed/skills/rolecall"))
			link(m.t, m.owner("Documents/closed/skills"), m.owner(".codex/skills"))
			must(m.t, os.Chmod(m.owner("Documents/closed"), 0))
			m.t.Cleanup(func() { _ = os.Chmod(m.owner("Documents/closed"), 0o755) })
			return m.owner(".codex/skills")
		}},
		"a setting of the wrong kind": {unsure: true, use: func(m *oldMachine) string {
			write(m.t, m.owner(config), "follow_up_days = \"soon\"\n", 0o600)
			return m.owner(config)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if tc.unsure && os.Getuid() == 0 {
				t.Skip("permissions do not stop root")
			}
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			told := tc.use(m)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.pluginInUse = true
			m.assertRemoved(before, out, m.program("plugin"))
			m.assertNamed(told, out)
			want, never := "because these still lead to it", "may still be used"
			if tc.unsure {
				want, never = never, want
			}
			if !strings.Contains(out, want) || strings.Contains(out, never) {
				t.Errorf("want %q and not %q\n%s", want, never, out)
			}
		})
	}
	t.Run("a setting saved once the command is gone", func(t *testing.T) {
		t.Parallel()
		steps := wholeRun(t, newSmallOldInstall)
		at := 1 + slices.IndexFunc(steps, func(step []string) bool { return slices.Contains(step, ".local/bin/rolecall") })
		m := newSmallOldInstall(t)
		m.meanwhile(`cp "$new" "`+m.owner(config)+`"`, "plugin = \""+m.program("plugin")+"\"\n")
		m.stopAt(at, "after")
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		before[m.key(m.owner(config))] = m.tree(m.owner(config), m.owner(config))[m.key(m.owner(config))]
		m.pluginInUse = true
		m.assertRemoved(before, out, m.program("plugin"))
	})
	t.Run("the Owner is told what was not searched", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		out, err := m.installV1()
		if err != nil || !strings.Contains(out, "Project folders other than your Workspace were not searched") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

func TestOldInstallTellsFullPathClientsWhatToDo(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	want := "If an AI client starts " + m.command() + " by that path, set it to " + m.system("usr/bin/rolecall") +
		" with the same arguments, then restart it."
	if strings.Count(out, want) != 1 {
		t.Errorf("want once: %q\n%s", want, out)
	}
	if out, _ = m.installV1(); strings.Contains(out, "by that path") {
		t.Errorf("nothing was removed this time\n%s", out)
	}
}

// A program started through another name of the same file is still running.
func TestOldInstallStaysWhileAHardLinkRuns(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	self, err := os.Executable()
	must(t, err)
	program, err := os.ReadFile(self)
	must(t, err)
	m.installOldFiles("v0.7.4", map[string]string{"rolecall": string(program), "LICENSE": oldContent("v0.7.4", "LICENSE")})
	write(t, m.packaged("opt/rolecall/"+releasedList), oldReleaseList(t)+listLine(string(program), "v0.7.4/rolecall"), 0o644)
	must(t, os.Link(m.program("rolecall"), m.owner("rc")))

	old := exec.Command(m.owner("rc"), "-test.run=^TestOldProgramRuns$")
	old.Dir, old.Env = m.home, append(m.env(""), oldProgramRuns+"=1")
	stdin, err := old.StdinPipe()
	must(t, err)
	stdout, err := old.StdoutPipe()
	must(t, err)
	must(t, old.Start())
	t.Cleanup(func() { _ = old.Process.Kill() })
	if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "running\n" {
		t.Fatalf("the old program did not start: %q %v", line, err)
	}

	before := m.snapshot()
	out, _ := m.installV1()
	m.assertNothingGoes(before, out, `(?i)still running`)
	must(t, stdin.Close())
	must(t, old.Wait())
}

// An update without a window that is stopped anywhere leaves a Rolecall, and the next one ends it.
func TestOldInstallNoguiStoppedPartwayFinishesNextTime(t *testing.T) {
	t.Parallel()
	for name, start := range noguiStarts {
		prepare := func(t *testing.T) *oldMachine {
			m := newOldMachine(t)
			start(m)
			return m
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := prepare(t)
			m.stopAt(0, "")
			if out, err := m.upgradeNogui(newVersion); err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			for step := 1; step <= len(m.stepsTaken()); step++ {
				t.Run(fmt.Sprintf("killed at step %d", step), func(t *testing.T) {
					t.Parallel()
					m := prepare(t)
					m.stopAt(step, "kill")
					stopped, _ := m.upgradeNogui(newVersion)
					m.stopAt(0, "")
					out, err := m.upgradeNogui(newVersion)
					if err != nil {
						t.Fatalf("second run: %v\n%s\nfirst:\n%s", err, out, stopped)
					}
					m.assertNoguiWorks(out)
					for _, left := range m.programFolders()[1:] {
						if exists(left) {
							t.Errorf("%s is left\n%s", left, out)
						}
					}
				})
			}
		})
	}
}

// A file saved in a folder that the update is about to clear is the Owner's.
func TestOldInstallNoguiKeepsAFileSavedInALeftover(t *testing.T) {
	t.Parallel()
	keeps := func(t *testing.T, m *oldMachine, saved, out string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("want the update to stop\n%s", out)
		}
		if got, err := os.ReadFile(saved); err != nil || string(got) != "mine\n" {
			t.Fatalf("the saved file is gone: %q %v\n%s", got, err, out)
		}
		m.assertNamed(filepath.Dir(saved), out)
		if got, err := m.byName(); err != nil || got != "rolecall v0.11.2" {
			t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
		}
	}
	onMove := func(m *oldMachine, to, script string) {
		m.stub("mv", `case "$2" in `+to+`) `+script+` ;; esac
exec `+realTool(m.t, "mv")+` "$@"`)
	}
	t.Run("the staged folder, as the program is put back", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		m.leave("rolecall.new", "v0.11.2", smallRelease...)
		// As a stop between the two renames leaves it.
		must(t, os.Rename(m.program(""), m.program("")+".previous"))
		onMove(m, "*/share/rolecall", `echo mine > "$2.new/notes.md"`)
		out, err := m.upgradeNogui(newVersion)
		keeps(t, m, m.program("")+".new/notes.md", out, err)
	})
	t.Run("a previous folder that appears before the swap", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		previous := m.program("") + ".previous"
		onMove(m, "*/installed-files.txt", `mkdir -p '`+previous+`' && echo mine > '`+previous+`/notes.md'`)
		out, err := m.upgradeNogui(newVersion)
		keeps(t, m, previous+"/notes.md", out, err)
	})
}

// Each file of the previous install is checked again just before it goes.
func TestOldInstallNoguiKeepsAFileChangedAsItDeletes(t *testing.T) {
	t.Parallel()
	for name, start := range noguiStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prepare := func() *oldMachine {
				m := newOldMachine(t)
				start(m)
				m.stopAt(0, "")
				return m
			}
			m := prepare()
			if out, err := m.upgradeNogui(newVersion); err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			first := m.program("") + ".previous/LICENSE"
			at := 1 + slices.IndexFunc(m.stepsTaken(), func(step []string) bool { return slices.Contains(step, first) })
			if at == 0 {
				t.Fatalf("no step deletes %s: %v", first, m.stepsTaken())
			}
			m = prepare()
			changed := m.program("") + ".previous/README.md"
			m.meanwhile(`cp "$new" '`+changed+`'`, "mine")
			m.stopAt(at, "after")
			out, err := m.upgradeNogui(newVersion)
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			if got, err := os.ReadFile(changed); err != nil || string(got) != "mine" {
				t.Fatalf("the changed file is gone: %q %v\n%s", got, err, out)
			}
			m.assertNamed(changed, out)
		})
	}
}
