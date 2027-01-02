package scripts_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One case for each finding of the third review of #725.

// nogui0x publishes the build without a window as release 0.12.0, and installs it.
func (m *oldMachine) nogui0x() (string, error) {
	m.t.Helper()
	files := m.noguiFiles(newVersion)
	files["rolecall"] = saying("rolecall 0.12.0")
	m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(m.t, files))
	return m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION=v0.12.0")
}

// assertStill checks that the file at path holds what its Owner saved.
func (m *oldMachine) assertStill(path, out string) {
	m.t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != "mine\n" {
		m.t.Errorf("%s holds %q, %v\n%s", path, got, err, out)
	}
}

// assertByName checks which version starts as rolecall.
func (m *oldMachine) assertByName(want, out string) {
	m.t.Helper()
	if got, err := m.byName(); err != nil || got != "rolecall "+want {
		m.t.Errorf("rolecall by name gives %q, %v, want version %s\n%s", got, err, want, out)
	}
}

// Until the command leads to the new program, the previous folder is the one to go back to.
func TestOldInstallNogui0xKeepsThePreviousOneWhenTheLinkFails(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	write(t, m.program("mine.md"), "mine\n", 0o644)
	m.stub("ln", "echo 'ln: No space left on device' >&2; exit 1")
	out, err := m.nogui0x()
	if err == nil {
		t.Errorf("want the install to fail\n%s", out)
	}
	m.assertStill(m.program("")+".previous/mine.md", out)
	if got, err := m.runInside(m.program("")+".previous/rolecall", "--version"); err != nil || got != "rolecall v0.11.2" {
		t.Errorf("the previous program gives %q, %v\n%s", got, err, out)
	}
}

// Killed between its two renames, an install leaves no program. Whatever stops the next one, that one
// puts the old program back first.
func TestOldInstallNoguiPutsTheOldOneBackFirst(t *testing.T) {
	t.Parallel()
	previous := func(m *oldMachine, path string) string { return m.program("") + ".previous/" + path }
	for name, tc := range map[string]struct {
		change func(*oldMachine)
		mine   string // what the Owner saved, in the program folder
	}{
		"a file was saved in it":                     {func(m *oldMachine) { write(m.t, previous(m, "mine.md"), "mine\n", 0o644) }, "mine.md"},
		"a Workspace was saved in it":                {func(m *oldMachine) { write(m.t, previous(m, "jobs/rolecall.sqlite"), "mine\n", 0o644) }, "jobs/rolecall.sqlite"},
		"an older script's staged folder has a file": {func(m *oldMachine) { write(m.t, m.program("")+".new/mine.md", "mine\n", 0o644) }, "../rolecall.new/mine.md"},
		"staging fails": {func(m *oldMachine) {
			m.stub("mktemp", `case "$*" in */share/rolecall.*) echo 'mktemp: No space left on device' >&2; exit 1 ;; esac
exec `+realTool(m.t, "mktemp")+` "$@"`)
		}, ""},
		"its files cannot be listed": {func(m *oldMachine) {
			m.stub("find", `case "$1" in .) exit 1 ;; esac
exec `+realTool(m.t, "find")+` "$@"`)
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			must(t, os.Rename(m.program(""), m.program("")+".previous"))
			tc.change(m)
			out, err := m.upgradeNogui(newVersion)
			if (err == nil) != strings.HasPrefix(name, "an older") {
				t.Errorf("install: %v\n%s", err, out)
			}
			if err != nil {
				m.assertByName("v0.11.2", out)
			} else {
				m.assertByName(newVersion, out)
			}
			if tc.mine != "" {
				m.assertStill(m.program(tc.mine), out)
			}
		})
	}
}

// Something can make the program folder again between the two renames. It stays, by another name, and
// the old program is put back.
func TestOldInstallNoguiKeepsAFolderThatAppearsDuringTheSwap(t *testing.T) {
	t.Parallel()
	releases := map[string]func(*oldMachine) (string, error){
		"V1":  func(m *oldMachine) (string, error) { return m.upgradeNogui(newVersion) },
		"0.x": (*oldMachine).nogui0x,
	}
	for release, install := range releases {
		for name, start := range noguiStarts {
			for what, appear := range map[string]string{
				"a folder":        `mkdir "$to"; echo mine > "$to/notes.md"`,
				"an empty folder": `mkdir "$to"`,
				"a file":          `echo mine > "$to"`,
			} {
				t.Run(release+" "+name+", "+what, func(t *testing.T) {
					t.Parallel()
					m := newOldMachine(t)
					start(m)
					before, err := m.byName()
					must(t, err)
					m.stub("mv", moved+`case "$from:$to" in */share/rolecall.install.*:*/share/rolecall) `+appear+` ;; esac
exec `+realTool(t, "mv")+` "$@"`)
					out, err := install(m)
					if what == "an empty folder" && err == nil {
						return // a rename takes its place, and nothing is lost
					}
					if err == nil {
						t.Errorf("want the install to fail\n%s", out)
					}
					m.assertByName(strings.TrimPrefix(before, "rolecall "), out)
					saved, err := filepath.Glob(m.program("") + ".saved.*/rolecall")
					must(t, err)
					if len(saved) != 1 {
						t.Fatalf("want what appeared there once: %q\n%s", saved, out)
					}
					m.assertNamed(saved[0], out)
					if what == "a folder" {
						m.assertStill(saved[0]+"/notes.md", out)
					} else {
						m.assertStill(saved[0], out)
					}
					// Nothing is in the way of the next one.
					m.stub("mv", "exec "+realTool(t, "mv")+` "$@"`)
					if out, err := install(m); err != nil {
						t.Errorf("second run: %v\n%s", err, out)
					}
				})
			}
		}
	}
}

// An update that cannot list what it installs would leave a note that the next one cannot use.
func TestOldInstallNoguiStopsWhenItCannotListItsFiles(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]string{"at once": "exit 1", "partway": realTool(t, "find") + ` "$@"; exit 1`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			m.stub("find", `case "$1" in .) `+fails+` ;; esac
exec `+realTool(t, "find")+` "$@"`)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
}

// A command that a script made for this prefix is replaced, however that script wrote it.
func TestOldInstallNogui0xReplacesTheScriptsOwnCommand(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		written string // the prefix as the Owner gives it
		target  string // the one in the command
	}{
		"as cd and pwd give it":   {"home/apps//", "home/apps"},
		"as the Owner wrote it":   {"home/apps//", "home/apps//"},
		"with its links followed": {"home/linked", "home/apps"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.usePrefix(m.owner("apps"))
			m.installOld("v0.11.2", smallRelease...)
			link(t, m.owner("apps"), m.owner("linked"))
			must(t, os.Remove(m.command()))
			link(t, m.dir+"/"+tc.target+"/share/rolecall/rolecall", m.command())
			m.usePrefix(m.dir + "/" + tc.written)
			out, err := m.nogui0x()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.usePrefix(m.owner("apps"))
			if got, err := m.runInside(m.command(), "--version"); err != nil || got != "rolecall 0.12.0" {
				t.Errorf("the command gives %q, %v\n%s", got, err, out)
			}
		})
	}
}

// The note of installed files is the script's only as long as every line is one that it writes.
func TestOldInstallNoguiKeepsANoteThatSomebodyWroteIn(t *testing.T) {
	t.Parallel()
	for name, line := range map[string]string{
		"words before a file name": "see also  LICENSE\n",
		"capital letters":          strings.Repeat("A", 64) + "  LICENSE\n",
		"a short number":           strings.Repeat("a", 63) + "  LICENSE\n",
		"one space":                strings.Repeat("a", 64) + " LICENSE\n",
		"another file":             strings.Repeat("a", 64) + "  notes.md\n",
		"a sentence":               "I added my own templates\n",
		"an empty line":            "\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			noguiStarts["over V1"](m)
			path := m.program("installed-files.txt")
			content, err := os.ReadFile(path)
			must(t, err)
			write(t, path, line+string(content), 0o644)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			m.assertSame(before, out)
			m.assertNamed(path, out)
		})
	}
}

// A file that appears in the folder where the new release is put together is not written over.
func TestOldInstallNoguiKeepsAFileSavedAsItStages(t *testing.T) {
	t.Parallel()
	for name, start := range noguiStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			before, err := m.byName()
			must(t, err)
			for _, tool := range []string{"cp", "tar"} {
				m.stub(tool, `for arg; do case "$arg" in */share/rolecall.install.*) echo mine > "$arg/README.md" ;; esac; done
exec `+realTool(t, tool)+` "$@"`)
			}
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to stop\n%s", out)
			}
			saved, err := filepath.Glob(m.program("") + ".install.*/README.md")
			must(t, err)
			if len(saved) != 1 {
				t.Fatalf("want the saved file once: %q\n%s", saved, out)
			}
			m.assertStill(saved[0], out)
			m.assertNamed(filepath.Dir(saved[0]), out)
			m.assertByName(strings.TrimPrefix(before, "rolecall "), out)
		})
	}
}
