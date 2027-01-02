package scripts_test

import (
	"bufio"
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

// These tests are the contract for #541: what happens to the program that the 0.x install script
// put in the home folder, once the V1 system package is installed. Losing an Owner's file is the
// worst outcome, so where a case is unclear nothing goes, and the Owner is told why.
//
//   - A folder is an old install only if its program is one that Rolecall released. Only files that
//     are byte for byte what that same release had at that same path go. The launcher is compared with
//     its Exec line as the script would write it. The same holds for what a stopped install left.
//   - Each file is checked again immediately before it goes: its content, and that no folder on the way
//     has become a link. A change in the instant between that last check and the deletion itself cannot
//     be caught by these tests, and they do not ask for it. #541 should keep that gap short.
//   - Other files in the program folder stay, and the released ones around them go. Leaving the old
//     program is a risk too: v0.7.4 and earlier still write to a Workspace that V1 has upgraded.
//   - Nothing at all goes if V1 is not proven to work, if the old program, command or launcher is not
//     as the script left it, if a folder on the way is a link or cannot be read and changed, if the
//     Owner's settings use the program folder, if it is in a Workspace, if the old program is
//     running, or if the script does not run as the Owner.
//   - If the Owner's settings, a skill link or a client leads into the old Plugin, or the settings cannot
//     be read for certain, the plugin folder stays whole. The rest goes. The Owner is told that it
//     stayed, what leads to it and where the new one is. Nothing edits the setting, link or client.
//     The program is gone by then, so a later run does not know the folder and leaves it: deleting it
//     is up to the Owner, who must be told so.
//   - The build without a window still installs in the home folder. It stops before it changes anything,
//     or it keeps each file that the Owner changed or added.
//   - A Workspace in the program folder stops the install before anything changes, as it does today.
//   - Launcher, then command, then the rest, and the program last, because it is what shows that the
//     folder is an old install. Stopped anywhere, whatever is left still works, and the next run ends it.
//
// What the Owner is told: "Removed: PATH" for each thing that is gone (see assertReported). The tests
// look for paths elsewhere, and leave the wording to #541.

func TestOldInstallIsReplaced(t *testing.T) {
	pending541(t)
	t.Parallel()
	nogui := slices.DeleteFunc(oldReleaseFiles(t, "v0.11.2"), func(path string) bool { return strings.HasPrefix(path, appID) })
	for name, tc := range map[string]struct {
		tag   string
		paths []string
	}{
		"v0.7.4, before the launcher": {tag: "v0.7.4"},
		"v0.10.1":                     {tag: "v0.10.1"},
		"v0.11.2":                     {tag: "v0.11.2"},
		"v0.11.2 without a window":    {tag: "v0.11.2", paths: nogui},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			must(t, os.CopyFS(m.owner("real-workspace"), os.DirFS("../../fixtures/old-releases/v0.10.1")))
			m.installOld(tc.tag, tc.paths...)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertRemoved(before, out)

			// Running it again finds nothing to do, and does not claim that it did anything.
			after := m.snapshot()
			out, err = m.installV1()
			if err != nil || len(told(out, "Removed")) != 0 || len(told(out, "Kept")) != 0 {
				t.Errorf("second run: %v\n%s", err, out)
			}
			m.assertSame(after, out)
		})
	}
}

func TestOldInstallNothingToReplaceSaysNothing(t *testing.T) {
	pending541(t)
	t.Parallel()
	m := newOldMachine(t)
	before := m.snapshot()
	out, err := m.installV1()
	if err != nil || strings.Contains(out, "emoved") || len(told(out, "Kept")) != 0 {
		t.Errorf("want a plain install: %v\n%s", err, out)
	}
	m.assertSame(before, out)
}

// The V1 build without a window still installs in the home folder. It must not remove itself.
func TestOldInstallNoguiV1StaysInTheHomeFolder(t *testing.T) {
	pending541(t)
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	m.publishNogui()
	out, err := m.installV1("ROLECALL_VARIANT=nogui")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.assertNoguiWorks(out)
}

var noguiFiles = map[string]string{
	"rolecall": "#!/bin/sh\necho rolecall " + newVersion + "\n", "LICENSE": "The V1 licence", "README.md": "The V1 guide",
	"plugin/README.md": "The V1 Plugin", "plugin/templates/brand.typ": "The V1 template",
}

// publishNogui releases the V1 build without a window. Its archive has the list of old files too, so
// that the script can tell a file the Owner changed.
func (m *oldMachine) publishNogui() {
	m.t.Helper()
	files := maps.Clone(noguiFiles)
	files[releasedList] = oldReleaseList(m.t)
	m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(m.t, files))
}

// assertNoguiWorks is for an install that reports success: V1 is what starts by name and by its full
// path, and each of its files is there. At a path the Owner changed, V1's file or the Owner's may be.
func (m *oldMachine) assertNoguiWorks(out string, changed ...string) {
	m.t.Helper()
	if got, err := m.byName(); err != nil || got != "rolecall "+newVersion {
		m.t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
	}
	if got, err := m.runInside(m.program("rolecall"), "--version"); err != nil || got != "rolecall "+newVersion {
		m.t.Errorf("the installed program gives %q, %v\n%s", got, err, out)
	}
	for path, want := range noguiFiles {
		got, err := os.ReadFile(m.program(path))
		if err != nil || string(got) != want && !slices.Contains(changed, m.program(path)) {
			m.t.Errorf("%s is not the one of V1: %q, %v\n%s", path, got, err, out)
		}
	}
}

// An install without a window replaces the program folder as a whole, and today what the Owner changed
// or added there goes with it. It may stop before it changes anything and say why. Or it may finish and
// keep each of those files: where it was, or as a copy of its own in another place that it names. Either
// way a command stays that works. So it may keep the Owner's own command in place only if that starts V1.
func TestOldInstallNoguiKeepsTheOwnersFiles(t *testing.T) {
	pending541(t)
	t.Parallel()
	settings := "theme = \"dark\"\n"
	for name, tc := range map[string]struct {
		files map[string]string // by path in the home folder
		env   []string
		// inPlace is for a file that Rolecall itself looks for there.
		inPlace bool
	}{
		// With XDG_CONFIG_HOME set to the share folder, Rolecall keeps its settings in the program folder.
		"settings in use":   {files: map[string]string{".local/share/rolecall/config.toml": settings}, env: []string{"XDG_CONFIG_HOME=.local/share"}, inPlace: true},
		"settings":          {files: map[string]string{".local/share/rolecall/config.toml": settings}},
		"settings below it": {files: map[string]string{".local/share/rolecall/mine/config.toml": settings, ".local/share/rolecall/plugin/config.toml": settings}},
		"settings in the previous folder": {files: map[string]string{
			".local/share/rolecall.previous/config.toml": settings, ".local/share/rolecall.previous/mine/config.toml": settings,
		}},
		"settings in the new folder": {files: map[string]string{
			".local/share/rolecall.new/config.toml": settings, ".local/share/rolecall.new/mine/config.toml": settings,
		}},
		"changed template": {files: map[string]string{".local/share/rolecall/plugin/templates/brand.typ": "my colours"}},
		"changed files in the other folders": {files: map[string]string{
			".local/share/rolecall.previous/README.md": "my notes", ".local/share/rolecall.new/README.md": "my notes",
		}},
		"added files": {files: map[string]string{
			".local/share/rolecall/notes.md": "mine", ".local/share/rolecall/.hidden": "mine",
			".local/share/rolecall/cv/cv.md": "A fictional CV", ".local/share/rolecall/plugin/templates/mine.typ": "mine",
		}},
		"the Owner's build": {files: map[string]string{".local/share/rolecall/rolecall": "#!/bin/sh\necho rolecall vdev\n"}},
		// A copy by name alone would leave one of the three.
		"same names in all three folders": {files: map[string]string{
			".local/share/rolecall/config.toml": settings, ".local/share/rolecall/mine/notes.md": "mine",
			".local/share/rolecall.previous/config.toml": settings, ".local/share/rolecall.previous/mine/notes.md": "mine",
			".local/share/rolecall.new/config.toml": settings, ".local/share/rolecall.new/mine/notes.md": "mine",
		}},
		"the Owner's command for another build": {files: map[string]string{".local/bin/rolecall": "#!/bin/sh\necho rolecall vdev\n"}},
		"the Owner's command": {files: map[string]string{
			".local/bin/rolecall": "#!/bin/sh\nGSK_RENDERER=gl exec \"$HOME/.local/share/rolecall/rolecall\" \"$@\"\n",
		}},
		"changed launcher": {files: map[string]string{
			".local/share/applications/" + appID + ".desktop": strings.Replace(oldContent("v0.11.2", appID+".desktop"), "Exec=", "Exec=/opt/mine/start ", 1),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			m.leave("rolecall.previous", "v0.10.1", "rolecall", "README.md")
			m.leave("rolecall.new", "v0.11.2", "rolecall", "README.md")
			for path, content := range tc.files {
				if info, err := os.Lstat(m.owner(path)); err == nil && !info.Mode().IsRegular() {
					must(t, os.Remove(m.owner(path)))
				}
				// Each file has contents of its own, so that one copy cannot pass for two files. Only the Exec
				// line of the launcher may differ, because the old script overlooks a change there.
				if m.owner(path) != m.launcher() {
					content = strings.TrimSuffix(content, "\n") + "\n# " + path + "\n"
				}
				write(t, m.owner(path), content, 0o755)
			}
			before := m.snapshot()
			var changed []string
			for path := range tc.files {
				changed = append(changed, m.owner(path))
				for other, entry := range before {
					if key := m.key(m.owner(path)); other != key && entry == before[key] {
						t.Fatalf("%s and %s are the same, so a copy of one could pass for the other", key, other)
					}
				}
			}
			m.publishNogui()
			env := []string{"ROLECALL_VARIANT=nogui"}
			for _, setting := range tc.env {
				name, folder, _ := strings.Cut(setting, "=")
				env = append(env, name+"="+m.owner(folder))
			}
			out, err := m.installV1(env...)
			if err != nil {
				m.assertSame(before, out)
				if !slices.ContainsFunc(changed, func(path string) bool { return strings.Contains(out, path) }) {
					t.Errorf("the Owner is not told which file stopped the install\n%s", out)
				}
				return
			}
			m.assertNoguiWorks(out, changed...)
			after := m.snapshot()
			for key, entry := range before {
				full := filepath.Join(m.dir, key)
				_, installed := m.installed[key]
				owners := slices.Contains(changed, full)
				if after[key] == entry || !owners && (installed || m.programFolder(full) != "") {
					continue
				}
				if !owners {
					t.Errorf("%s was changed: %s\n%s", full, cmp.Or(after[key], "it is gone"), out)
					continue
				}
				if tc.inPlace || !slices.ContainsFunc(slices.Collect(maps.Keys(after)), func(copied string) bool {
					_, was := before[copied]
					return !was && after[copied] == entry && slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool {
						return names(line, filepath.Join(m.dir, copied))
					})
				}) {
					t.Errorf("%s is gone, and no copy of it is named\n%s", full, out)
				}
			}
		})
	}
}

func TestOldInstallInACustomPrefix(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, prefix := range map[string]string{
		"plain":          "apps",
		"spaces":         "my apps/job  search",
		"leading dash":   "-rf apps",
		"shell":          `it's $HOME "quoted"; rm -rf ~`,
		"pattern":        "[a]*?",
		"trailing slash": "apps/",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.usePrefix(m.home + "/" + prefix)
			// Another copy in the usual place is not the one the Owner asked about.
			write(t, m.owner(".local/share/rolecall/rolecall"), "my own build", 0o755)
			// What a careless reading of the prefix would reach.
			write(t, m.owner("my/share/rolecall/README.md"), oldContent("v0.11.2", "README.md"), 0o644)
			write(t, m.owner("a/share/rolecall/README.md"), oldContent("v0.11.2", "README.md"), 0o644)
			m.installOld("v0.11.2")
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.prefix = filepath.Clean(m.prefix)
			m.assertRemoved(before, out)
		})
	}

	// Only ROLECALL_PREFIX or the usual place say where to look. Another copy is named, not removed.
	t.Run("not named by the Owner", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.usePrefix(m.owner("apps"))
		m.installOld("v0.11.2")
		m.setPrefix = false
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertSame(before, out)
		if !strings.Contains(out, m.command()) || len(told(out, "Removed")) != 0 {
			t.Errorf("want the other command named\n%s", out)
		}
	})
}

// The home folder itself is often reached through a link, such as /home on another disk.
func TestOldInstallHomeOnAnotherDisk(t *testing.T) {
	pending541(t)
	t.Parallel()
	m := newOldMachine(t)
	owners := filepath.Join(m.dir, "owners")
	must(t, os.Mkdir(owners, 0o755))
	must(t, os.Rename(m.home, filepath.Join(owners, "home")))
	link(t, owners, filepath.Join(m.dir, "link"))
	m.home = filepath.Join(m.dir, "link", "home")
	m.prefix = m.owner(".local")
	m.installOld("v0.11.2")
	before := m.snapshot()
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.assertRemoved(before, out)
}

// What an old script leaves when it is stopped.
func TestOldInstallLeftoversOfAStoppedInstall(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, tc := range map[string]struct {
		leave func(*oldMachine)
		kept  []string
	}{
		"old release beside the program": {leave: func(m *oldMachine) { m.leave("rolecall.previous", "v0.10.1") }},
		"new release beside the program": {leave: func(m *oldMachine) { m.leave("rolecall.new", "v0.11.2") }},
		"new command": {leave: func(m *oldMachine) {
			m.record(func() { link(m.t, m.program("rolecall"), m.command()+".new.4711") })
		}},
		"between the two renames": {leave: func(m *oldMachine) {
			must(m.t, os.RemoveAll(m.program("")))
			m.leave("rolecall.previous", "v0.11.2")
			m.leave("rolecall.new", "v0.11.2")
		}},
		// Nothing shows that these are old installs.
		"old release without its program": {
			leave: func(m *oldMachine) { m.leave("rolecall.previous", "v0.10.1", "README.md", "plugin/README.md") },
			kept:  []string{".local/share/rolecall.previous"},
		},
		"new release with another program": {
			leave: func(m *oldMachine) {
				m.leave("rolecall.new", "v0.11.2")
				write(m.t, m.owner(".local/share/rolecall.new/rolecall"), "#!/bin/sh\necho rolecall vdev\n", 0o755)
			},
			kept: []string{".local/share/rolecall.new"},
		},
		"another release's file in the old one": {
			leave: func(m *oldMachine) {
				m.leave("rolecall.previous", "v0.10.1")
				write(m.t, m.owner(".local/share/rolecall.previous/README.md"), oldContent("v0.11.2", "README.md"), 0o644)
			},
			kept: []string{".local/share/rolecall.previous/README.md"},
		},
		"half a staged file": {
			leave: func(m *oldMachine) {
				m.leave("rolecall.new", "v0.11.2")
				write(m.t, m.owner(".local/share/rolecall.new/plugin/README.md"), "Released in v0.1", 0o644)
			},
			kept: []string{".local/share/rolecall.new/plugin/README.md"},
		},
		"with the Owner's file in them": {
			leave: func(m *oldMachine) {
				m.leave("rolecall.previous", "v0.10.1")
				m.leave("rolecall.new", "v0.11.2")
				write(m.t, m.owner(".local/share/rolecall.previous/notes.md"), "mine", 0o644)
				write(m.t, m.owner(".local/share/rolecall.new/plugin/templates/mine.typ"), "mine", 0o644)
			},
			kept: []string{".local/share/rolecall.previous/notes.md", ".local/share/rolecall.new/plugin/templates/mine.typ"},
		},
		"a name the script never used": {leave: func(m *oldMachine) {
			write(m.t, m.owner(".local/bin/rolecall.new.mine"), "mine", 0o755)
			link(m.t, m.owner("Documents/cv.md"), m.owner(".local/bin/rolecall.new.12"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			tc.leave(m)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertRemoved(before, out, m.owners(tc.kept)...)
		})
	}
}

// owners are paths in the home folder, in full.
func (m *oldMachine) owners(paths []string) []string {
	var full []string
	for _, path := range paths {
		full = append(full, m.owner(path))
	}
	return full
}

// V1 must be proven to work before anything goes. The old command is first on the PATH, so asking
// `rolecall` by name proves nothing.
func TestOldInstallStaysUntilV1Works(t *testing.T) {
	pending541(t)
	t.Parallel()
	replace := func(path, content string, mode os.FileMode) func(*oldMachine) {
		return func(m *oldMachine) { write(m.t, m.packaged(path), content, mode) }
	}
	remove := func(path string) func(*oldMachine) {
		return func(m *oldMachine) { must(m.t, os.RemoveAll(m.packaged(path))) }
	}
	folder := func(path string) func(*oldMachine) {
		return func(m *oldMachine) {
			must(m.t, os.Remove(m.packaged(path)))
			must(m.t, os.Mkdir(m.packaged(path), 0o755))
		}
	}
	for name, breakV1 := range map[string]func(*oldMachine){
		"apt fails": func(m *oldMachine) { m.stub("sudo", m.sudoScript("exit 1")) },
		"apt fails after unpacking": func(m *oldMachine) {
			m.stub("sudo", m.sudoScript(m.unpack()+"; exit 1"))
		},
		"apt installs nothing":         func(m *oldMachine) { m.stub("sudo", m.sudoScript("exit 0")) },
		"no command":                   remove("usr/bin/rolecall"),
		"no program":                   remove("opt/rolecall/rolecall"),
		"no window":                    remove("opt/rolecall/rolecall-desktop"),
		"no Plugin":                    remove("opt/rolecall/plugin"),
		"empty Plugin":                 remove("opt/rolecall/plugin/README.md"),
		"program is a folder":          folder("opt/rolecall/rolecall"),
		"window is a folder":           folder("opt/rolecall/rolecall-desktop"),
		"window may not run":           replace("opt/rolecall/rolecall-desktop", "#!/bin/sh\n", 0o644),
		"no list of released files":    remove("opt/rolecall/" + releasedList),
		"empty list of released files": replace("opt/rolecall/"+releasedList, "", 0o644),
		"damaged list":                 replace("opt/rolecall/"+releasedList, "404: Not Found\n", 0o644),
		"program does not start":       replace("opt/rolecall/rolecall", "#!/bin/sh\necho 'cannot open shared object file' >&2\nexit 127\n", 0o755),
		"program fails but answers":    replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall "+newVersion+"\nexit 1\n", 0o755),
		"program may not run":          replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall "+newVersion+"\n", 0o644),
		"program is an old version":    replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall v0.8.0\n", 0o755),
		"program is another V1":        replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall v1.0.1\n", 0o755),
		"program is a preview":         replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall "+newVersion+"-preview.1\n", 0o755),
		"program says nothing":         replace("opt/rolecall/rolecall", "#!/bin/sh\n", 0o755),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			breakV1(m)
			before := m.snapshot()
			out, err := m.installV1()
			m.assertSame(before, out)
			m.assertHonest(before, out)
			if strings.HasPrefix(name, "apt fails") {
				if err == nil {
					t.Errorf("the install failed and reports success\n%s", out)
				}
				return // today's message says that the package could not be installed
			}
			m.assertToldNothingGoes(out)
		})
	}
}

// Files in the program folder that the old script did not put there, or that the Owner changed.
// They stay, they are named, and the released files around them go.
func TestOldInstallKeepsTheOwnersFilesInTheProgramFolder(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, tc := range map[string]struct {
		tag    string
		change func(m *oldMachine)
		kept   []string
	}{
		"changed template": {
			change: func(m *oldMachine) { write(m.t, m.program("plugin/templates/brand.typ"), "my colours", 0o644) },
			kept:   []string{"plugin/templates/brand.typ"},
		},
		"one byte added": {
			change: func(m *oldMachine) {
				write(m.t, m.program("README.md"), oldContent("v0.11.2", "README.md")+"\n", 0o644)
			},
			kept: []string{"README.md"},
		},
		"same size and time": {
			change: func(m *oldMachine) {
				path := m.program("plugin/writing-rules.md")
				info, err := os.Stat(path)
				must(m.t, err)
				write(m.t, path, strings.Repeat("x", int(info.Size())), 0o644)
				must(m.t, os.Chtimes(path, info.ModTime(), info.ModTime()))
			},
			kept: []string{"plugin/writing-rules.md"},
		},
		"emptied file": {
			change: func(m *oldMachine) { write(m.t, m.program("LICENSE"), "", 0o644) },
			kept:   []string{"LICENSE"},
		},
		"new files": {
			change: func(m *oldMachine) {
				write(m.t, m.program("notes.md"), "mine", 0o644)
				write(m.t, m.program("plugin/templates/fonts/Mine.ttf"), "mine", 0o644)
				write(m.t, m.program("cv/cv.md"), "A fictional CV", 0o644)
				write(m.t, m.program(".hidden"), "mine", 0o600)
			},
			kept: []string{"notes.md", "plugin/templates/fonts/Mine.ttf", "cv/cv.md", ".hidden"},
		},
		"config.toml": {
			change: func(m *oldMachine) { write(m.t, m.program("config.toml"), "theme = \"dark\"\n", 0o600) },
			kept:   []string{"config.toml"},
		},
		"copies of released files under other names": {
			change: func(m *oldMachine) {
				write(m.t, m.program("README-copy.md"), oldContent("v0.11.2", "README.md"), 0o644)
				write(m.t, m.program("plugin/LICENSE"), oldContent("v0.11.2", "LICENSE"), 0o644)
			},
			kept: []string{"README-copy.md", "plugin/LICENSE"},
		},
		"another release's file": {
			change: func(m *oldMachine) {
				write(m.t, m.program("plugin/templates/brand.typ"), oldContent("v0.7.4", "plugin/templates/brand.typ"), 0o644)
			},
			kept: []string{"plugin/templates/brand.typ"},
		},
		"file that only another release had": {
			change: func(m *oldMachine) {
				write(m.t, m.program("plugin/scripts/contact.py"), oldContent("v0.7.4", "plugin/scripts/contact.py"), 0o644)
			},
			kept: []string{"plugin/scripts/contact.py"},
		},
		"another file's released content": {
			change: func(m *oldMachine) { write(m.t, m.program("README.md"), oldContent("v0.11.2", "LICENSE"), 0o644) },
			kept:   []string{"README.md"},
		},
		"empty folder": {
			change: func(m *oldMachine) { must(m.t, os.Mkdir(m.program("plugin/mine"), 0o755)) },
			kept:   []string{"plugin/mine"},
		},
		"folder in place of a file": {
			change: func(m *oldMachine) {
				must(m.t, os.Remove(m.program("LICENSE")))
				write(m.t, m.program("LICENSE/cv.md"), "A fictional CV", 0o644)
			},
			kept: []string{"LICENSE/cv.md"},
		},
		"file in place of a folder": {
			change: func(m *oldMachine) {
				must(m.t, os.RemoveAll(m.program("plugin")))
				write(m.t, m.program("plugin"), "mine", 0o644)
			},
			kept: []string{"plugin"},
		},
		"pipe in place of a file": {
			change: func(m *oldMachine) {
				must(m.t, os.Remove(m.program("README.md")))
				must(m.t, syscall.Mkfifo(m.program("README.md"), 0o600))
			},
			kept: []string{"README.md"},
		},
		"names that commands misread": {
			change: func(m *oldMachine) {
				for _, name := range []string{"-rf", "--", "*", " ", "a  b ", "$(rm -rf .)", "plugin/-delete", "plugin/`rm x`", "\\", "plugin/README.md\\n"} {
					write(m.t, m.program(name), "mine", 0o644)
				}
			},
			kept: []string{"-rf", "--", "*", "$(rm -rf .)", "plugin/-delete"},
		},
		// Listed one path a line, this folder names the Owner's CV and other files as lines of their own.
		"line breaks in names": {
			change: func(m *oldMachine) {
				write(m.t, m.program("a\n"+m.owner("Documents/cv.md")), "mine", 0o644)
				write(m.t, m.program("b\nREADME.md"), "mine", 0o644)
				write(m.t, m.program("plugin\n/README.md"), "mine", 0o644)
			},
			kept: []string{"b"},
		},
		// v0.7.4 had AI clients run Python scripts here, which leaves compiled copies.
		"compiled Python": {
			tag: "v0.7.4",
			change: func(m *oldMachine) {
				write(m.t, m.program("plugin/scripts/__pycache__/meta.cpython-314.pyc"), "compiled", 0o644)
			},
			kept: []string{"plugin/scripts/__pycache__/meta.cpython-314.pyc"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			tag := tc.tag
			if tag == "" {
				tag = "v0.11.2"
			}
			m.installOld(tag)
			tc.change(m)
			before := m.snapshot()
			out, _ := m.installV1()
			var kept []string
			for _, path := range tc.kept {
				kept = append(kept, m.program(path))
			}
			m.assertRemoved(before, out, kept...)
		})
	}

	// An icon the Owner changed or linked stays too. Nothing depends on it.
	for name, change := range map[string]func(m *oldMachine){
		"changed icon": func(m *oldMachine) { write(m.t, m.icon(), "<svg>mine</svg>", 0o644) },
		"linked icon":  func(m *oldMachine) { moveAndLink(m.t, m.icon(), m.owner("Documents/rolecall.svg")) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			change(m)
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertRemoved(before, out, m.icon())
		})
	}
}

// Files that match a release are not an old install. Without a recognised program they may be
// copies the Owner made.
func TestOldInstallStaysWithoutARecognisedProgram(t *testing.T) {
	pending541(t)
	t.Parallel()
	only := func(keep ...string) func(*oldMachine) {
		return func(m *oldMachine) {
			for path, entry := range m.installed {
				full := filepath.Join(m.dir, path)
				if !strings.HasPrefix(entry, "d") && !slices.Contains(keep, strings.TrimPrefix(full, m.prefix+"/")) {
					must(m.t, os.Remove(full))
				}
			}
			// Without a file in it, the program folder is gone too, as after a deletion by hand.
			if !slices.ContainsFunc(keep, func(path string) bool { return within(path, "share/rolecall") }) {
				must(m.t, os.RemoveAll(m.program("")))
			}
		}
	}
	launcher, icon := "share/applications/"+appID+".desktop", "share/icons/hicolor/scalable/apps/"+appID+".svg"
	for name, tc := range map[string]struct {
		change  func(*oldMachine)
		because string
	}{
		"one file":             {only("share/rolecall/LICENSE"), "share/rolecall"},
		"the Plugin":           {only("share/rolecall/plugin/README.md", "share/rolecall/plugin/templates/brand.typ"), "share/rolecall"},
		"launcher":             {only(launcher), launcher},
		"icon":                 {only(icon), icon},
		"command":              {only("bin/rolecall"), "bin/rolecall"},
		"launcher and command": {only(launcher, "bin/rolecall"), "bin/rolecall"},
		"all but the program":  {func(m *oldMachine) { must(m.t, os.Remove(m.program("rolecall"))) }, "share/rolecall"},
		"program, in a leftover": {func(m *oldMachine) {
			must(m.t, os.Remove(m.program("rolecall")))
			m.leave("rolecall.previous", "v0.10.1")
		}, "share/rolecall"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			tc.change(m)
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertSame(before, out)
			m.assertToldNothingGoes(out)
			if !strings.Contains(out, filepath.Join(m.prefix, tc.because)) {
				t.Errorf("the Owner is not told about %s\n%s", tc.because, out)
			}
		})
	}
}

// A Workspace or backup in a folder the script would delete from stops it before sudo asks for a
// password, as it does today.
func TestOldInstallStopsForAWorkspaceInTheProgramFolder(t *testing.T) {
	pending541(t)
	t.Parallel()
	for _, data := range []string{
		"rolecall/rolecall.sqlite",
		"rolecall/workspace.json",
		"rolecall/mine/rolecall.sqlite",
		"rolecall/plugin/templates/my jobs/.hidden/workspace.json",
		"rolecall/workspace-backup-v5-20261229-101500/rolecall.sqlite",
		"rolecall.previous/mine/rolecall.sqlite",
		"rolecall.new/mine/workspace.json",
		"rolecall/line\nbreak/rolecall.sqlite",
	} {
		t.Run(data, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			path := m.owner(".local/share/" + data)
			write(t, path, "fictional records", 0o600)
			write(t, filepath.Join(filepath.Dir(path), "cv.md"), "A fictional CV", 0o600)
			// A Workspace reached by a friendlier name is still in the program folder.
			link(t, filepath.Dir(path), m.owner("jobs"))
			before := m.snapshot()
			out, err := m.installV1()
			if err == nil {
				t.Errorf("want the install to stop\n%s", out)
			}
			because := filepath.Dir(path)
			if strings.Contains(data, "\n") {
				because = m.program("") // a name on two lines may be cut short
			}
			m.assertNothingGoes(before, out, because)
			if exists(m.sudoLog) {
				t.Errorf("the package was installed before the check\n%s", out)
			}
		})
	}
}

// The program folder is in a Workspace, or the Owner's settings lead to it.
func TestOldInstallStaysWhenTheOwnersDataOrSettingsUseIt(t *testing.T) {
	pending541(t)
	t.Parallel()
	settings := func(line string) func(*oldMachine) {
		return func(m *oldMachine) { write(m.t, m.owner(".config/rolecall/config.toml"), line+"\n", 0o600) }
	}
	for name, tc := range map[string]struct {
		use     func(*oldMachine)
		setting string
		because string
	}{
		"Workspace is the home folder":    {use: func(m *oldMachine) { write(m.t, m.owner("rolecall.sqlite"), "records", 0o600) }},
		"Workspace is the prefix":         {use: func(m *oldMachine) { write(m.t, m.owner(".local/rolecall.sqlite"), "records", 0o600) }, because: ".local"},
		"old Workspace is the folder":     {use: func(m *oldMachine) { write(m.t, m.owner(".local/share/workspace.json"), "{}", 0o600) }, because: ".local/share"},
		"Workspace setting leads into it": {use: settings(`workspace = "~/.local/share/rolecall/damaged"`), because: ".config/rolecall/config.toml"},
		"setting with a dot":              {use: settings(`workspace = "~/.local/share/./rolecall/damaged"`), because: ".config/rolecall/config.toml"},
		"setting with two slashes":        {use: settings(`workspace = '~/.local//share/rolecall'`), because: ".config/rolecall/config.toml"},
		"setting that goes up":            {use: settings(`workspace = "~/Documents/../.local/share/rolecall/damaged"`), because: ".config/rolecall/config.toml"},
		"setting through a link": {
			use: func(m *oldMachine) {
				link(m.t, m.owner(".local/share"), m.owner("tools"))
				settings(`workspace = "~/tools/rolecall/damaged"`)(m)
			},
			because: ".config/rolecall/config.toml",
		},
		"settings in another folder": {
			use: func(m *oldMachine) {
				write(m.t, m.owner("settings/rolecall/config.toml"), "workspace = \""+m.program("damaged")+"\"\n", 0o600)
			},
			setting: "XDG_CONFIG_HOME=settings",
			because: "settings/rolecall/config.toml",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			tc.use(m)
			before := m.snapshot()
			var env []string
			if key, folder, ok := strings.Cut(tc.setting, "="); ok {
				env = append(env, key+"="+m.owner(folder))
			}
			out, _ := m.installV1(env...)
			m.assertNothingGoes(before, out, m.owner(tc.because))
		})
	}
}

// pluginSettings are ways to write one Plugin path in config.toml. HOME stands for the home folder.
var pluginSettings = map[string]string{
	"basic string":           `plugin = "HOME/.local/share/rolecall/plugin"`,
	"literal string":         `plugin = 'HOME/.local/share/rolecall/plugin'`,
	"short home":             `plugin = "~/.local/share/rolecall/plugin"`,
	"no spaces, a comment":   `plugin="~/.local/share/rolecall/plugin"# the old one`,
	"tabs":                   "\tplugin\t=\t\"~/.local/share/rolecall/plugin\"\t",
	"Windows line ends":      "theme = \"dark\"\r\nplugin = \"~/.local/share/rolecall/plugin\"\r",
	"escapes":                `plugin = "~/.local\u002Fshare/\U00000072olecall/plugin"`,
	"quoted key":             `"plugin" = "~/.local/share/rolecall/plugin"`,
	"literal key":            `'plugin' = "~/.local/share/rolecall/plugin"`,
	"escaped key":            `"plu\u0067in" = "~/.local/share/rolecall/plugin"`,
	"capitals in the key":    `Plugin = "~/.local/share/rolecall/plugin"`,
	"multi-line string":      "plugin = \"\"\"\n~/.local/share/rolecall/plugin\"\"\"",
	"multi-line literal":     "plugin = '''\n~/.local/share/rolecall/plugin'''",
	"line joined by a slash": "plugin = \"\"\"~/.local/share/\\\n    rolecall/plugin\"\"\"",
	"dots and slashes":       `plugin = "~/Documents/..//.local/./share/rolecall/plugin/"`,
}

// Something of the Owner's leads into the old Plugin. It would break without it, and nothing here may
// edit it, so the plugin folder stays whole.
func TestOldInstallKeepsAPluginInUse(t *testing.T) {
	pending541(t)
	t.Parallel()
	const config = ".config/rolecall/config.toml"
	type useCase struct {
		tag  string // v0.11.2 if empty
		use  func(*oldMachine)
		env  string
		from string // the file or link that leads there, or the name of a variable
		mode os.FileMode
	}
	file := func(path, content string) useCase {
		return useCase{from: path, use: func(m *oldMachine) {
			write(m.t, m.owner(path), strings.ReplaceAll(content, "HOME", m.home), 0o600)
		}}
	}
	linked := func(path, target string) useCase {
		return useCase{from: path, use: func(m *oldMachine) {
			must(m.t, os.RemoveAll(m.owner(path)))
			link(m.t, strings.ReplaceAll(target, "HOME", m.home), m.owner(path))
		}}
	}
	const plugin = "HOME/.local/share/rolecall/plugin"
	server := `{"mcpServers": {"rolecall": {"command": "rolecall", "args": ["mcp"], "env": {"ROLECALL_PLUGIN": "` + plugin + `"}}}}`
	tests := map[string]useCase{
		"variable":              {from: "ROLECALL_PLUGIN", env: "ROLECALL_PLUGIN=" + plugin},
		"variable, short home":  {from: "ROLECALL_PLUGIN", env: "ROLECALL_PLUGIN=~/.local/share/rolecall/plugin"},
		"variable, two slashes": {from: "ROLECALL_PLUGIN", env: "ROLECALL_PLUGIN=HOME/.local//share/./rolecall/plugin/"},
		"settings in another folder": {
			from: "settings/rolecall/config.toml", env: "XDG_CONFIG_HOME=HOME/settings",
			use: func(m *oldMachine) {
				write(m.t, m.owner("settings/rolecall/config.toml"), "plugin = \""+m.program("plugin")+"\"\n", 0o600)
			},
		},
		"setting through a link": {from: config, use: func(m *oldMachine) {
			link(m.t, m.owner(".local/share"), m.owner("tools"))
			write(m.t, m.owner(config), "plugin = \"~/tools/rolecall/plugin\"\n", 0o600)
		}},
		// The settings are damaged or closed, so nobody can tell what they say.
		"damaged settings": file(config, "plugin = \"~/.local/share/rolecall/plugin\ntheme = \"dark\"\n"),
		"closed settings":  {from: config, mode: 0o200, use: func(m *oldMachine) { write(m.t, m.owner(config), "plugin = \""+m.program("plugin")+"\"\n", 0o600) }},

		// docs/harnesses.md, Install the Rolecall skill.
		"skill link":            linked(".agents/skills/rolecall", plugin+"/skills/rolecall"),
		"skill link for Claude": linked(".claude/skills/rolecall", plugin+"/skills/rolecall"),
		"relative skill link":   linked(".agents/skills/rolecall", "../../.local/share/rolecall/plugin/skills/rolecall"),
		"skill link, two steps": {from: ".agents/skills/rolecall", use: func(m *oldMachine) {
			must(m.t, os.Remove(m.owner(".agents/skills/rolecall")))
			link(m.t, m.program("plugin"), m.owner("Documents/plugin"))
			link(m.t, m.owner("Documents/plugin/skills/rolecall"), m.owner(".agents/skills/rolecall"))
		}},
		"linked skills folder": linked(".agents/skills", plugin+"/skills"),
		// The guide of v0.7.4 linked each skill by itself.
		"skill link of v0.7.4": func() useCase {
			tc := linked(".agents/skills/create-profile", plugin+"/skills/create-profile")
			tc.tag = "v0.7.4"
			return tc
		}(),

		// docs/harnesses.md, the settings file of each client.
		"Claude Code": file(".claude.json", server),
		"Gemini CLI":  file(".gemini/settings.json", server),
		"Codex":       file(".codex/config.toml", "[mcp_servers.rolecall]\ncommand = \"rolecall\"\nenv = { ROLECALL_PLUGIN = \""+plugin+"\" }\n"),
		"opencode":    file(".config/opencode/opencode.json", `{"mcp": {"servers": {"rolecall": {"environment": {"ROLECALL_PLUGIN": "`+plugin+`"}}}}}`),
		"opencode with comments": file(".config/opencode/opencode.jsonc",
			`{"mcp": {"servers": {"rolecall": {"environment": {"ROLECALL_PLUGIN": "`+plugin+`"}}}}} // mine`),
		// The guides up to v0.11.2 had Owners run `claude plugin marketplace add` on the old Plugin. Claude
		// Code keeps that in these two files.
		"marketplace": {from: ".claude/plugins/known_marketplaces.json", use: func(m *oldMachine) {
			write(m.t, m.owner(".claude/plugins/known_marketplaces.json"),
				`{"rolecall": {"source": {"source": "directory", "path": "`+m.program("plugin")+`"}, "installLocation": "`+m.program("plugin")+`"}}`, 0o600)
			write(m.t, m.owner(".claude/settings.json"),
				`{"extraKnownMarketplaces": {"rolecall": {"source": {"source": "directory", "path": "`+m.program("plugin")+`"}}}}`, 0o600)
		}},
	}
	for name, line := range pluginSettings {
		tests["config.toml, "+name] = file(config, line+"\n")
	}
	check := func(t *testing.T, m *oldMachine, before snapshot, out, from string) {
		t.Helper()
		m.pluginInUse = true
		m.assertRemoved(before, out, m.program("plugin"), m.system("opt/rolecall/plugin"))
		if strings.HasPrefix(from, "ROLECALL_") {
			if !strings.Contains(out, from) {
				t.Errorf("the Owner is not told that %s leads to the old Plugin\n%s", from, out)
			}
		} else {
			m.assertNamed(m.owner(from), out)
		}
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if tc.mode != 0 && os.Getuid() == 0 {
				t.Skip("permissions do not stop root")
			}
			m := newOldMachine(t)
			m.installOld(cmp.Or(tc.tag, "v0.11.2"))
			if tc.use != nil {
				tc.use(m)
			}
			if tc.mode != 0 {
				must(t, os.Chmod(m.owner(tc.from), tc.mode))
			}
			var env []string
			if tc.env != "" {
				env = append(env, strings.ReplaceAll(tc.env, "HOME/", m.home+"/"))
			}
			before := m.snapshot()
			out, err := m.installV1(env...)
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			check(t, m, before, out, tc.from)

			// The next run cannot tell whose folder it is any more. It changes nothing.
			after := m.snapshot()
			out, err = m.installV1(env...)
			if err != nil || len(told(out, "Removed")) != 0 {
				t.Errorf("second run: %v\n%s", err, out)
			}
			m.assertSame(after, out)
		})
	}

	t.Run("linked while the package is installed", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2")
		before := m.snapshot()
		path := m.owner(".claude/skills/rolecall")
		m.meanwhile(`ln -s "`+m.program("plugin/skills/rolecall")+`" "`+path+`"`, "")
		m.duringThePackageInstall()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		maps.Copy(before, m.tree(path, path))
		check(t, m, before, out, ".claude/skills/rolecall")
	})

	// These name a Plugin, and not the old one.
	for name, line := range map[string]string{
		"no Plugin":      `plugin = ""`,
		"another Plugin": `plugin = "~/clones/rolecall/plugin"`,
		"a close name":   `plugin = "~/.local/share/rolecall/plugin-mine"`,
		"a comment":      `# plugin = """`,
	} {
		t.Run(name+" is set", func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			write(t, m.owner(config), "workspace = '"+m.owner(".rolecall/workspace")+"' # mine\n\nfollow_up_days = 7\n"+line+"\n", 0o600)
			before := m.snapshot()
			out, err := m.installV1("ROLECALL_PLUGIN=" + m.owner("clones/rolecall/plugin"))
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertRemoved(before, out)
		})
	}
}

// A folder on the way that is a link leads somewhere the Owner chose, and it may be shared.
func TestOldInstallStaysBehindALinkedFolder(t *testing.T) {
	pending541(t)
	t.Parallel()
	for _, folder := range []string{
		".local", ".local/bin", ".local/share", ".local/share/rolecall", ".local/share/applications",
		".local/share/icons", ".local/share/icons/hicolor/scalable/apps",
	} {
		for _, when := range []string{"before", "after"} {
			t.Run(folder+" linked "+when+" the old install", func(t *testing.T) {
				t.Parallel()
				m := newOldMachine(t)
				if when == "before" {
					if folder == ".local/share/rolecall" {
						t.Skip("the old script replaces a link at the program folder")
					}
					must(t, os.MkdirAll(m.owner(folder), 0o755))
					moveAndLink(t, m.owner(folder), m.disk("shared"))
				}
				m.installOld("v0.11.2")
				if when == "after" {
					moveAndLink(t, m.owner(folder), m.disk("shared"))
				}
				before := m.snapshot()
				out, _ := m.installV1()
				m.assertNothingGoes(before, out, m.owner(folder))
				m.assertWorkingRolecall(out)
			})
		}
	}

	// Every folder between the home folder and the prefix counts, and the prefix itself.
	for prefix, linked := range map[string]string{
		"apps":              "apps",
		"apps/personal":     "apps",
		"apps/mine/job/all": "apps/mine",
	} {
		t.Run("prefix "+prefix+" with "+linked+" linked", func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.usePrefix(m.owner(prefix))
			must(t, os.MkdirAll(m.disk("shared"), 0o755))
			link(t, m.disk("shared"), m.owner(linked))
			m.installOld("v0.11.2")
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertNothingGoes(before, out, m.owner(linked))
		})
	}
	t.Run("prefix on another disk, through a link", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		must(t, os.MkdirAll(m.disk("shared"), 0o755))
		link(t, m.disk("shared"), m.disk("mine"))
		m.usePrefix(m.disk("mine/apps"))
		m.installOld("v0.11.2")
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertNothingGoes(before, out, m.disk("mine"))
	})
}

// A link inside the program folder is the Owner's. It is not followed, even to a file that is the
// same as a released one.
func TestOldInstallDoesNotFollowLinksInTheProgramFolder(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(m *oldMachine)
		kept   string
	}{
		"linked file": {kept: "plugin/templates/brand.typ", change: func(m *oldMachine) {
			moveAndLink(m.t, m.program("plugin/templates/brand.typ"), m.owner("Documents/brand.typ"))
		}},
		"linked folder": {kept: "plugin/templates", change: func(m *oldMachine) {
			moveAndLink(m.t, m.program("plugin/templates"), m.owner("Documents/templates"))
		}},
		"linked Plugin": {kept: "plugin", change: func(m *oldMachine) {
			moveAndLink(m.t, m.program("plugin"), m.disk("clone/plugin"))
		}},
		"new link to a Workspace": {kept: "jobs", change: func(m *oldMachine) {
			link(m.t, m.owner(".rolecall/workspace"), m.program("jobs"))
		}},
		"new link to the home folder": {kept: "plugin/home", change: func(m *oldMachine) {
			link(m.t, m.home, m.program("plugin/home"))
		}},
		"new link to nothing": {kept: "broken", change: func(m *oldMachine) {
			link(m.t, m.owner("gone"), m.program("broken"))
		}},
		"new link to itself": {kept: "plugin/loop", change: func(m *oldMachine) {
			link(m.t, "loop", m.program("plugin/loop"))
		}},
		"linked leftover": {kept: "../rolecall.previous", change: func(m *oldMachine) {
			write(m.t, m.disk("keep/README.md"), oldContent("v0.10.1", "README.md"), 0o644)
			link(m.t, m.disk("keep"), m.owner(".local/share/rolecall.previous"))
			write(m.t, m.disk("staged/LICENSE"), oldContent("v0.11.2", "LICENSE"), 0o644)
			link(m.t, m.disk("staged"), m.owner(".local/share/rolecall.new"))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			tc.change(m)
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertRemoved(before, out, m.program(tc.kept))
		})
	}
}

// What starts the old program is not what the old script left, so something the Owner made may need
// it. Nothing goes.
func TestOldInstallStaysWhenTheOwnerChangedHowItStarts(t *testing.T) {
	pending541(t)
	t.Parallel()
	replaceCommand := func(make func(m *oldMachine)) func(*oldMachine) string {
		return func(m *oldMachine) string {
			must(m.t, os.Remove(m.command()))
			make(m)
			return m.command()
		}
	}
	editLauncher := func(old, new string) func(*oldMachine) string {
		return func(m *oldMachine) string {
			entry, err := os.ReadFile(m.launcher())
			must(m.t, err)
			changed := strings.Replace(string(entry), old, new, 1)
			if changed == string(entry) {
				m.t.Fatalf("no %q in the launcher:\n%s", old, entry)
			}
			write(m.t, m.launcher(), changed, 0o644)
			return m.launcher()
		}
	}
	for name, change := range map[string]func(*oldMachine) string{
		"command is the Owner's script": replaceCommand(func(m *oldMachine) {
			write(m.t, m.command(), "#!/bin/sh\nGSK_RENDERER=gl exec '"+m.program("rolecall")+"' \"$@\"\n", 0o755)
		}),
		"command is a copy of the program": replaceCommand(func(m *oldMachine) {
			write(m.t, m.command(), oldContent("v0.11.2", "rolecall"), 0o755)
		}),
		// The guide tells people who build from source to make this link.
		"command leads to a build from source": replaceCommand(func(m *oldMachine) {
			write(m.t, m.owner("src/rolecall/rolecall"), "#!/bin/sh\necho rolecall vdev\n", 0o755)
			link(m.t, m.owner("src/rolecall/rolecall"), m.command())
		}),
		"command leads to a copy called the same": replaceCommand(func(m *oldMachine) {
			write(m.t, m.disk("share/rolecall/rolecall"), oldContent("v0.11.2", "rolecall"), 0o755)
			link(m.t, m.disk("share/rolecall/rolecall"), m.command())
		}),
		"command leads to V1": replaceCommand(func(m *oldMachine) { link(m.t, m.system("usr/bin/rolecall"), m.command()) }),
		"command is a folder": replaceCommand(func(m *oldMachine) { write(m.t, m.command()+"/cv.md", "A fictional CV", 0o644) }),
		"program is the Owner's build": func(m *oldMachine) string {
			write(m.t, m.program("rolecall"), "#!/bin/sh\necho rolecall vdev\n", 0o755)
			return m.program("rolecall")
		},
		"program is a link": func(m *oldMachine) string {
			moveAndLink(m.t, m.program("rolecall"), m.owner("src/rolecall"))
			return m.program("rolecall")
		},
		"launcher sets the renderer":       editLauncher("Exec=", "Exec=env GSK_RENDERER=gl "),
		"launcher opens another Workspace": editLauncher("/bin/rolecall\n", "/bin/rolecall --dir other\n"),
		"launcher has another name":        editLauncher("Name=Rolecall\n", "Name=Jobs\n"),
		"launcher has a second command": func(m *oldMachine) string {
			entry, err := os.ReadFile(m.launcher())
			must(m.t, err)
			write(m.t, m.launcher(), string(entry)+"Exec="+m.command()+"\n", 0o644)
			return m.launcher()
		},
		"launcher is a link": func(m *oldMachine) string {
			moveAndLink(m.t, m.launcher(), m.owner("dotfiles/rolecall.desktop"))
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

// The place the old script used now holds the system package.
func TestOldInstallNeverRemovesTheSystemPackage(t *testing.T) {
	pending541(t)
	t.Parallel()
	t.Run("program folder links to it", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		link(t, m.system("opt/rolecall"), m.program(""))
		link(t, m.program("rolecall"), m.command())
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertNothingGoes(before, out, m.program(""))
	})
	// A package that installs to /usr/share/rolecall, as the old Arch package did, and a prefix of
	// /usr. The list would name the package's own files if a V1 file never changed.
	t.Run("prefix is /usr", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		must(t, os.MkdirAll(m.packaged("usr/share"), 0o755))
		must(t, os.Rename(m.packaged("opt/rolecall"), m.packaged("usr/share/rolecall")))
		must(t, os.Remove(m.packaged("usr/bin/rolecall")))
		// Its launcher differs from the old one, and would keep everything for that reason alone.
		must(t, os.Remove(m.packaged("usr/share/applications/"+appID+".desktop")))
		link(t, m.system("usr/share/rolecall/rolecall"), m.packaged("usr/bin/rolecall"))
		var list strings.Builder
		list.WriteString(oldReleaseList(t))
		for _, path := range []string{"rolecall", "plugin/README.md"} {
			content, err := os.ReadFile(m.packaged("usr/share/rolecall/" + path))
			must(t, err)
			fmt.Fprintf(&list, "%x  v0.99.0/%s\n", sha256.Sum256(content), path)
		}
		write(t, m.packaged("usr/share/rolecall/"+releasedList), list.String(), 0o644)
		m.usePrefix(m.system("usr"))
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertSame(before, out) // also checks every file and link of the package
		if lines := told(out, "Removed"); len(lines) != 0 {
			t.Errorf("the Owner is told something was removed: %q", lines)
		}
	})
}

// Folders and files the Owner cannot read or change. The script does not know what is there, and
// does not ask for administrator access to find out.
func TestOldInstallStaysWhenItCannotBeReadOrChanged(t *testing.T) {
	pending541(t)
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	for name, tc := range map[string]struct {
		path string
		mode os.FileMode
	}{
		"closed program folder":      {"share/rolecall", 0},
		"closed Plugin":              {"share/rolecall/plugin", 0},
		"closed folder of the Owner": {"share/rolecall/mine", 0},
		"closed file":                {"share/rolecall/LICENSE", 0},
		"names only":                 {"share/rolecall/plugin", 0o444},
		"no listing":                 {"share/rolecall/plugin", 0o311},
		"read-only program folder":   {"share/rolecall", 0o555},
		"read-only folder in it":     {"share/rolecall/plugin/templates", 0o555},
		"read-only share":            {"share", 0o555},
		"read-only bin":              {"bin", 0o555},
		"read-only launchers":        {"share/applications", 0o555},
		"read-only icons":            {"share/icons/hicolor/scalable/apps", 0o555},
		"closed leftover":            {"share/rolecall.previous", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			write(t, m.program("mine/cv.md"), "A fictional CV", 0o644)
			m.leave("rolecall.previous", "v0.10.1", "rolecall", "README.md")
			open := m.snapshot()
			path := filepath.Join(m.prefix, tc.path)
			info, err := os.Stat(path)
			must(t, err)
			must(t, os.Chmod(path, tc.mode))
			t.Cleanup(func() { _ = os.Chmod(path, info.Mode()) })
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertNothingGoes(before, out, path)
			must(t, os.Chmod(path, info.Mode()))
			m.assertSame(open, out)
		})
	}
}

// Stopped at any step, by a power cut or Ctrl+C, or by a disk that fails: a Rolecall still works,
// nothing of the Owner's is missing, and the next run finishes the work.
func TestOldInstallStoppedPartwayStillWorks(t *testing.T) {
	pending541(t)
	t.Parallel()
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T) *oldMachine
		hows    []string
	}{
		{"", newSmallOldInstall, []string{"kill", "interrupt", "fail"}},
		{"Plugin in use, ", newSmallOldInstallInUse, []string{"kill", "fail"}},
	} {
		steps := len(wholeRun(t, tc.prepare))
		for _, how := range tc.hows {
			for step := 1; step <= steps; step++ {
				t.Run(fmt.Sprintf("%s%s at step %d", tc.name, how, step), func(t *testing.T) {
					t.Parallel()
					stopPartway(t, tc.prepare(t), how, step)
				})
			}
		}
	}

	for _, when := range []string{"before", "after"} {
		t.Run("killed "+when+" the package is installed", func(t *testing.T) {
			t.Parallel()
			m := newSmallOldInstall(t)
			before := m.snapshot()
			if when == "before" {
				m.stub("sudo", "kill -KILL 0")
			} else {
				m.stub("sudo", m.unpack()+"\nkill -KILL 0")
			}
			out, _ := m.installV1()
			m.assertSame(before, out)
			m.assertWorkingRolecall(out)
		})
	}
}

// stopPartway stops m at step, and runs the script again.
func stopPartway(t *testing.T, m *oldMachine, how string, step int) {
	t.Helper()
	before := m.snapshot()
	m.stopAt(step, how)
	out, err := m.installV1()
	if how == "fail" {
		m.assertReported(before, out)
		// Any one of the paths, for a command that was given several.
		failed := m.stepsTaken()[step-1]
		if !slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool {
			return !strings.HasPrefix(line, "Removed") && slices.ContainsFunc(failed, func(path string) bool { return names(line, path) })
		}) {
			t.Errorf("the Owner is not told that %q could not be removed\n%s", failed, out)
		}
	} else if err == nil {
		t.Errorf("the script was stopped and reports success\n%s", out)
	}
	m.assertOnlyReleasedGone(before, out)
	m.assertHonest(before, out)
	m.assertWorkingRolecall(out)

	stopped := m.snapshot()
	m.stopAt(0, "")
	if out, err = m.installV1(); err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	m.assertReported(stopped, out)
	want := m.afterRemoval(before)
	// With its program gone, an empty folder shows nothing of whose it was. It may stay.
	for _, folder := range m.programFolders() {
		key := m.key(folder)
		if entry, left := m.snapshot()[key]; left && !holds(m.snapshot(), key) {
			want[key] = entry
		}
	}
	m.assertSame(want, out)
}

// newSmallOldInstallInUse is newSmallOldInstall with a setting that leads into its Plugin.
func newSmallOldInstallInUse(t *testing.T) *oldMachine {
	t.Helper()
	m := newSmallOldInstall(t)
	write(t, m.owner(".config/rolecall/config.toml"), "plugin = \""+m.program("plugin")+"\"\n", 0o600)
	m.pluginInUse = true
	return m
}

// newSmallOldInstall has each kind of thing that can go, and a file of the Owner's among them.
func newSmallOldInstall(t *testing.T) *oldMachine {
	t.Helper()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	m.leave("rolecall.previous", "v0.10.1", "rolecall", "README.md", "plugin/README.md")
	m.record(func() { link(t, m.program("rolecall"), m.command()+".new.4711") })
	write(t, m.program("plugin/notes.md"), "mine", 0o644)
	return m
}

// wholeRun replaces an old install without interruption, and returns the paths each deletion was
// given, relative to the home folder.
func wholeRun(t *testing.T, prepare func(*testing.T) *oldMachine) [][]string {
	t.Helper()
	m := prepare(t)
	before := m.snapshot()
	m.stopAt(0, "") // count from here, not from the old install
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.assertRemoved(before, out, m.program("plugin/notes.md"))
	steps := m.stepsTaken()
	for _, step := range steps {
		for i := range step {
			step[i] = strings.TrimPrefix(step[i], m.home+"/")
		}
	}
	// The launcher, the command and the program are three kinds of file that cannot go in one step.
	if len(steps) < 3 {
		t.Fatalf("saw %d steps, want 3 or more: this test must be able to stop the code at each thing it deletes", len(steps))
	}
	return steps
}

// The Owner, or an AI client, can work in these folders while the script runs. Each file is changed,
// and each folder on the way to it is moved away and linked: once while the package is installed, which
// can take minutes, and once after another deletion and before the file's own turn. What is there then
// must stay.
//
// The second change is made right after the deletion before. So a check must come between the two. What
// these tests cannot reach is the instant between that check and the deletion itself.
func TestOldInstallKeepsWhatChangesWhileItRuns(t *testing.T) {
	pending541(t)
	t.Parallel()
	steps := wholeRun(t, newSmallOldInstall)
	targets := newSmallOldInstall(t)
	for _, key := range slices.Sorted(maps.Keys(targets.installed)) {
		if strings.HasPrefix(targets.installed[key], "d") {
			continue
		}
		file := strings.TrimPrefix(key, "home/")
		moments := map[string]func(*oldMachine){"during the package install": (*oldMachine).duringThePackageInstall}
		if at, when := turnOf(steps, file); at != 0 {
			moments["between deletions"] = func(m *oldMachine) { m.stopAt(at, when) }
		} else if file != steps[0][0] { // the first to go has no deletion before it
			t.Errorf("no step removes %s", file)
		}
		for moment, arrange := range moments {
			t.Run(file+" is changed "+moment, func(t *testing.T) {
				t.Parallel()
				m := newSmallOldInstall(t)
				path := m.owner(file)
				before := m.snapshot()
				want := maps.Clone(before)
				edited := "#!/bin/sh\necho rolecall vmine\n"
				if path == m.launcher() {
					edited = strings.Replace(oldContent("v0.11.2", appID+".desktop"), "Exec=rolecall", "Exec="+m.command()+" --dir mine", 1)
				}
				m.meanwhile(`rm -f "`+path+`"; cp -p "$new" "`+path+`"`, edited)
				arrange(m)
				out, _ := m.installV1()
				saved := m.tree(filepath.Join(m.steps, "new"), path)
				if got := m.tree(path, path); !maps.Equal(got, saved) {
					t.Fatalf("the saved file is gone\n%s", out)
				}
				maps.Copy(want, saved)
				m.assertOnlyInstalledGone(want, out)
				m.assertReported(before, out)
				// A leftover without its program stays whole, so its own name is enough.
				leftover := filepath.Dir(path)
				if filepath.Base(path) != "rolecall" || !slices.Contains(m.programFolders()[1:], leftover) || !slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool { return names(line, leftover) }) {
					m.assertNamed(path, out)
				}
				m.assertWorkingRolecall(out)
			})
			for folder := filepath.Dir(file); folder != "."; folder = filepath.Dir(folder) {
				t.Run(file+" with "+folder+" linked "+moment, func(t *testing.T) {
					t.Parallel()
					m := newSmallOldInstall(t)
					path, moved := m.owner(folder), m.owner("Documents/moved")
					before := m.snapshot()
					m.meanwhile(`mv "`+path+`" "`+moved+`"; ln -s "`+moved+`" "`+path+`"; cp -a "`+moved+`" "$reference"`, "")
					arrange(m)
					out, _ := m.installV1()
					want := maps.Clone(before)
					maps.DeleteFunc(want, func(key, _ string) bool { return within(key, m.key(path)) })
					maps.Copy(want, m.tree(filepath.Join(m.steps, "reference"), moved))
					if target, err := os.Readlink(path); err != nil || target != moved {
						t.Fatalf("the Owner's link is gone: %v\n%s", err, out)
					}
					want[m.key(path)] = m.tree(path, path)[m.key(path)]
					m.assertOnlyInstalledGone(want, out)
					// What is behind the link is still there, by the same names as before.
					got := m.snapshot()
					maps.Copy(got, m.tree(moved, path))
					m.assertReportedFor(before, got, out)
					if !slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool {
						return !strings.HasPrefix(line, "Removed") && strings.Contains(line, path)
					}) {
						t.Errorf("the Owner is not told about %s\n%s", path, out)
					}
					m.assertWorkingRolecall(out)
				})
			}
		}
	}

	// A folder goes only if it is empty.
	for _, file := range []string{"plugin/templates/late.typ", "late/cv.md"} {
		t.Run("new file "+file, func(t *testing.T) {
			t.Parallel()
			m := newSmallOldInstall(t)
			path := m.program(file)
			before := m.snapshot()
			m.meanwhile(`mkdir -p "`+filepath.Dir(path)+`"; cp -p "$new" "`+path+`"`, "mine")
			m.stopAt(1, "before")
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			after := m.snapshot()
			if !exists(path) {
				t.Fatalf("the saved file is gone\n%s", out)
			}
			for saved := path; saved != m.program(""); saved = filepath.Dir(saved) {
				before[m.key(saved)] = after[m.key(saved)]
			}
			m.assertRemoved(before, out, path)
		})
	}
}

// turnOf returns when to change file so that one deletion has been and its own has not: after the
// step before, or, if its own step deletes something else first, before that step. 0 is never.
func turnOf(steps [][]string, file string) (int, string) {
	for i, step := range steps {
		for j, path := range step {
			if !within(file, path) {
				continue
			}
			if j > 0 || path != file {
				return i + 1, "before"
			}
			return i, "after"
		}
	}
	return 0, ""
}

// meanwhile sets what stopAt runs "before" or "after" a step, or duringThePackageInstall runs. $new is a
// file the Owner saved, and $reference a place outside the home folder for a copy.
func (m *oldMachine) meanwhile(script, saved string) {
	m.t.Helper()
	path := filepath.Join(m.steps, "new")
	write(m.t, path, saved, 0o755)
	write(m.t, filepath.Join(m.steps, "meanwhile"),
		"new='"+path+"'\nreference='"+filepath.Join(m.steps, "reference")+"'\n"+script+"\n", 0o644)
}

// duringThePackageInstall has the stand-in for apt run what meanwhile set.
func (m *oldMachine) duringThePackageInstall() {
	m.t.Helper()
	m.stub("sudo", m.sudoScript(m.unpack()+"\nPATH='"+m.tools+"' sh -e '"+filepath.Join(m.steps, "meanwhile")+"'"))
}

// Under sudo, or as root with someone else's home folder, the script cannot tell whose files these
// are. It leaves them, and says to run it again as the Owner.
func TestOldInstallStaysWhenTheScriptDoesNotRunAsTheOwner(t *testing.T) {
	pending541(t)
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("the files would belong to root, who would be the Owner")
	}
	root := `case "$*" in -u | -ru) echo 0 ;; -un) echo root ;; -g) echo 0 ;; *) echo 'uid=0(root) gid=0(root) groups=0(root)' ;; esac`
	sudo := []string{"SUDO_USER=fictional-owner", "SUDO_UID=" + fmt.Sprint(os.Getuid()), "SUDO_GID=" + fmt.Sprint(os.Getgid())}
	for name, tc := range map[string]struct {
		settings []string
		ownHome  bool
	}{
		"sudo keeps HOME":     {settings: sudo},
		"sudo has HOME=/root": {settings: sudo, ownHome: true},
		"root keeps HOME":     {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			m.stub("id", root)
			m.stub("whoami", "echo root")
			// An answer for a script that looks up where the Owner lives, so that it finds this folder
			// and never a real one.
			m.stub("getent", `echo "fictional-owner:x:`+fmt.Sprint(os.Getuid())+`:0::`+m.home+`:/bin/sh"`)
			settings := append([]string{"USER=root", "LOGNAME=root"}, tc.settings...)
			if tc.ownHome {
				must(t, os.MkdirAll(m.disk("root"), 0o700))
				settings = append(settings, "HOME="+m.disk("root"))
			}
			before := m.snapshot()
			out, _ := m.installV1(settings...)
			m.assertNothingGoes(before, out, `(?i)without sudo|as yourself|your own account`)
		})
	}
}

// With no usable home folder or prefix, a path such as /.local/share/rolecall is not the Owner's.
func TestOldInstallStaysWithoutAFullPath(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, setting := range map[string]string{
		"no HOME":               "HOME",
		"empty HOME":            "HOME=",
		"HOME is not full":      "HOME=.",
		"prefix not full":       "ROLECALL_PREFIX=.local",
		"prefix has a dash":     "ROLECALL_PREFIX=-local",
		"prefix goes up":        "ROLECALL_PREFIX=../home/.local",
		"full prefix goes up":   "ROLECALL_PREFIX=HOME/Documents/../.local",
		"full prefix has a dot": "ROLECALL_PREFIX=HOME/./.local",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.7.4") // no launcher, which would keep everything for its own path
			before := m.snapshot()
			out, _ := m.installV1(strings.Replace(setting, "=HOME", "="+m.home, 1))
			m.assertSame(before, out)
			m.assertHonest(before, out)
			if strings.HasPrefix(setting, "ROLECALL_PREFIX") {
				m.assertToldNothingGoes(out)
			}
		})
	}
}

const oldProgramRuns = "ROLECALL_TEST_OLD_PROGRAM_RUNS"

// TestOldProgramRuns is not a test. A copy of this test program stands in for an old Rolecall that
// is running, because the system names the shell, not the script, as the program that runs a script.
func TestOldProgramRuns(t *testing.T) {
	if os.Getenv(oldProgramRuns) == "" {
		t.Skip("only for TestOldInstallStaysWhileItRuns")
	}
	fmt.Println("running")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

// An AI client may be saving, so the old program is not stopped (ADR-0026). The Owner closes it and
// runs the script again.
func TestOldInstallStaysWhileItRuns(t *testing.T) {
	pending541(t)
	t.Parallel()
	m := newOldMachine(t)
	self, err := os.Executable()
	must(t, err)
	program, err := os.ReadFile(self)
	must(t, err)
	files := map[string]string{"rolecall": string(program)}
	for _, path := range []string{"LICENSE", "plugin/README.md"} {
		files[path] = oldContent("v0.7.4", path)
	}
	m.installOldFiles("v0.7.4", files)
	write(t, m.packaged("opt/rolecall/"+releasedList), oldReleaseList(t)+fmt.Sprintf("%x  v0.7.4/rolecall\n", sha256.Sum256(program)), 0o644)

	old := exec.Command(m.command(), "-test.run=^TestOldProgramRuns$")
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
	m.assertNothingGoes(before, out, `(?is)(close|quit|stop).*AI client|AI client.*(close|quit|stop)`)
	must(t, stdin.Close())
	if err := old.Wait(); err != nil {
		t.Fatalf("the running program was disturbed: %v\n%s", err, out)
	}

	out, err = m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	m.assertRemoved(before, out)
}

// The package must carry the real list, with every file of every Linux release, or an Owner of that
// release keeps the old program. This runs scripts/package-deb.sh with stand-ins for npm, Node, Go and
// dpkg-deb, and looks at the files it would pack. An Arch package needs the same list and a like test.
func TestOldInstallPackageHoldsTheReleasedList(t *testing.T) {
	pending541(t)
	t.Parallel()
	if os.Getenv(draftScript) != "" {
		t.Skip("a draft script has no package")
	}
	want, err := os.ReadFile(filepath.Join(oldTestdata, "released-files.txt"))
	must(t, err)
	got, err := os.ReadFile(filepath.Join(packDeb(t), "opt/rolecall", releasedList))
	must(t, err)
	lines := func(list []byte) []string { return slices.Sorted(strings.SplitSeq(string(list), "\n")) }
	if got, want := lines(got), lines(want); !slices.Equal(got, want) {
		for _, line := range want {
			if !slices.Contains(got, line) {
				t.Errorf("not in the packed list: %s", line)
			}
		}
		for _, line := range got {
			if !slices.Contains(want, line) {
				t.Errorf("only in the packed list: %q", line)
			}
		}
		t.Error("the packed list is not the one in testdata")
	}
}

// packDeb returns the folder of files that scripts/package-deb.sh packs.
func packDeb(t *testing.T) string {
	t.Helper()
	m := newOldMachine(t)
	files := filepath.Join(m.dir, "packed")
	m.stub("npm", `while [ "$1" != --prefix ]; do shift; done
dist="$2/node_modules/electron/dist"
mkdir -p "$dist/resources"
for file in electron chrome-sandbox resources/default_app.asar LICENSE LICENSES.chromium.html; do echo fictional > "$dist/$file"; done`)
	m.stub("node", `[ "$1" != -e ] || echo '{}' > "$4"`)
	m.stub("go", `while [ "$1" != -o ]; do shift; done
echo fictional > "$2"`)
	m.stub("dpkg-deb", `for last; do :; done
echo fictional > "$last"
while [ "$1" != --build ]; do shift; done
cp -a "$2" "`+files+`"`)
	link(t, realTool(t, "install"), filepath.Join(m.tools, "install"))
	out, err := m.runScript("../package-deb.sh", []string{"1.0.0", "amd64", filepath.Join(m.dir, "out")})
	if err != nil {
		t.Fatalf("package-deb.sh: %v\n%s", err, out)
	}
	return files
}

// The rest runs today: it checks the harness, not #541.

// The stand-ins are enough to see what the package holds.
func TestOldInstallPackageCanBeInspected(t *testing.T) {
	t.Parallel()
	files := packDeb(t)
	for _, path := range []string{"opt/rolecall/rolecall", "opt/rolecall/rolecall-desktop", "opt/rolecall/plugin/README.md", "DEBIAN/control"} {
		if !exists(filepath.Join(files, path)) {
			t.Errorf("no %s in the package", path)
		}
	}
}

// A script that could get past the stand-ins is not run.
func TestOldInstallScriptMayNotLeaveTheTemporaryFolder(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		"/usr/bin/sudo apt-get install x", "exec /bin/rm -rf x", `"/usr/bin/sudo" x`, "x=/usr//bin/sudo", "//usr/bin/sudo x",
		"$(/sbin/reboot)", "PATH=/usr/bin sudo x", "PATH=$OTHER sudo x", "command -p sudo x", "x=$(getconf PATH)",
		"env rolecall", "env -i rolecall --version", "x=$(env -u PATH sh)", "/proc/self/root/bin/rm x", "unset PATH; sudo x",
		"  unset PATH", "read -r PATH", "${PATH:=/x}", "sh -l -c sudo", "command -v -p sudo", "exec -c sudo", "export PATH=x", "/snap/bin/x",
		"ls /home/someone", `case $x in "/opt/rolecall"*) ;; esac`, "a;/usr/bin/sudo", "  cat /etc/passwd",
	} {
		if len(systemPathsLeft(line, "/var/tmp/machine")) == 0 {
			t.Errorf("accepted: %s", line)
		}
	}
	for _, line := range []string{
		`"$prefix/bin/rolecall"`, `"$prefix"/bin/rolecall`, "${prefix}/share/opt", "# run /usr/bin/sudo", "cat /etc/os-release",
		"https://example.test/usr/bin", "x </dev/tty 2>/dev/null", "/var/tmp/machine/system/usr/bin/rolecall --version", `case ":$PATH:" in`,
		"for path in /proc/[0-9]*/exe; do", `echo "$HOME/.local/bin/rolecall can take precedence on PATH."`, "command -v rolecall", "x=$(CDPATH= cd -- y)",
	} {
		if left := systemPathsLeft(line, "/var/tmp/machine"); len(left) != 0 {
			t.Errorf("refused %s for %q", line, left)
		}
	}
	// Today's script runs.
	m := newOldMachine(t)
	if out, err := m.installV1(); err != nil {
		t.Errorf("install: %v\n%s", err, out)
	}
	// What only shows when the script runs fails the test that ran it: see resets.
	for _, command := range resets {
		if out, err := m.runScript(writeScript(t, command[:1]+`""`+command[1:]+" rolecall --version"), nil); err == nil || !exists(m.escaped) {
			t.Errorf("%s was not stopped: %v\n%s", command, err, out)
		}
		must(t, os.RemoveAll(m.escaped))
	}
	// A program that is not in the temporary folder does not, whatever leads to it.
	link(t, realTool(t, "true"), m.owner("outside"))
	if _, err := m.runInside(m.owner("outside")); !errors.Is(err, errOutside) {
		t.Errorf("a program outside the temporary folder was run: %v", err)
	}
}

func writeScript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script")
	write(t, path, content+"\n", 0o644)
	return path
}

// Rolecall itself reads each of pluginSettings as the path of the old Plugin.
func TestOldInstallPluginSettingsAreValid(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("ROLECALL_PLUGIN", "")
	for name, line := range pluginSettings {
		home := t.TempDir()
		write(t, filepath.Join(home, ".config/rolecall/config.toml"), strings.ReplaceAll(line, "HOME", home)+"\n", 0o600)
		settings, err := config.Load(home, home)
		if want := filepath.Join(home, ".local/share/rolecall/plugin"); err != nil || filepath.Clean(settings.Plugin) != want {
			t.Errorf("%s: the Plugin is %q, %v; want %q", name, settings.Plugin, err, want)
		}
	}
}

func TestOldInstallLauncherIsReadWithoutAShell(t *testing.T) {
	t.Parallel()
	for line, want := range map[string][]string{
		`/a/bin/rolecall`:                 {"/a/bin/rolecall"},
		`/a/bin/rolecall --dir x`:         {"/a/bin/rolecall", "--dir", "x"},
		`"/a b/\"c\"\$d/rolecall" x`:      {`/a b/"c"$d/rolecall`, "x"},
		`/a/rolecall; touch $(echo /tmp)`: {"/a/rolecall;", "touch", "$(echo", "/tmp)"},
		`rolecall`:                        nil,
		`env A=b /a/rolecall`:             nil,
		`"/a/rolecall`:                    nil,
	} {
		got, err := launcherCommand("[Desktop Entry]\nExec=" + line + "\nIcon=x\n")
		if !slices.Equal(got, want) || (err != nil) != (want == nil) {
			t.Errorf("%s gives %q, %v; want %q", line, got, err, want)
		}
	}
}

// The old installs in these tests must look like the ones on real computers.
func TestOldInstallFixtureMatchesTheReleases(t *testing.T) {
	t.Parallel()
	for _, tag := range oldReleases {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld(tag)
			want := []string{m.key(m.command())}
			for _, path := range oldReleaseFiles(t, tag) {
				want = append(want, m.key(m.program(path)))
			}
			if tag != "v0.7.4" {
				want = append(want, m.key(m.launcher()), m.key(m.icon()))
			}
			var got []string
			for path, entry := range m.installed {
				if !strings.HasPrefix(entry, "d") {
					got = append(got, path)
				}
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("installed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if target, err := os.Readlink(m.command()); err != nil || target != m.program("rolecall") {
				t.Errorf("command leads to %q, %v", target, err)
			}
			if got, err := m.byName(); err != nil || got != "rolecall "+tag {
				t.Errorf("rolecall by name gives %q, %v", got, err)
			}
			m.assertWorkingRolecall("")
		})
	}
}

// linuxPrograms is how many different programs each Linux release has: one for each archive. Add a
// release here when its files go in the list (CONTRIBUTING.md says how).
var linuxPrograms = map[string]int{
	"v0.2.0": 2, "v0.2.1": 2, "v0.2.2": 2, "v0.2.3": 2, "v0.2.4": 2, "v0.3.0": 2, "v0.4.0": 2, "v0.4.1": 2,
	"v0.5.0": 2, "v0.7.0": 2, "v0.7.1": 2, "v0.7.2": 2, "v0.7.3": 2, "v0.7.4": 2,
	"v0.8.0": 4, "v0.9.0": 4, "v0.10.1": 4, "v0.11.1": 4, "v0.11.2": 4, "v0.12.0": 4,
}

// The list has every Linux release whole, each program belongs to one release, and the launcher the
// tests use is still the released one.
func TestOldInstallReleasedListIsComplete(t *testing.T) {
	t.Parallel()
	list, err := os.ReadFile(filepath.Join(oldTestdata, "released-files.txt"))
	must(t, err)
	valid := regexp.MustCompile(`^([0-9a-f]{64})  (v0\.\d+\.\d+)/(\S+)$`)
	hashes := map[string]map[string][]string{} // release, path
	programs := map[string]string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(string(list), "\n"), "\n") {
		part := valid.FindStringSubmatch(line)
		if part == nil || !filepath.IsLocal(part[3]) || filepath.Clean(part[3]) != part[3] || seen[line] {
			t.Fatalf("bad or repeated line %q", line)
		}
		hash, tag, path := part[1], part[2], part[3]
		seen[line] = true
		if hashes[tag] == nil {
			hashes[tag] = map[string][]string{}
		}
		hashes[tag][path] = append(hashes[tag][path], hash)
		if path == "rolecall" {
			if other := programs[hash]; other != "" {
				t.Errorf("%s and %s have the same program", other, tag)
			}
			programs[hash] = tag
		}
	}
	for tag, want := range linuxPrograms {
		if got := len(hashes[tag]["rolecall"]); got != want {
			t.Errorf("%s has %d programs in the list, want %d", tag, got, want)
		}
		for _, path := range []string{"LICENSE", "README.md", "plugin/README.md", "plugin/.claude-plugin/plugin.json", "plugin/templates/brand.typ"} {
			if len(hashes[tag][path]) != 1 {
				t.Errorf("%s has %d files called %s in the list, want 1", tag, len(hashes[tag][path]), path)
			}
		}
	}
	for tag := range hashes {
		if linuxPrograms[tag] == 0 {
			t.Errorf("%s is in the list and not in linuxPrograms", tag)
		}
	}
	for _, tag := range oldReleases {
		if got, want := slices.Sorted(maps.Keys(hashes[tag])), slices.Sorted(slices.Values(oldReleaseFiles(t, tag))); !slices.Equal(got, want) {
			t.Errorf("%s has these files in the list\n%q\nwant\n%q", tag, got, want)
		}
	}
	launcher := fmt.Sprintf("%x", sha256.Sum256([]byte(oldContent("v0.11.2", appID+".desktop"))))
	if !slices.Equal(hashes["v0.11.2"][appID+".desktop"], []string{launcher}) {
		t.Error("the launcher in packaging/linux is no longer the one the old releases had; keep a copy of that one for these tests")
	}
}

func TestOldInstallTestsRefuseARealHomeFolder(t *testing.T) {
	real, err := os.UserHomeDir()
	must(t, err)
	for _, home := range []string{"", ".", "/", real, filepath.Dir(real), filepath.Join(real, ".local"), os.TempDir(), t.TempDir() + "/missing"} {
		if within(home, os.TempDir()) && home != os.TempDir() && exists(home) {
			continue // this computer's home folder is itself a temporary one
		}
		if err := checkTemporaryHome(home); err == nil {
			t.Errorf("%q was accepted", home)
		}
	}
	outside := filepath.Join(t.TempDir(), "link")
	link(t, real, outside)
	if err := checkTemporaryHome(outside); err == nil {
		t.Error("a link to the real home folder was accepted")
	}
	// The real home folder can be in the folder a test was given.
	holds := t.TempDir()
	must(t, os.Mkdir(filepath.Join(holds, "owner"), 0o755))
	t.Setenv("HOME", filepath.Join(holds, "owner"))
	if err := checkTemporaryHome(holds); err == nil {
		t.Error("a folder that holds the real home folder was accepted")
	}
	if err := checkTemporaryHome(t.TempDir()); err != nil {
		t.Errorf("a temporary folder was refused: %v", err)
	}
}
