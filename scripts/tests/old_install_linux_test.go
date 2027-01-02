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
	"syscall"
	"testing"
)

// These tests are the contract for #541: what happens to the program that the 0.x install script
// put in the home folder, once the V1 system package is installed. Losing an Owner's file is the
// worst outcome, so where a case is unclear nothing goes, and the Owner is told why.
//
//   - A file goes only if it is at a path the old script used and is byte for byte what Rolecall
//     released there. The launcher is compared with its Exec line as the script would write it.
//   - Other files in the program folder stay, and the released ones around them go. Leaving the old
//     program is a risk too: v0.7.4 and earlier still write to a Workspace that V1 has upgraded.
//   - Nothing at all goes if V1 is not proven to work, if the old program, command or launcher is not
//     as the script left it, if a folder on the way is a link or cannot be read and changed, if the
//     Owner's settings use the program folder, if it is in a Workspace, if the old program is
//     running, or if the script does not run as the Owner.
//   - A Workspace in the program folder stops the install before anything changes, as it does today.
//   - Launcher, then command, then program: stopped anywhere, whatever is left still works.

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
	m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, map[string]string{
		"rolecall": "#!/bin/sh\necho rolecall " + newVersion + "\n", "plugin/README.md": "V1",
	}))
	out, err := m.installV1("ROLECALL_VARIANT=nogui")
	if err != nil || !exists(m.program("plugin/README.md")) || !exists(m.command()) || m.byName() != "rolecall "+newVersion {
		t.Fatalf("the build without a window is not installed: %v\n%s", err, out)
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
		"program folder partly deleted": {leave: func(m *oldMachine) {
			must(m.t, os.Remove(m.program("rolecall")))
			must(m.t, os.Remove(m.program("plugin/README.md")))
		}},
		"half a staged file": {
			leave: func(m *oldMachine) {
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
	for name, breakV1 := range map[string]func(*oldMachine){
		"apt fails": func(m *oldMachine) { m.stub("sudo", m.sudoScript("exit 1")) },
		"apt fails after unpacking": func(m *oldMachine) {
			m.stub("sudo", m.sudoScript(`cp -a "`+m.packaged("")+`/." "`+m.system("")+`/"; exit 1`))
		},
		"apt installs nothing":         func(m *oldMachine) { m.stub("sudo", m.sudoScript("exit 0")) },
		"no command":                   remove("usr/bin/rolecall"),
		"no program":                   remove("opt/rolecall/rolecall"),
		"no window":                    remove("opt/rolecall/rolecall-desktop"),
		"no Plugin":                    remove("opt/rolecall/plugin"),
		"no list of released files":    remove("opt/rolecall/" + releasedList),
		"empty list of released files": replace("opt/rolecall/"+releasedList, "", 0o644),
		"program does not start":       replace("opt/rolecall/rolecall", "#!/bin/sh\necho 'cannot open shared object file' >&2\nexit 127\n", 0o755),
		"program fails but answers":    replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall "+newVersion+"\nexit 1\n", 0o755),
		"program may not run":          replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall "+newVersion+"\n", 0o644),
		"program is another version":   replace("opt/rolecall/rolecall", "#!/bin/sh\necho rolecall v0.8.0\n", 0o755),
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
			if len(told(out, "Removed")) != 0 {
				t.Errorf("the Owner is told something was removed\n%s", out)
			}
			if strings.HasPrefix(name, "apt fails") {
				if err == nil {
					t.Errorf("the install failed and reports success\n%s", out)
				}
				return // today's message says that the package could not be installed
			}
			m.assertNothingGoes(before, out, "Nothing was removed")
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

	// An icon the Owner changed stays too. Nothing depends on it.
	t.Run("changed icon", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2")
		write(t, m.icon(), "<svg>mine</svg>", 0o644)
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertRemoved(before, out, m.icon())
	})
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
		"Plugin setting leads into it":    {use: func(m *oldMachine) { settings(`plugin = "` + m.program("plugin") + `"`)(m) }, because: ".config/rolecall/config.toml"},
		"settings in another folder": {
			use: func(m *oldMachine) {
				write(m.t, m.owner("settings/rolecall/config.toml"), "plugin = \""+m.program("plugin")+"\"\n", 0o600)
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

	t.Run("custom prefix", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.usePrefix(m.owner("apps"))
		must(t, os.MkdirAll(m.disk("apps"), 0o755))
		link(t, m.disk("apps"), m.prefix)
		m.installOld("v0.11.2")
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertNothingGoes(before, out, m.prefix)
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
			fmt.Fprintf(&list, "%x  %s\n", sha256.Sum256(content), path)
		}
		write(t, m.packaged("usr/share/rolecall/"+releasedList), list.String(), 0o644)
		m.usePrefix(m.system("usr"))
		before := m.snapshot()
		out, _ := m.installV1()
		m.assertSame(before, out) // also checks every file of the package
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
			m.leave("rolecall.previous", "v0.10.1", "README.md")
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
	prepare := func(t *testing.T) *oldMachine {
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		m.leave("rolecall.previous", "v0.10.1", "README.md", "plugin/README.md")
		m.record(func() { link(t, m.program("rolecall"), m.command()+".new.4711") })
		write(t, m.program("plugin/notes.md"), "mine", 0o644)
		return m
	}
	whole := prepare(t)
	before := whole.snapshot()
	whole.stopAt(0, "") // count from here, not from the old install
	out, err := whole.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	whole.assertRemoved(before, out, whole.program("plugin/notes.md"))
	steps := whole.stepsTaken()
	// The launcher, the command and the program are three kinds of file that cannot go in one step.
	if steps < 3 {
		t.Fatalf("saw %d steps, want 3 or more: this test must be able to stop the code at each thing it deletes", steps)
	}
	for _, how := range []string{"kill", "interrupt", "fail"} {
		for step := 1; step <= steps; step++ {
			t.Run(fmt.Sprintf("%s at step %d", how, step), func(t *testing.T) {
				t.Parallel()
				m := prepare(t)
				before := m.snapshot()
				m.stopAt(step, how)
				out, err := m.installV1()
				if how != "fail" && err == nil {
					t.Errorf("the script was stopped and reports success\n%s", out)
				}
				if how == "fail" && !strings.Contains(out, "ould not remove") {
					t.Errorf("the Owner is not told what could not be removed\n%s", out)
				}
				m.assertOnlyReleasedGone(before, out)
				m.assertHonest(before, out)
				m.assertWorkingRolecall(out)

				stopped := m.snapshot()
				m.stopAt(0, "")
				if out, err = m.installV1(); err != nil {
					t.Fatalf("second run: %v\n%s", err, out)
				}
				m.assertSame(m.afterRemoval(before), out)
				m.assertHonest(stopped, out)
			})
		}
	}

	for _, when := range []string{"before", "after"} {
		t.Run("killed "+when+" the package is installed", func(t *testing.T) {
			t.Parallel()
			m := prepare(t)
			before := m.snapshot()
			install := `cp -a "` + m.packaged("") + `/." "` + m.system("") + `/"`
			if when == "before" {
				m.stub("sudo", "kill -KILL 0")
			} else {
				m.stub("sudo", install+"\nkill -KILL 0")
			}
			out, _ := m.installV1()
			m.assertSame(before, out)
			m.assertWorkingRolecall(out)
		})
	}
}

// The Owner, or an AI client, can save a file while the script runs. It is checked when its turn to
// go comes, and a folder goes only if it is empty.
func TestOldInstallKeepsWhatIsSavedWhileItRuns(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, path := range map[string]string{
		"new file":     "plugin/templates/late.typ",
		"changed file": "plugin/templates/brand.typ",
		"new folder":   "late/cv.md",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			before := m.snapshot()
			late := filepath.Join(m.steps, "late")
			write(t, late, "saved during the install", 0o644)
			write(t, filepath.Join(m.steps, "meanwhile"),
				`mkdir -p "$(dirname "`+m.program(path)+`")" && cat "`+late+`" > "`+m.program(path)+`"`+"\n", 0o644)
			m.stopAt(1, "meanwhile")
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			after := m.snapshot()
			for saved := m.program(path); saved != m.program(""); saved = filepath.Dir(saved) {
				before[m.key(saved)] = after[m.key(saved)]
			}
			if content, err := os.ReadFile(m.program(path)); err != nil || string(content) != "saved during the install" {
				t.Fatalf("the saved file is gone: %v\n%s", err, out)
			}
			m.assertRemoved(before, out, m.program(path))
		})
	}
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
			m.assertNothingGoes(before, out, "without sudo")
		})
	}
}

// With no usable home folder or prefix, a path such as /.local/share/rolecall is not the Owner's.
func TestOldInstallStaysWithoutAFullPath(t *testing.T) {
	pending541(t)
	t.Parallel()
	for name, setting := range map[string]string{
		"no HOME":           "HOME",
		"empty HOME":        "HOME=",
		"HOME is not full":  "HOME=.",
		"prefix not full":   "ROLECALL_PREFIX=.local",
		"prefix has a dash": "ROLECALL_PREFIX=-local",
		"prefix goes up":    "ROLECALL_PREFIX=../home/.local",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			before := m.snapshot()
			out, _ := m.installV1(setting)
			m.assertSame(before, out)
			if lines := told(out, "Removed"); len(lines) != 0 {
				t.Errorf("the Owner is told something was removed: %q", lines)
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
	write(t, m.packaged("opt/rolecall/"+releasedList), oldReleaseList(t)+fmt.Sprintf("%x  rolecall\n", sha256.Sum256(program)), 0o644)

	old := exec.Command(m.command(), "-test.run=^TestOldProgramRuns$")
	old.Env = []string{oldProgramRuns + "=1", "HOME=" + m.home, "TMPDIR=" + t.TempDir()}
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
	m.assertNothingGoes(before, out, "AI client")
	if !strings.Contains(strings.ToLower(out), "close") || !strings.Contains(out, "again") {
		t.Errorf("the Owner is not told to close Rolecall and run this again\n%s", out)
	}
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

// #541 adds the real list to the package. It must know every file in every Linux release, or an
// Owner of that release keeps the old program.
func TestOldInstallPackageListsEveryReleasedFile(t *testing.T) {
	pending541(t)
	if os.Getenv(draftScript) != "" {
		t.Skip("a draft script has no package")
	}
	want, err := os.ReadFile(filepath.Join(oldTestdata, "released-files.txt"))
	must(t, err)
	got, err := os.ReadFile("../../packaging/linux/" + releasedList)
	must(t, err)
	listed := strings.Split(strings.TrimSpace(string(got)), "\n")
	for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		if !slices.Contains(listed, line) {
			t.Errorf("not in the list: %s", line)
		}
	}
	builder, err := os.ReadFile("../package-deb.sh")
	must(t, err)
	if !strings.Contains(string(builder), releasedList) {
		t.Errorf("scripts/package-deb.sh does not ship %s", releasedList)
	}
}

// The rest runs today: it checks the harness, not #541.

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
			if got := m.byName(); got != "rolecall "+tag {
				t.Errorf("rolecall by name gives %q", got)
			}
			m.assertWorkingRolecall("")
		})
	}
}

// Every released path is in the list of hashes, and the launcher is still the released one.
func TestOldInstallReleasedListIsComplete(t *testing.T) {
	t.Parallel()
	list, err := os.ReadFile(filepath.Join(oldTestdata, "released-files.txt"))
	must(t, err)
	paths := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		hash, path, ok := strings.Cut(line, "  ")
		if !ok || len(hash) != sha256.Size*2 || !filepath.IsLocal(path) {
			t.Fatalf("bad line %q", line)
		}
		paths[path] = true
	}
	for _, tag := range oldReleases {
		for _, path := range oldReleaseFiles(t, tag) {
			if !paths[path] {
				t.Errorf("%s of %s is not in the list", path, tag)
			}
		}
	}
	launcher := fmt.Sprintf("%x  %s.desktop", sha256.Sum256([]byte(oldContent("v0.11.2", appID+".desktop"))), appID)
	if !strings.Contains(string(list), launcher) {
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
