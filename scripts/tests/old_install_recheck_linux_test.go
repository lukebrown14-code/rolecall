package scripts_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// One case for each finding of the second review of #725, and for what was looked for after it.

// saying is a stand-in program that answers --version with text and has no old-install.
func saying(text string) string { return "#!/bin/sh\necho '" + text + "'\n" }

// A release that has no list of its files may replace the whole folder only if it is a 0.x one.
// The release build writes its version without a v.
func TestOldInstallNoguiReplacesTheFolderForA0xReleaseOnly(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, version, answer string) (m *oldMachine, before snapshot, out string, err error) {
		m = newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		files := m.noguiFiles(newVersion)
		files["rolecall"] = saying(answer)
		m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, files))
		before = m.snapshot()
		out, err = m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+version)
		return m, before, out, err
	}
	for _, answer := range []string{
		"rolecall 1.0.0", "rolecall v1.0.0", "rolecall 1.0.0-preview.1", "rolecall 10.0.0", "rolecall v10.0.0",
		"rolecall dev", "rolecall", "", "0.12.0", "rolecall 00.1", "rolecall 1.0.0 (was 0.12.0)",
	} {
		// "latest" is a mirror that does not say which release it has, and the last one is mislabelled.
		for _, version := range []string{"latest", "v1.0.0", "1.0.0", "v0.12.0"} {
			if version == "v0.12.0" && (!strings.HasPrefix(answer, "rolecall ") || answer == "rolecall dev") {
				continue
			}
			t.Run(fmt.Sprintf("%s says %q", version, answer), func(t *testing.T) {
				t.Parallel()
				m, before, out, err := run(t, version, answer)
				if err == nil {
					t.Errorf("want the install to stop\n%s", out)
				}
				m.assertSame(before, out)
				if !strings.Contains(out, "no list of released files") {
					t.Errorf("want to be told why\n%s", out)
				}
			})
		}
	}
	for _, answer := range []string{"rolecall 0.12.0", "rolecall v0.12.0"} {
		for _, version := range []string{"latest", "v0.12.0"} {
			t.Run(fmt.Sprintf("%s says %q", version, answer), func(t *testing.T) {
				t.Parallel()
				m, _, out, err := run(t, version, answer)
				if err != nil {
					t.Fatalf("install: %v\n%s", err, out)
				}
				if got, err := m.byName(); err != nil || got != answer {
					t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
				}
			})
		}
	}
}

// mountLine is a line of /proc/self/mountinfo as the kernel writes it: only these bytes of a path
// are written as a number, and everything else as it is.
func mountLine(path string) string {
	path = strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`, "#", `\043`).Replace(path)
	return "30 20 8:1 /shared " + path + " rw,relatime shared:1 master:2 - ext4 /dev/root rw\n"
}

const rootMount = "20 1 8:1 / / rw - ext4 /dev/root rw\n"

// A folder name can hold any space that Unicode has, and only the ASCII one ends a field.
func TestOldInstallStaysForAMountWithAnOddName(t *testing.T) {
	t.Parallel()
	for name, folder := range map[string]string{
		"no-break space": "my apps", "next line": "my\u0085apps", "wide space": "my　apps", "form feed": "my\fapps",
		"vertical tab": "my\vapps", "return": "my\rapps", "space": "my apps", "tab": "my\tapps", "line break": "my\napps",
		"backslash": `my\apps`, "looks like a number": `my\040apps`, "hash": "#apps", "not UTF-8": "my\xa0apps\xff",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.usePrefix(m.owner(folder))
			m.installOld("v0.11.2", smallRelease...)
			write(t, filepath.Join(m.steps, "mountinfo"), rootMount+mountLine(m.program("plugin")), 0o644)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertNothingGoes(before, out, `something is mounted at `)
		})
	}
}

// A table with one line that is not as the kernel writes it proves nothing about what is mounted.
func TestOldInstallStaysWhenTheMountTableIsNotAsExpected(t *testing.T) {
	t.Parallel()
	for name, table := range map[string]string{
		"empty":               "",
		"cut short":           rootMount + "30 20 8:1 /shared /some",
		"cut after the path":  rootMount + "30 20 8:1 /shared /some/where rw\n",
		"no end of options":   rootMount + "30 20 8:1 /shared /some/where rw shared:1 ext4 /dev/root rw\n",
		"nothing after it":    rootMount + "30 20 8:1 /shared /some/where rw shared:1 -\n",
		"empty line":          rootMount + "\n" + rootMount,
		"two spaces":          rootMount + "30 20 8:1  /shared /some/where rw - ext4 /dev/root rw\n",
		"tabs":                rootMount + "30\t20\t8:1\t/shared\t/some/where\trw\t-\text4\t/dev/root\trw\n",
		"not a full path":     rootMount + "30 20 8:1 /shared some/where rw - ext4 /dev/root rw\n",
		"not a number":        rootMount + "x 20 8:1 /shared /some/where rw - ext4 /dev/root rw\n",
		"a short escape":      rootMount + `30 20 8:1 /shared /some\04 rw - ext4 /dev/root rw` + "\n",
		"more at the end":     rootMount + "30 20 8:1 /shared /some/where rw - ext4 /dev/root rw 30 20 8:1 / /else rw\n",
		"an unknown escape":   rootMount + `30 20 8:1 /shared /some\x20where rw - ext4 /dev/root rw` + "\n",
		"an escape too large": rootMount + `30 20 8:1 /shared /some\777where rw - ext4 /dev/root rw` + "\n",
		"another table":       "/dev/root / ext4 rw,relatime 0 0\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newSmallOldInstall(t)
			write(t, filepath.Join(m.steps, "mountinfo"), table, 0o644)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertNothingGoes(before, out, `could not be checked what is mounted`)
		})
	}
	t.Run("as the kernel writes it", func(t *testing.T) {
		t.Parallel()
		m := newSmallOldInstall(t)
		write(t, filepath.Join(m.steps, "mountinfo"), rootMount+
			"41 20 0:4 net:[402] /run/netns/x rw shared:5 - nsfs nsfs rw\n"+
			"42 20 0:5 / /some/where\\040else rw - tmpfs  rw,size=1k\n", 0o644)
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertRemoved(before, out)
	})
}

// A mount that is made while the files go stops the rest.
func TestOldInstallStopsForAMountMadeWhileItRuns(t *testing.T) {
	t.Parallel()
	m := newSmallOldInstall(t)
	table := filepath.Join(m.steps, "mountinfo")
	write(t, table, rootMount, 0o644)
	m.meanwhile(`cp "$new" "`+table+`"`, rootMount+mountLine(m.program("plugin")))
	before := m.snapshot()
	m.stopAt(1, "after")
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if steps := m.stepsTaken(); len(steps) != 1 {
		t.Errorf("%d things were deleted, want only the first: %q\n%s", len(steps), steps, out)
	}
	m.assertOnlyReleasedGone(before, out)
	m.assertNamed(m.program("plugin"), out)
}

// stagedIn is a shell pattern for a folder in which an install may put the new release before it
// takes the place of the old one.
const stagedIn = `*/share/rolecall.new | */share/rolecall.install.*`

// Whatever an update does to get the new release into place, a file that appears there is not its.
func TestOldInstallNoguiKeepsAFileSavedWhereItStages(t *testing.T) {
	t.Parallel()
	savedIn := func(m *oldMachine) []string {
		found, err := filepath.Glob(filepath.Join(m.prefix, "share", "rolecall*", "notes.md"))
		must(m.t, err)
		return found
	}
	kept := func(m *oldMachine, out string) {
		m.t.Helper()
		found := savedIn(m)
		if len(found) != 1 {
			m.t.Fatalf("want the saved file once, got %q\n%s", found, out)
		}
		if content, err := os.ReadFile(found[0]); err != nil || string(content) != "mine\n" {
			m.t.Errorf("the saved file holds %q, %v\n%s", content, err, out)
		}
		m.assertNamed(filepath.Dir(found[0]), out)
		if got, err := m.byName(); err != nil || !strings.HasPrefix(got, "rolecall v") {
			m.t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
		}
	}
	for name, start := range noguiStarts {
		t.Run("as the files are listed "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			staged := m.program("") + ".new"
			m.stub("find", `case "$1" in .) mkdir -p '`+staged+`'; echo mine > '`+staged+`/notes.md' ;; esac
exec `+realTool(t, "find")+` "$@"`)
			out, _ := m.upgradeNogui(newVersion)
			kept(m, out)
		})
		// In the folder that holds the new release, which then does not get into place.
		t.Run("before the last rename fails "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			m.stub("mv", moved+`case "$from" in `+stagedIn+`) echo mine > "$from/notes.md"; exit 1 ;; esac
exec `+realTool(t, "mv")+` "$@"`)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to fail\n%s", out)
			}
			kept(m, out)
			// Everything else that was staged is gone, and the old install is as it was.
			saved := savedIn(m)[0]
			for path, entry := range m.tree(filepath.Dir(saved), filepath.Dir(saved)) {
				before[path] = entry
			}
			if left, err := os.ReadDir(filepath.Dir(saved)); err != nil || len(left) != 1 {
				t.Errorf("want only the saved file there: %v %v\n%s", left, err, out)
			}
			m.assertSame(before, out)
		})
		// One of the files that were staged is changed there.
		t.Run("changed before the last rename fails "+name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			m.stub("mv", moved+`case "$from" in `+stagedIn+`) echo mine > "$from/LICENSE"; exit 1 ;; esac
exec `+realTool(t, "mv")+` "$@"`)
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to fail\n%s", out)
			}
			found, globErr := filepath.Glob(filepath.Join(m.prefix, "share", "rolecall*", "LICENSE"))
			must(t, globErr)
			if !slices.ContainsFunc(found, func(path string) bool {
				content, _ := os.ReadFile(path)
				return string(content) == "mine\n"
			}) {
				t.Errorf("the changed file is gone\n%s", out)
			}
		})
	}
}

// What was staged when it fails goes again, also the file that was cut short.
func TestOldInstallNoguiLeavesNothingWhenTheDiskFills(t *testing.T) {
	t.Parallel()
	for name, start := range noguiStarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			start(m)
			m.stub("tar", `to=$2
case "$to" in */share/rolecall.*) mkdir "$to/plugin"; printf '#!' > "$to/rolecall"; : > "$to/LICENSE"; printf 'The V1 P' > "$to/plugin/README.md"; exit 1 ;; esac
exec `+realTool(t, "tar")+` "$@"`)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the update to fail\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
}

// A new install is as open as any folder that this person makes.
func TestOldInstallNoguiFolderIsNotClosedToOthers(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	if out, err := m.upgradeNogui(newVersion); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	other := filepath.Join(t.TempDir(), "other")
	must(t, os.Mkdir(other, 0o755))
	want, err := os.Stat(other)
	must(t, err)
	if got, err := os.Stat(m.program("")); err != nil || got.Mode()&0o555 != want.Mode()&0o555 {
		t.Errorf("the program folder is %v, want it as open as %v: %v", got.Mode(), want.Mode(), err)
	}
}

// A folder that a stopped install of an older script may have left can as well be the Owner's.
func TestOldInstallNoguiKeepsTheOwnersFolderOfThatName(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ version, program, answer string }{
		"by V1": {newVersion, "", "rolecall " + newVersion}, "by 0.x": {"v0.12.0", saying("rolecall 0.12.0"), "rolecall 0.12.0"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			saved := m.program("") + ".new/notes.md"
			write(t, saved, "mine", 0o644)
			files := m.noguiFiles(tc.version)
			if tc.program != "" {
				files["rolecall"] = tc.program
			} else {
				files[releasedList] = oldReleaseList(t)
			}
			m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, files))
			out, err := m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+tc.version)
			if err != nil {
				t.Errorf("install: %v\n%s", err, out)
			}
			if got, err := os.ReadFile(saved); err != nil || string(got) != "mine" {
				t.Errorf("%s is gone: %v\n%s", saved, err, out)
			}
			if got, err := m.byName(); err != nil || got != tc.answer {
				t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
			}
		})
	}
}

// The command is looked at again just before it is replaced.
func TestOldInstallNoguiKeepsACommandSavedDuringTheSwap(t *testing.T) {
	t.Parallel()
	const wrapper = "#!/bin/sh\necho rolecall vmine\n"
	starts := map[string]func(*oldMachine){"first install": func(*oldMachine) {}}
	for name, start := range noguiStarts {
		starts[name] = start
	}
	for name, start := range starts {
		for which, files := range map[string]func(*oldMachine) (string, map[string]string){
			"V1": func(m *oldMachine) (string, map[string]string) {
				files := m.noguiFiles(newVersion)
				files[releasedList] = oldReleaseList(t)
				return newVersion, files
			},
			"0.x": func(m *oldMachine) (string, map[string]string) {
				files := m.noguiFiles(newVersion)
				files["rolecall"] = saying("rolecall 0.12.0")
				return "v0.12.0", files
			},
		} {
			t.Run(which+" "+name, func(t *testing.T) {
				t.Parallel()
				m := newOldMachine(t)
				start(m)
				saved := filepath.Join(t.TempDir(), "wrapper")
				write(t, saved, wrapper, 0o755)
				m.stub("mv", moved+`case "$to" in */share/rolecall) rm -f '`+m.command()+`'; cp '`+saved+`' '`+m.command()+`' ;; esac
exec `+realTool(t, "mv")+` "$@"`)
				version, content := files(m)
				m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, content))
				out, err := m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+version)
				if err == nil {
					t.Errorf("rolecall does not start the new version, and the install reports success\n%s", out)
				}
				if got, err := os.ReadFile(m.command()); err != nil || string(got) != wrapper {
					t.Fatalf("the Owner's command is gone: %q %v\n%s", got, err, out)
				}
				m.assertNamed(m.command(), out)
				// The program it would have led to is the new one, and works.
				if got, err := m.runInside(m.program("rolecall"), "--version"); err != nil || strings.TrimPrefix(got, "rolecall v") == "0.11.2" {
					t.Errorf("the program gives %q, %v\n%s", got, err, out)
				}
			})
		}
	}
}

// Nor does an older release take the place of a command that is not a link to Rolecall.
func TestOldInstallNogui0xKeepsTheOwnersCommand(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*oldMachine){
		"a program":     func(m *oldMachine) { write(m.t, m.command(), "#!/bin/sh\necho rolecall vmine\n", 0o755) },
		"another link":  func(m *oldMachine) { link(m.t, m.owner("Documents/cv.md"), m.command()) },
		"a folder":      func(m *oldMachine) { must(m.t, os.Mkdir(m.command(), 0o755)) },
		"a broken link": func(m *oldMachine) { link(m.t, m.owner("gone"), m.command()) },
		"a link to a build of their own": func(m *oldMachine) {
			write(m.t, m.owner("mybuild/share/rolecall/rolecall"), "#!/bin/sh\necho rolecall vmine\n", 0o755)
			link(m.t, m.owner("mybuild/share/rolecall/rolecall"), m.command())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			must(t, os.Remove(m.command()))
			change(m)
			files := m.noguiFiles(newVersion)
			files["rolecall"] = saying("rolecall 0.12.0")
			m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, files))
			before := m.snapshot()
			out, err := m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION=v0.12.0")
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			m.assertSame(before, out)
			m.assertNamed(m.command(), out)
		})
	}
}

// What a 0.x script that was killed leaves does not stop the next update, and nothing is lost.
func TestOldInstallNoguiFinishesAStopped0xUpdate(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, m *oldMachine) {
		t.Helper()
		out, err := m.upgradeNogui(newVersion)
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertNoguiWorks(out)
		if exists(m.program("") + ".previous") {
			t.Errorf("the previous folder is left\n%s", out)
		}
	}
	// The real script of that release, killed as it runs this mv.
	killedAt := func(t *testing.T, pattern, before string) *oldMachine {
		m := newOldMachine(t)
		m.installOld("v0.10.1", smallRelease...)
		stepping, err := os.ReadFile(filepath.Join(m.stubs, "mv"))
		must(t, err)
		m.stub("mv", moved+`case "$to" in `+pattern+`) `+before+` kill -KILL 0 ;; esac
exec `+realTool(t, "mv")+` "$@"`)
		files := map[string]string{}
		for _, path := range smallRelease {
			files[path] = oldContent("v0.11.2", path)
		}
		old := &installEnv{t: t, release: t.TempDir()}
		old.publish("rolecall_linux_amd64.tar.gz", archive(t, files))
		out, err := m.runScript(filepath.Join(oldTestdata, "install-v0.11.2.sh"), nil,
			"ROLECALL_VERSION=v0.11.2", "ROLECALL_BASE_URL=file://"+old.release, "ROLECALL_PREFIX="+m.prefix)
		if err == nil {
			t.Fatalf("the script was not stopped\n%s", out)
		}
		must(t, os.WriteFile(filepath.Join(m.stubs, "mv"), stepping, 0o755))
		return m
	}
	t.Run("between the two renames", func(t *testing.T) {
		t.Parallel()
		m := killedAt(t, "*/share/rolecall", "")
		if exists(m.program("")) || !exists(m.program("")+".previous") || !exists(m.program("")+".new") {
			t.Fatal("not stopped between the two renames")
		}
		check(t, m)
		if exists(m.program("") + ".new") {
			t.Error("the staged folder is left")
		}
	})
	t.Run("before the first rename", func(t *testing.T) {
		t.Parallel()
		m := killedAt(t, "*/share/rolecall.previous", "")
		check(t, m)
		if exists(m.program("") + ".new") {
			t.Error("the staged folder is left")
		}
	})
	// From another disk, mv copies file by file, so half of a file can be left.
	t.Run("as it stages", func(t *testing.T) {
		t.Parallel()
		m := killedAt(t, "*/share/rolecall.new", `mkdir "$to"; cp "$from/LICENSE" "$to/"; echo '#!/bin' > "$to/rolecall";`)
		check(t, m)
		if !exists(m.program("") + ".new") {
			t.Error("nothing shows whose the staged folder is, and it is gone")
		}
	})
	// A new release that does not run here must not leave the Owner without the old one.
	t.Run("with a release that does not run", func(t *testing.T) {
		t.Parallel()
		m := killedAt(t, "*/share/rolecall", "")
		files := m.noguiFiles(newVersion)
		files["rolecall"], files[releasedList] = "#!/bin/sh\nexit 127\n", oldReleaseList(t)
		m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, files))
		out, err := m.installV1("ROLECALL_VARIANT=nogui")
		if err == nil {
			t.Errorf("want the install to fail\n%s", out)
		}
		if got, err := m.byName(); err != nil || got != "rolecall v0.10.1" {
			t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
		}
	})
}

// Killed before it is in place, an update leaves its own folder. The next one cannot know that no
// other update still uses it, so it only says so.
func TestOldInstallNoguiNamesAFolderThatAKilledUpdateLeft(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	stepping, err := os.ReadFile(filepath.Join(m.stubs, "mv"))
	must(t, err)
	m.stub("mv", moved+`case "$to" in */share/rolecall.previous) kill -KILL 0 ;; esac
exec `+realTool(t, "mv")+` "$@"`)
	if out, err := m.upgradeNogui(newVersion); err == nil {
		t.Fatalf("the update was not stopped\n%s", out)
	}
	must(t, os.WriteFile(filepath.Join(m.stubs, "mv"), stepping, 0o755))
	left, err := filepath.Glob(m.program("") + ".install.*")
	must(t, err)
	if len(left) != 1 {
		t.Fatalf("want one folder left: %q", left)
	}
	before := m.tree(left[0], left[0])
	out, err := m.upgradeNogui(newVersion)
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.assertNoguiWorks(out)
	m.assertNamed(left[0], out)
	m.compare(before, m.tree(left[0], left[0]), out)
}

// A skill in a dotfiles folder can itself be made of links into the old Plugin.
func TestOldInstallKeepsAPluginThatALinkedSkillUses(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat("a/", 30)
	for name, tc := range map[string]struct {
		use    func(*oldMachine) string // returns what the Owner is told of
		unsure bool
	}{
		"its file is a link": {use: func(m *oldMachine) string {
			link(m.t, m.program("plugin/README.md"), m.owner("dotfiles/letters2/SKILL.md"))
			link(m.t, m.owner("dotfiles/letters2"), m.owner(".claude/skills/letters2"))
			return m.owner(".claude/skills/letters2/SKILL.md")
		}},
		"a folder in it is a link": {use: func(m *oldMachine) string {
			link(m.t, m.program("plugin/templates"), m.owner("dotfiles/letters2/files/templates"))
			link(m.t, m.owner("dotfiles/letters2"), m.owner(".agents/skills/letters2"))
			return m.owner(".agents/skills/letters2/files/templates")
		}},
		"through two linked folders": {use: func(m *oldMachine) string {
			link(m.t, m.program("plugin/README.md"), m.disk("more/files/guide.md"))
			link(m.t, m.disk("more"), m.owner("dotfiles/letters2/more"))
			link(m.t, m.owner("dotfiles/letters2"), m.owner(".codex/skills/letters2"))
			return m.owner(".codex/skills/letters2/more/files/guide.md")
		}},
		"the program folder is the skill": {use: func(m *oldMachine) string {
			link(m.t, m.program(""), m.owner(".claude/skills/rolecall"))
			return m.owner(".claude/skills/rolecall/plugin")
		}},
		"deeper than is looked": {unsure: true, use: func(m *oldMachine) string {
			link(m.t, m.program("plugin/README.md"), m.owner("dotfiles/letters2/"+deep+"guide.md"))
			link(m.t, m.owner("dotfiles/letters2"), m.owner(".claude/skills/letters2"))
			return m.owner(".claude/skills/letters2/a/a")
		}},
		"behind a closed folder": {unsure: true, use: func(m *oldMachine) string {
			link(m.t, m.program("plugin/README.md"), m.owner("dotfiles/letters2/closed/guide.md"))
			link(m.t, m.owner("dotfiles/letters2"), m.owner(".claude/skills/letters2"))
			must(m.t, os.Chmod(m.owner("dotfiles/letters2/closed"), 0))
			m.t.Cleanup(func() { _ = os.Chmod(m.owner("dotfiles/letters2/closed"), 0o755) })
			return m.owner(".claude/skills/letters2/closed")
		}},
		"a link that goes round": {unsure: true, use: func(m *oldMachine) string {
			link(m.t, "b", m.owner("dotfiles/letters2/a"))
			link(m.t, "a", m.owner("dotfiles/letters2/b"))
			link(m.t, m.owner("dotfiles/letters2"), m.owner(".claude/skills/letters2"))
			return m.owner(".claude/skills/letters2/a")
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
			if !strings.Contains(out, told) {
				t.Errorf("the Owner is not told about %s\n%s", told, out)
			}
			if want := map[bool]string{true: "may still be used", false: "because these still lead to it"}[tc.unsure]; !strings.Contains(out, want) {
				t.Errorf("want %q\n%s", want, out)
			}
		})
	}
	// Links that do not lead there keep nothing.
	t.Run("a skill that links to itself and to the home folder's clone", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2")
		link(t, m.owner("dotfiles/letters2"), m.owner("dotfiles/letters2/again"))
		link(t, m.owner("clones/rolecall/plugin"), m.owner("dotfiles/letters2/plugin"))
		link(t, m.owner("gone"), m.owner("dotfiles/letters2/gone"))
		link(t, m.owner("dotfiles/letters2"), m.owner(".claude/skills/letters2"))
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertRemoved(before, out)
	})
}

// A client may start the program itself, and not the command that leads to it.
func TestOldInstallTellsClientsOfBothPaths(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(*oldMachine)
		want   int
	}{
		"the command is there":      {func(*oldMachine) {}, 1},
		"the command is not there":  {func(m *oldMachine) { must(m.t, os.Remove(m.command())) }, 1},
		"only the command is there": {func(m *oldMachine) { must(m.t, os.RemoveAll(m.program(""))); m.leave("rolecall.previous", "v0.11.2") }, 1},
		"nothing goes":              {func(m *oldMachine) { write(m.t, m.program("rolecall"), "#!/bin/sh\necho rolecall vmine\n", 0o755) }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			tc.change(m)
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			said := 0
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "AI client") && names(line, m.command()) && names(line, m.program("rolecall")) && names(line, m.system("usr/bin/rolecall")) {
					said++
				}
			}
			if said != tc.want {
				t.Errorf("told %d times, want %d\n%s", said, tc.want, out)
			}
		})
	}
	t.Run("nothing goes the second time", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		_, _ = m.installV1()
		if out, err := m.installV1(); err != nil || strings.Contains(out, "AI client starts") {
			t.Errorf("%v\n%s", err, out)
		}
	})
	// Stopped once the command is gone, the next run still says it: the first may not have.
	t.Run("the next run ends it", func(t *testing.T) {
		t.Parallel()
		steps := wholeRun(t, newSmallOldInstall)
		at := 1 + slices.IndexFunc(steps, func(step []string) bool { return slices.Contains(step, ".local/bin/rolecall") })
		m := newSmallOldInstall(t)
		m.stopAt(at+1, "kill")
		if out, err := m.installV1(); err == nil {
			t.Fatalf("the first run was not stopped\n%s", out)
		}
		m.stopAt(0, "")
		out, err := m.installV1()
		if err != nil || !strings.Contains(out, m.program("rolecall")+" by") {
			t.Errorf("%v\n%s", err, out)
		}
	})
}

// A package manager can install the package whole and still report an error.
func TestOldInstallAFailedInstallDoesNotContradictItself(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	m.stub("sudo", m.sudoScript(m.unpack()+"; exit 1"))
	before := m.snapshot()
	out, err := m.installV1()
	if err == nil {
		t.Errorf("the package manager failed, and the install reports success\n%s", out)
	}
	m.assertNothingGoes(before, out, `(?i)clean-up .*skipped`)
	if !strings.Contains(out, "is installed.") || strings.Contains(out, "did not install") {
		t.Errorf("what is installed is not said, or is denied\n%s", out)
	}
}

// With bin and share in one folder, the command and the program folder would have one name.
func TestOldInstallNoguiRefusesOneFolderForBinAndShare(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		links map[string]string // below the prefix, to a path on the other disk
		list  bool
	}{
		"both lead there":               {map[string]string{"share": "one", "bin": "one"}, true},
		"both lead there, for 0.x":      {map[string]string{"share": "one", "bin": "one"}, false},
		"bin is in the program folder":  {map[string]string{"share": "one", "bin": "one/rolecall"}, true},
		"bin is deep in it":             {map[string]string{"share": "one", "bin": "one/rolecall/plugin"}, true},
		"share is where the command is": {map[string]string{"share": "one/rolecall", "bin": "one"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.usePrefix(m.owner("apps"))
			for at, to := range tc.links {
				must(t, os.MkdirAll(m.disk(to), 0o755))
				link(t, m.disk(to), filepath.Join(m.prefix, at))
			}
			files, version := m.noguiFiles(newVersion), newVersion
			if tc.list {
				files[releasedList] = oldReleaseList(t)
			} else {
				files["rolecall"], version = saying("rolecall 0.12.0"), "v0.12.0"
			}
			m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, files))
			before := m.snapshot()
			out, err := m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+version)
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			m.assertSame(before, out)
			if !strings.Contains(out, "are one folder") && !strings.Contains(out, "the place of both the command and the program") {
				t.Errorf("want to be told which folders are in each other's way\n%s", out)
			}
		})
	}
}

// A 0.x desktop release puts its launcher and icon back at each update, but not over the Owner's.
func TestOldInstall0xKeepsALauncherTheOwnerChanged(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(string) string{
		"a line of its own":  func(entry string) string { return entry + "Categories=Mine;\n" },
		"another way to run": func(entry string) string { return strings.Replace(entry, "Exec=", "Exec=env GSK_RENDERER=gl ", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			files := map[string]string{"plugin/README.md": "The Plugin", appID + ".desktop": oldContent("v0.11.2", appID+".desktop"), appID + ".svg": "<svg/>"}
			install := func(version string) string {
				t.Helper()
				files["rolecall"] = saying("rolecall " + version)
				m.publish("rolecall_linux_amd64.tar.gz", archive(t, files))
				out, err := m.installV1("ROLECALL_VERSION=v" + version)
				if err != nil {
					t.Fatalf("install: %v\n%s", err, out)
				}
				return out
			}
			install("0.12.0")
			entry, err := os.ReadFile(m.launcher())
			must(t, err)
			mine := map[string]string{m.launcher(): change(string(entry)), m.icon(): "<svg>mine</svg>"}
			for path, content := range mine {
				write(t, path, content, 0o644)
			}
			out := install("0.12.1")
			for path, content := range mine {
				if got, err := os.ReadFile(path); err != nil || string(got) != content {
					t.Errorf("%s was replaced: %q %v\n%s", path, got, err, out)
				}
				m.assertNamed(path, out)
			}
			// One that nobody changed is replaced.
			write(t, m.launcher(), string(entry), 0o644)
			files[appID+".desktop"] += "Keywords=jobs;\n"
			install("0.12.2")
			if got, err := os.ReadFile(m.launcher()); err != nil || !strings.Contains(string(got), "Keywords=jobs;") {
				t.Errorf("the launcher was not updated: %q %v", got, err)
			}
		})
	}
}

// The #540 tests stop a run at each step. This is the step that gives the command its new target.
func TestOldInstallNoguiReplacesAnOldKindOfCommandLink(t *testing.T) {
	t.Parallel()
	prepare := func(t *testing.T) *oldMachine {
		m := newOldMachine(t)
		moveFolder(t, m.prefix+"/share", m.disk("dotfiles/share"))
		m.installOld("v0.11.2", smallRelease...)
		must(t, os.RemoveAll(m.command()))
		link(t, m.prefix+"/share/rolecall/rolecall", m.command())
		m.stopAt(0, "")
		return m
	}
	m := prepare(t)
	if out, err := m.upgradeNogui(newVersion); err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	at := 1 + slices.IndexFunc(m.stepsTaken(), func(step []string) bool { return slices.Contains(step, m.command()) })
	if at == 0 {
		t.Fatalf("the command was replaced without a step: %q", m.stepsTaken())
	}
	if got, err := os.Readlink(m.command()); err != nil || got != m.disk("dotfiles/share/rolecall/rolecall") {
		t.Errorf("the command leads to %q, %v", got, err)
	}
	for _, how := range []string{"kill", "fail"} {
		t.Run(how+" at step "+strconv.Itoa(at), func(t *testing.T) {
			t.Parallel()
			m := prepare(t)
			m.stopAt(at, how)
			first, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the first run to fail\n%s", first)
			}
			if got, err := m.byName(); err != nil || got != "rolecall "+newVersion {
				t.Errorf("rolecall by name gives %q, %v\n%s", got, err, first)
			}
			if left, err := filepath.Glob(m.command() + ".new.[0-9]*"); how == "fail" && (err != nil || len(left) != 0) {
				t.Errorf("a link that it made for itself stays: %q %v\n%s", left, err, first)
			}
			m.stopAt(0, "")
			if out, err := m.upgradeNogui(newVersion); err != nil {
				t.Errorf("second run: %v\n%s", err, out)
			}
		})
	}
}

// Ctrl+C, a closed terminal or a stop, between the two renames.
func TestOldInstallNoguiStoppedBySignalPutsTheOldOneBack(t *testing.T) {
	t.Parallel()
	for _, signal := range []string{"HUP", "INT", "TERM"} {
		t.Run(signal, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			// The script's own process is the parent of this mv. Nothing asks mv to end well.
			m.stub("mv", moved+`case "$to" in */share/rolecall) [ -e '`+m.steps+`/once' ] || { : > '`+m.steps+`/once'; kill -`+signal+` "$PPID"; exit 1; } ;; esac
exec `+realTool(t, "mv")+` "$@"`)
			before := m.snapshot()
			out, err := m.upgradeNogui(newVersion)
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			m.assertSame(before, out)
		})
	}
}

// The parts of an update work only for the program that the script puts in place. From a copy of it
// somewhere else, they change nothing.
func TestOldInstallNoguiStaysWhenRunFromACopy(t *testing.T) {
	t.Parallel()
	for _, part := range []string{"tidy", "link"} {
		t.Run(part, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			m.leave("rolecall.previous", "v0.11.2", smallRelease...)
			must(t, os.Remove(m.command()))
			copied := filepath.Join(m.dir, "copied")
			write(t, filepath.Join(copied, "rolecall"), m.noguiFiles(newVersion)["rolecall"], 0o755)
			write(t, filepath.Join(copied, releasedList), oldReleaseList(t), 0o644)
			before := m.snapshot()
			out, err := m.runInside(filepath.Join(copied, "rolecall"), "old-install", part, m.prefix+"/share", m.prefix+"/bin")
			if err == nil || !strings.Contains(out, "only the install script runs this") {
				t.Errorf("want to be told why it does nothing: %v\n%s", err, out)
			}
			m.compare(before, m.snapshot(), out)
		})
	}
}
