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
			m.stub("mv", moved+`case "$to" in */share/rolecall.previous) echo mine > "$from/notes.md" ;; esac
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

// ".." after a link could mean the link's own folder or the one it leads to, so nothing is guessed.
func TestOldInstallNoguiRefusesAPrefixReadTwoWays(t *testing.T) {
	t.Parallel()
	for name, prefix := range map[string]string{
		"up after a link":          "HOME/link/../apps",
		"up twice after a link":    "HOME/link/sub/../../apps",
		"up after a relative link": "link/../apps",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			must(t, os.MkdirAll(m.disk("shared/x/sub"), 0o755))
			link(t, m.disk("shared/x"), m.owner("link"))
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion, "ROLECALL_PREFIX="+strings.Replace(prefix, "HOME", m.home, 1))
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
}

// assertInstalledAt is for an install without a window: V1 is in the real folder share and starts
// from the real folder bin.
func (m *oldMachine) assertInstalledAt(share, bin, version, out string) {
	m.t.Helper()
	for _, path := range []string{filepath.Join(share, "rolecall", "rolecall"), filepath.Join(bin, "rolecall")} {
		if got, err := m.runInside(path, "--version"); err != nil || got != "rolecall "+version {
			m.t.Errorf("%s gives %q, %v\n%s", path, got, err, out)
		}
	}
	for _, left := range []string{"rolecall.previous", "rolecall.new"} {
		if exists(filepath.Join(share, left)) {
			m.t.Errorf("%s is left\n%s", left, out)
		}
	}
	if found, err := filepath.Glob(filepath.Join(share, "rolecall.check.*")); err != nil || len(found) != 0 {
		m.t.Errorf("%v %v is left\n%s", found, err, out)
	}
}

// A prefix that can mean only one folder is installed there, and then updated there.
func TestOldInstallNoguiInstallsWhereThePrefixClearlyLeads(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		prefix string
		at     func(*oldMachine) string
	}{
		"up with no link before": {"HOME/Documents/../apps", func(m *oldMachine) string { return m.owner("apps") }},
		"up before a link":       {"HOME/Documents/../linked", func(m *oldMachine) string { return m.disk("shared") }},
		"through a link":         {"HOME/linked", func(m *oldMachine) string { return m.disk("shared") }},
		"a folder below a link":  {"HOME/linked/apps", func(m *oldMachine) string { return m.disk("shared/apps") }},
		"not full":               {"apps", func(m *oldMachine) string { return m.owner("apps") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			must(t, os.MkdirAll(m.disk("shared"), 0o755))
			must(t, os.MkdirAll(m.owner("Documents"), 0o755))
			link(t, m.disk("shared"), m.owner("linked"))
			setting := "ROLECALL_PREFIX=" + strings.Replace(tc.prefix, "HOME", m.home, 1)
			for _, version := range []string{"v1.0.0", "v1.1.0"} {
				out, err := m.upgradeNogui(version, setting)
				if err != nil {
					t.Fatalf("install %s: %v\n%s", version, err, out)
				}
				at := tc.at(m)
				m.assertInstalledAt(filepath.Join(at, "share"), filepath.Join(at, "bin"), version, out)
			}
		})
	}
}

// Many people keep ~/.local/bin and ~/.local/share as links from a dotfiles folder.
func TestOldInstallNoguiWorksThroughALinkedBinAndShare(t *testing.T) {
	t.Parallel()
	places := map[string]func(*oldMachine, string) string{
		"in the home folder": func(m *oldMachine, name string) string { return m.owner("dotfiles/" + name) },
		"on another disk":    func(m *oldMachine, name string) string { return m.disk("dotfiles/" + name) },
	}
	for where, place := range places {
		for name, installed := range map[string]bool{"first install": false, "over 0.x": true} {
			t.Run(name+" "+where, func(t *testing.T) {
				t.Parallel()
				m := newOldMachine(t)
				share, bin := place(m, "share"), place(m, "bin")
				moveFolder(t, m.prefix+"/share", share)
				moveFolder(t, m.prefix+"/bin", bin)
				if installed {
					m.installOld("v0.11.2", smallRelease...)
				}
				for _, version := range []string{"v1.0.0", "v1.1.0"} {
					out, err := m.upgradeNogui(version)
					if err != nil {
						t.Fatalf("install %s: %v\n%s", version, err, out)
					}
					m.assertInstalledAt(share, bin, version, out)
					if got, err := m.byName(); err != nil || got != "rolecall "+version {
						t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
					}
				}
				for path, target := range map[string]string{m.prefix + "/share": share, m.prefix + "/bin": bin} {
					if got, err := os.Readlink(path); err != nil || got != target {
						t.Errorf("%s no longer leads to %s: %q %v", path, target, got, err)
					}
				}
				if exists(m.launcher()) || exists(m.icon()) {
					t.Errorf("the launcher of the window is left")
				}
			})
		}
	}
}

// moveFolder keeps the folder at path in target, and leaves a link to it, as a dotfiles folder does.
func moveFolder(t *testing.T, path, target string) {
	t.Helper()
	must(t, os.MkdirAll(path, 0o755))
	moveAndLink(t, path, target)
}

// A launcher reached through a link of its own is left, and named.
func TestOldInstallNoguiKeepsALauncherBehindALink(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	moveAndLink(t, filepath.Dir(m.launcher()), m.disk("menu"))
	out, err := m.upgradeNogui(newVersion)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if !exists(m.disk("menu/" + appID + ".desktop")) {
		t.Errorf("the launcher behind the link is gone\n%s", out)
	}
	m.assertNamed(m.launcher(), out)
	m.assertNoguiWorks(out)
}

// The program folder itself, and what is in it, must be what it looks like.
func TestOldInstallNoguiStopsForALinkAtTheProgramFolder(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*oldMachine) string{
		"the program folder": func(m *oldMachine) string {
			moveAndLink(m.t, m.program(""), m.disk("clone/rolecall"))
			return m.program("")
		},
		"a leftover folder": func(m *oldMachine) string {
			must(m.t, os.MkdirAll(m.disk("clone/empty"), 0o755))
			link(m.t, m.disk("clone/empty"), m.program("")+".previous")
			return m.program("") + ".previous"
		},
		"a file in it": func(m *oldMachine) string {
			moveAndLink(m.t, m.program("LICENSE"), m.disk("clone/LICENSE"))
			return m.program("LICENSE")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			at := change(m)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
			m.assertNamed(at, out)
		})
	}
}

// A folder whose real name the script cannot hold is not guessed at.
func TestOldInstallNoguiRefusesAFolderItCannotName(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	must(t, os.MkdirAll(m.disk("odd"), 0o755))
	must(t, os.MkdirAll(m.prefix+"/bin", 0o755))
	moveFolder(t, m.prefix+"/share", m.disk("odd\n"))
	before := m.snapshot()
	out, err := m.upgradeNogui(newVersion)
	if err == nil {
		t.Errorf("want the install to stop\n%s", out)
	}
	m.assertSame(before, out)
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

// Root updates its own install, as on a server, and never somebody else's.
func TestOldInstallNoguiAsRoot(t *testing.T) {
	t.Parallel()
	asRoot := func(m *oldMachine, ownsFiles bool) {
		write(m.t, filepath.Join(m.steps, "uid"), "0\n", 0o644)
		if ownsFiles {
			write(m.t, filepath.Join(m.steps, "owner"), "0\n", 0o644)
		}
	}
	for name, start := range noguiStarts {
		t.Run("its own install "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			asRoot(m, true)
			start(m)
			out, err := m.upgradeNogui(newVersion)
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertInstalledAt(m.prefix+"/share", m.prefix+"/bin", newVersion, out)
		})
		t.Run("another user's install "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			asRoot(m, false)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
		for _, folder := range []string{"share", "bin"} {
			t.Run("its files in another user's "+folder+" "+name, func(t *testing.T) {
				t.Parallel()
				m := newOldMachine(t)
				start(m)
				asRoot(m, true)
				write(t, filepath.Join(m.steps, "others"), m.prefix+"/"+folder, 0o644)
				before := m.snapshot()
				out, err := m.upgradeNogui(newVersion)
				if err == nil {
					t.Errorf("want the update to stop\n%s", out)
				}
				m.assertSame(before, out)
				m.assertNamed(m.prefix+"/"+folder, out)
			})
		}
	}
	// The scripts up to 0.12 left the files of root's install with the number of the account that
	// built the release. Only the folder is root's.
	unpackedByRoot := func(m *oldMachine) {
		asRoot(m, true)
		write(m.t, filepath.Join(m.steps, "builder"), m.program(""), 0o644)
	}
	for name, start := range noguiStarts {
		t.Run("its files keep the builder's number "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			unpackedByRoot(m)
			out, err := m.upgradeNogui(newVersion)
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertInstalledAt(m.prefix+"/share", m.prefix+"/bin", newVersion, out)
		})
		t.Run("a third account's file among them "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			unpackedByRoot(m)
			write(t, filepath.Join(m.steps, "others"), m.program("LICENSE"), 0o644)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
			m.assertNamed(m.program("LICENSE"), out)
		})
	}
	t.Run("first install", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		asRoot(m, false)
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

// Python leaves compiled files where a script of the old Plugin ran. The Owner is told that the
// folder can go.
func TestOldInstallSaysAPythonCacheCanBeDeleted(t *testing.T) {
	t.Parallel()
	const cache = "plugin/scripts/__pycache__"
	ran := func(m *oldMachine, files ...string) {
		// A release that shipped Python scripts.
		m.installOld("v0.7.4")
		for _, file := range files {
			write(m.t, m.program(cache+"/"+file), "compiled", 0o644)
		}
	}
	saysSo := func(m *oldMachine, out string) bool {
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "delete") && strings.Contains(line, "Python") {
				return true
			}
		}
		return false
	}
	t.Run("without a window", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		ran(m, "meta.cpython-312.pyc", "workspace.cpython-312.pyc")
		before := m.snapshot()
		out, err := m.upgradeNogui(newVersion)
		if err == nil {
			t.Errorf("want the update to stop\n%s", out)
		}
		m.assertSame(before, out)
		m.assertNamed(m.program(cache), out)
		if !saysSo(m, out) {
			t.Errorf("want to be told it can be deleted\n%s", out)
		}
		must(t, os.RemoveAll(m.program(cache)))
		if out, err := m.upgradeNogui(newVersion); err != nil {
			t.Fatalf("install once deleted: %v\n%s", err, out)
		}
	})
	t.Run("with a file that Python did not make", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		ran(m, "meta.cpython-312.pyc", "notes.md")
		out, err := m.upgradeNogui(newVersion)
		if err == nil {
			t.Errorf("want the update to stop\n%s", out)
		}
		m.assertNamed(m.program(cache), out)
		if saysSo(m, out) {
			t.Errorf("the Owner's file is in it\n%s", out)
		}
	})
	t.Run("beside a system package", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		ran(m, "meta.cpython-312.pyc")
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertNamed(m.program(cache), out)
		if !saysSo(m, out) {
			t.Errorf("want to be told it can be deleted\n%s", out)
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
	// The script takes this for a package that did not install whole.
	out, err := m.installV1()
	if err == nil {
		t.Errorf("the window cannot be started, and the install reports success\n%s", out)
	}
	m.assertNothingGoes(before, out, `clean-up .* was skipped`)
	// Run by hand, the clean-up has its own check.
	out, err = m.runInside(m.system("usr/bin/rolecall"), "old-install", "remove")
	if err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}
	m.assertNothingGoes(before, out, `(?i)incomplete`)
}

// The command that the installed app shows removes an old install too, and so finishes a clean-up
// that was cut short.
func TestOldInstallGoesWhenThePackageIsAlreadyInstalled(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	kind := "deb"
	if m.arch {
		kind = "arch"
	}
	if out, err := m.installV1(); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.installOld("v0.11.2", smallRelease...)
	before := m.snapshot()
	out, err := m.installV1("ROLECALL_UPDATE=" + kind)
	if err != nil || !strings.Contains(out, "already installed") {
		t.Fatalf("update: %v\n%s", err, out)
	}
	m.assertRemoved(before, out)
	// Nothing after the clean-up speaks of what it removed as if it were there.
	if strings.Contains(out, "older launcher") || strings.Contains(out, "older command") {
		t.Errorf("the Owner is warned about something that is gone\n%s", out)
	}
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
					old, err := m.byName()
					must(t, err)
					m.stopAt(step, "kill")
					stopped, err := m.upgradeNogui(newVersion)
					if err == nil || len(m.stepsTaken()) != step {
						t.Fatalf("not stopped at step %d: %v\n%s", step, err, stopped)
					}
					// Until the new folder is in place, the old program works. Between the two renames
					// it does so only from where the next run finds it.
					staged, err := filepath.Glob(m.program("") + ".install.*")
					must(t, err)
					program, want := m.command(), old
					if len(staged) == 0 {
						want = "rolecall " + newVersion
					} else if !exists(m.program("")) {
						program = m.program("") + ".previous/rolecall"
					}
					if got, err := m.runInside(program, "--version"); err != nil || got != want {
						t.Fatalf("%s gives %q, %v, want %q\n%s", program, got, err, want, stopped)
					}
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

// A file saved in a folder that the update is about to clear, or needs the name of, is the Owner's.
func TestOldInstallNoguiKeepsAFileSavedInALeftover(t *testing.T) {
	t.Parallel()
	prepare := func(t *testing.T) *oldMachine {
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		m.leave("rolecall.new", "v0.11.2", smallRelease...)
		m.stopAt(0, "")
		return m
	}
	keeps := func(t *testing.T, m *oldMachine, saved, named, out, version string) {
		t.Helper()
		if got, err := os.ReadFile(saved); err != nil || string(got) != "mine\n" {
			t.Fatalf("the saved file is gone: %q %v\n%s", got, err, out)
		}
		m.assertNamed(named, out)
		if got, err := m.byName(); err != nil || got != "rolecall "+version {
			t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
		}
	}
	t.Run("the staged folder of an older script, as the program is put back", func(t *testing.T) {
		t.Parallel()
		m := prepare(t)
		// As a stop between the two renames leaves it.
		must(t, os.Rename(m.program(""), m.program("")+".previous"))
		m.stub("mv", moved+`case "$to" in */share/rolecall) echo mine > "$to.new/notes.md" ;; esac
exec `+realTool(t, "mv")+` "$@"`)
		out, err := m.upgradeNogui(newVersion)
		if err != nil {
			t.Errorf("install: %v\n%s", err, out)
		}
		saved := m.program("") + ".new/notes.md"
		keeps(t, m, saved, saved, out, newVersion)
	})
	t.Run("a previous folder that appears before the swap", func(t *testing.T) {
		t.Parallel()
		// The last thing that goes before the swap is the staged folder itself.
		last := func(m *oldMachine) int {
			return 1 + slices.IndexFunc(m.stepsTaken(), func(step []string) bool { return slices.Contains(step, m.program("")+".new") })
		}
		m := prepare(t)
		if out, err := m.upgradeNogui(newVersion); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		at := last(m)
		if at == 0 {
			t.Fatalf("no step deletes the staged folder: %q", m.stepsTaken())
		}
		m = prepare(t)
		previous := m.program("") + ".previous"
		m.meanwhile(`mkdir -p '`+previous+`'; cp "$new" '`+previous+`/notes.md'`, "mine\n")
		m.stopAt(at, "after")
		out, err := m.upgradeNogui(newVersion)
		if err == nil {
			t.Errorf("want the update to stop\n%s", out)
		}
		keeps(t, m, previous+"/notes.md", previous, out, "v0.11.2")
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
