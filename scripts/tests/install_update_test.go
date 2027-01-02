package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// These run install.sh as the app's update command does, with stand-ins for the package
// managers. desktop/tests/update-command.py runs the command with real ones.

type updateKind struct {
	name, file, install, program string
	// prints is what the package manager says of an installed or downloaded version.
	prints func(version string) string
}

var updateKinds = []updateKind{
	{"deb", "rolecall_linux_amd64.deb", "apt-get install --reinstall ", "/opt/rolecall", func(v string) string { return "installed " + v }},
	{"arch", "rolecall_linux_amd64.pkg.tar.zst", "pacman -U ", "/usr/lib/rolecall", func(v string) string { return "rolecall " + v + "-1" }},
}

// order sets $order to how version $1 compares with $2, as vercmp prints it.
const order = `if [ "$1" = "$2" ]; then order=0
	elif [ "$(printf '%s\n' "$1" "$2" | sort -V | tail -n 1)" = "$1" ]; then order=1
	else order=-1; fi`

// systemPackages puts the folders of this kind of package in a temporary folder, root, and runs a
// copy of the script that looks there, so it sees neither a real Rolecall nor its processes. The
// stand-ins for the package managers keep their state in the home folder: "installed" is the
// record, "program" the version that the program gives, and "differs" what does not match the
// package. The command "unpack" installs version.
func (e *installEnv) systemPackages(kind updateKind, version string) (root string) {
	e.t.Helper()
	root = e.t.TempDir()
	content, err := os.ReadFile("../install.sh")
	if err != nil {
		e.t.Fatal(err)
	}
	script := string(content)
	for _, path := range []string{"/usr/bin/rolecall", "/opt/rolecall", "/usr/lib/rolecall"} {
		script = strings.ReplaceAll(script, path, root+path)
	}
	e.script = filepath.Join(root, "install.sh")
	for path, content := range map[string]string{
		e.script:                   script,
		root + "/usr/bin/rolecall": "#!/bin/sh\necho \"rolecall v$(cat \"$HOME/program\")\"\n",
		root + kind.program + "/rolecall-desktop": "#!/bin/sh\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			e.t.Fatal(err)
		}
	}
	e.stub("unpack", `echo '`+kind.prints(version)+`' > "$HOME/installed"; echo `+version+` > "$HOME/program"
		rm -f "$HOME/differs" "$HOME/no-list"; echo '#!/bin/sh' > "`+root+kind.program+`/rolecall-desktop"; chmod +x "`+root+kind.program+`/rolecall-desktop"`)
	e.stub("dpkg-query", `if [ "$1" != --control-show ]; then cat "$HOME/installed"
		elif [ ! -f "$HOME/no-list" ]; then echo "0  opt/rolecall/resources/app/main.js"; fi`)
	e.stub("dpkg", `case "$1" in --verify) cat "$HOME/differs" 2>/dev/null; exit 0 ;; esac
		[ "$3" = le ] || exit 2; set -- "$2" "$4"; `+order+`; [ "$order" != 1 ]`)
	e.stub("dpkg-deb", "echo rolecall "+version)
	// vercmp ignores a release that only one of them has.
	e.stub("vercmp", `case "$1:$2" in *-*:*-*) ;; *) set -- "${1%-*}" "${2%-*}" ;; esac; `+order+`; echo "$order"`)
	e.stub("pacman", `case "$1" in
		-Q) cat "$HOME/installed" ;;
		-Qkk) cat "$HOME/differs" 2>/dev/null
			if [ -f "$HOME/no-list" ]; then echo "rolecall: no mtree file"; else echo "rolecall: 3 total files, 0 altered files"; fi ;;
		-Qp) echo "rolecall `+version+`-1" ;;
		-Dk) cat "$HOME/unfinished" >&2 ;;
		*) exit 99 ;;
	esac`)
	return root
}

// updateEnv is a computer with a system package, and a signed release v1.2.0.
type updateEnv struct {
	*installEnv
	kind updateKind
	root string
}

// newUpdateEnv installs that version. Linux Mint is not a system that the script installs on, but a
// .deb works there, so an update must too.
func newUpdateEnv(t *testing.T, kind updateKind, installed string) *updateEnv {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("system packages are Linux only")
	}
	e := &updateEnv{installEnv: newInstallEnv(t, "Linux", "x86_64"), kind: kind}
	e.root = e.systemPackages(kind, "1.2.0")
	e.linuxRelease("linuxmint", "22")
	e.publish(kind.file, []byte("rolecall 1.2.0"))
	e.publish("checksums.txt.sigstore.json", []byte("v1.2.0"))
	e.set("installed", kind.prints(installed))
	e.set("program", installed)
	e.stub("cosign", `for arg; do case "$arg" in
		*/release.yml@refs/tags/"$(cat "`+e.release+`/checksums.txt.sigstore.json")") exit 0 ;;
		*'/release\.yml@refs/tags/v') exit 0 ;; # any release of a mirror
	esac; done; exit 1`)
	e.stub("dpkg-deb", `cat "$3"`)
	e.stub("sudo", `if [ -f "$HOME/sudo.sh" ]; then . "$HOME/sudo.sh"; fi; echo "$1" >> "$HOME/sudo.log"; exec "$@"`)
	mktemp, err := exec.LookPath("mktemp")
	if err != nil {
		t.Fatal(err)
	}
	// Root's copy goes to the system's own temporary folder, which is the home folder here.
	e.stub("mktemp", `[ -n "${TMPDIR:-}" ] || export TMPDIR="$HOME"; exec `+mktemp+` "$@"`)
	install := `for package; do :; done; stat -c %a "${package%/*}" > "$HOME/staged"
		echo "${0##*/} $*" >> "$HOME/installs"
		if [ -f "$HOME/install.sh" ]; then . "$HOME/install.sh"; fi; unpack`
	e.stub("apt-get", install)
	queries, err := os.ReadFile(filepath.Join(e.stubs, "pacman"))
	if err != nil {
		t.Fatal(err)
	}
	e.stub("pacman", `case "$1" in -Qp) echo "$(cat "$2")-1" ;; -U) `+install+` ;; *) `+
		strings.TrimPrefix(string(queries), "#!/bin/sh\n")+` ;; esac`)
	return e
}

// set writes one of the stand-ins' files. install.sh and sudo.sh run before they do their work.
func (e *updateEnv) set(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.home, name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *updateEnv) read(name string) string {
	content, _ := os.ReadFile(filepath.Join(e.home, name))
	return string(content)
}

// startProgram leaves a process of the installed package running. hook starts it only when sudo runs.
func (e *updateEnv) startProgram(hook bool) {
	e.t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		e.t.Fatal(err)
	}
	content, err := os.ReadFile(sleep)
	if err != nil {
		e.t.Fatal(err)
	}
	// A multi-call sleep picks its work by its own name.
	program := filepath.Join(e.root+e.kind.program, "sleep")
	if err := os.WriteFile(program, content, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if hook {
		e.set("sudo.sh", `"`+program+`" 60 >/dev/null 2>&1 & echo $! > "$HOME/pid"; sleep 0.2`)
		e.t.Cleanup(func() {
			if pid, err := strconv.Atoi(strings.TrimSpace(e.read("pid"))); err == nil {
				if process, err := os.FindProcess(pid); err == nil {
					_ = process.Kill()
				}
			}
		})
		return
	}
	cmd := exec.Command(program, "60")
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
}

// update runs the script and returns what it printed and what the package manager was asked to do.
func (e *updateEnv) update(extra ...string) (out, installs string, err error) {
	e.t.Helper()
	out, err = e.run(append([]string{"ROLECALL_VERSION=v1.2.0", "ROLECALL_UPDATE=" + e.kind.name, "XDG_DATA_HOME="}, extra...)...)
	return out, e.read("installs"), err
}

func TestUpdateInstallsTheSameKindOfPackage(t *testing.T) {
	for _, kind := range updateKinds {
		t.Run(kind.name, func(t *testing.T) {
			e := newUpdateEnv(t, kind, "1.1.0")
			out, installs, err := e.update()
			if err != nil || !strings.HasPrefix(installs, kind.install) || !strings.HasSuffix(installs, "/"+kind.file+"\n") || strings.Count(installs, "\n") != 1 {
				t.Fatalf("want one %q of %s, got %q, %v\n%s", kind.install, kind.file, installs, err, out)
			}
			if !strings.Contains(out, "administrator password") || !strings.Contains(out, "Updated Rolecall to 1.2.0") {
				t.Errorf("output must announce the password and the result\n%s", out)
			}
			if sudo := e.read("sudo.log"); sudo != "sh\n" {
				t.Errorf("want one sudo call, got %q", sudo)
			}
			// What root installs is a copy that only root can change, and it does not stay.
			staged := strings.TrimSpace(installs[strings.LastIndex(installs, " ")+1:])
			if mode := e.read("staged"); mode != "700\n" || !strings.HasPrefix(staged, e.home) || exists(filepath.Dir(staged)) {
				t.Errorf("want %s in a private folder that is gone afterwards, got mode %q", staged, mode)
			}
			if exists(filepath.Join(e.home, ".local")) {
				t.Error("update wrote to the home-folder install")
			}
		})
	}
}

func TestUpdateFromAPreview(t *testing.T) {
	for i, preview := range []string{"1.2.0~preview.1", "1.2.0preview.1"} {
		e := newUpdateEnv(t, updateKinds[i], preview)
		e.set("program", "1.2.0-preview.1")
		if i == 1 {
			e.stub("vercmp", "echo -1") // sort -V has dpkg's rules, not pacman's
		}
		if out, _, err := e.update(); err != nil || !strings.Contains(out, "Updated Rolecall to 1.2.0") {
			t.Errorf("%s: a finished version replaces its preview: %v\n%s", preview, err, out)
		}
	}
}

// pacman records the new version even when the disk filled up, so its record proves nothing. Nor
// does a check that cannot answer.
func TestUpdateInstallsADamagedCopyAgain(t *testing.T) {
	for _, kind := range updateKinds {
		for name, breaks := range map[string]func(e *updateEnv){
			"file changed":            func(e *updateEnv) { e.set("differs", "x "+e.root+kind.program+"/icudtl.dat\n") },
			"program of another copy": func(e *updateEnv) { e.set("program", "1.1.0") },
			"no list of files":        func(e *updateEnv) { e.set("no-list", "") },
			"desktop program is empty": func(e *updateEnv) {
				if err := os.Truncate(e.root+kind.program+"/rolecall-desktop", 0); err != nil {
					e.t.Fatal(err)
				}
			},
			"desktop cannot start": func(e *updateEnv) {
				if err := os.Chmod(e.root+kind.program+"/rolecall-desktop", 0o644); err != nil {
					e.t.Fatal(err)
				}
			},
		} {
			t.Run(kind.name+"/"+name, func(t *testing.T) {
				e := newUpdateEnv(t, kind, "1.2.0")
				breaks(e)
				out, installs, err := e.update()
				if err != nil || !strings.HasPrefix(installs, kind.install) || !strings.Contains(out, "installs it again") || strings.Contains(out, "already installed") {
					t.Fatalf("want the same version installed again, got %q, %v\n%s", installs, err, out)
				}
				if out, _, err := e.update(); err != nil || !strings.Contains(out, "already installed") || e.read("installs") != installs {
					t.Fatalf("the repaired copy needs nothing: %v\n%s", err, out)
				}
			})
		}
	}
}

func TestUpdateFinishesAnInstallThatStopped(t *testing.T) {
	e := newUpdateEnv(t, updateKinds[0], "1.2.0")
	e.set("installed", "half-configured 1.2.0")
	if out, installs, err := e.update(); err != nil || !strings.HasPrefix(installs, e.kind.install) {
		t.Fatalf("want the same version installed again, got %q, %v\n%s", installs, err, out)
	}
}

// A package can be repaired for the same version: 1.2.0-2 is newer than 1.2.0-1.
func TestUpdateKeepsANewerPackageRevision(t *testing.T) {
	for i, record := range []string{"installed 1.2.0-1", "rolecall 1.2.0-2"} {
		e := newUpdateEnv(t, updateKinds[i], "1.2.0")
		e.set("installed", record)
		e.set("differs", "x "+e.root+e.kind.program+"/icudtl.dat\n")
		if out, _, err := e.update(); err == nil || !strings.Contains(out, "is newer than 1.2.0") || e.read("sudo.log") != "" {
			t.Errorf("%s: want a refusal before sudo, got %v\n%s", record, err, out)
		}
	}
	e := newUpdateEnv(t, updateKinds[1], "1.2.0")
	e.set("installed", "rolecall 1.2.0-2")
	if out, _, err := e.update(); err != nil || !strings.Contains(out, "already installed") {
		t.Errorf("a healthy newer revision of this version needs nothing: %v\n%s", err, out)
	}
}

// The quick installer names no kind of install, and a mirror's "latest" names no version.
func TestQuickInstallerUpdatesAnInstalledPackage(t *testing.T) {
	for i, system := range [][2]string{{"ubuntu", "24.04"}, {"arch", "rolling"}} {
		kind := updateKinds[i]
		revision := []string{"installed 1.2.0-1", "rolecall 1.2.0-2"}[i]
		for _, tc := range []struct {
			name, record, program, want string
			damaged, fails, updates     bool
		}{
			{name: "older", record: kind.prints("1.1.0"), program: "1.1.0", want: "Updated Rolecall to 1.2.0", updates: true},
			{name: "same", record: kind.prints("1.2.0"), program: "1.2.0", want: "already installed"},
			{name: "newer", record: kind.prints("1.10.0"), program: "1.10.0", want: "newer than 1.2.0", fails: true},
			{name: "newer revision", record: revision, program: "1.2.0", want: "already installed"},
			{name: "newer revision, damaged", record: revision, program: "1.2.0", want: "newer than 1.2.0", damaged: true, fails: true},
		} {
			for _, version := range []string{"v1.2.0", "latest"} {
				t.Run(kind.name+"/"+tc.name+"/"+version, func(t *testing.T) {
					e := newUpdateEnv(t, kind, "1.1.0")
					e.linuxRelease(system[0], system[1])
					e.set("installed", tc.record)
					e.set("program", tc.program)
					if tc.damaged {
						e.set("differs", "x "+e.root+kind.program+"/icudtl.dat\n")
					}
					out, installs, err := e.update("ROLECALL_UPDATE=", "ROLECALL_VERSION="+version)
					if (err != nil) != tc.fails || !strings.Contains(out, tc.want) ||
						strings.HasPrefix(installs, kind.install) != tc.updates || (e.read("sudo.log") == "sh\n") != tc.updates {
						t.Fatalf("want %q, got %q, %v\n%s", tc.want, installs, err, out)
					}
				})
			}
		}
	}
}

func TestUpdateStopsAtAnUnfinishedPacmanRecord(t *testing.T) {
	e := newUpdateEnv(t, updateKinds[1], "1.2.0")
	e.set("unfinished", "error: 'rolecall-1.2.0-1': description file is missing\n")
	e.set("no-list", "")
	out, _, err := e.update()
	if err == nil || !strings.Contains(out, "record of Rolecall 1.2.0-1 is unfinished") || !strings.Contains(out, "changed nothing") || e.read("sudo.log") != "" {
		t.Fatalf("want a refusal before sudo, got %v\n%s", err, out)
	}

	e = newUpdateEnv(t, updateKinds[1], "1.1.0")
	e.set("unfinished", "error: 'rolecall-git-2.0-1': description file is missing\n")
	if out, installs, err := e.update(); err != nil || strings.Count(installs, "\n") != 1 || !strings.HasPrefix(installs, "pacman -U ") {
		t.Fatalf("another package's record is not Rolecall's: %q, %v\n%s", installs, err, out)
	}
}

func TestUpdateStopsBeforeSudo(t *testing.T) {
	for _, kind := range updateKinds {
		for _, tc := range []struct {
			name, installed, want string
			fails                 bool
			breaks                func(e *updateEnv)
			env                   []string
		}{
			{name: "same version", installed: "1.2.0", want: "already installed"},
			{name: "newer version", installed: "1.10.0", want: "newer than 1.2.0", fails: true},
			{name: "not installed", installed: "1.1.0", want: "nothing to update", fails: true,
				breaks: func(e *updateEnv) { e.set("installed", "") }},
			{name: "versions cannot be compared", installed: "1.1.0", want: "could not compare", fails: true,
				breaks: func(e *updateEnv) {
					e.stub("vercmp", "exit 127")
					e.stub("dpkg", `case "$1" in --verify) exit 0 ;; esac; exit 2`)
				}},
			{name: "comparison says nothing", installed: "1.1.0", want: "could not compare", fails: true,
				breaks: func(e *updateEnv) {
					e.stub("vercmp", "exit 0")
					e.stub("dpkg", `case "$1" in --verify) exit 0 ;; esac; exit 127`)
				}},
			{name: "program open", installed: "1.1.0", want: "still open", fails: true,
				breaks: func(e *updateEnv) { e.startProgram(false) }},
			{name: "another release's signature", installed: "1.1.0", want: "did not verify", fails: true,
				breaks: func(e *updateEnv) { e.publish("checksums.txt.sigstore.json", []byte("v1.1.0")) }},
			{name: "another version in the package", installed: "1.1.0", want: "the download is not Rolecall 1.2.0", fails: true,
				breaks: func(e *updateEnv) { e.publish(kind.file, []byte("rolecall 1.0.0")) }},
			{name: "changed package", installed: "1.1.0", want: "checksum mismatch", fails: true,
				breaks: func(e *updateEnv) {
					if err := os.WriteFile(filepath.Join(e.release, kind.file), []byte("rolecall 1.2.0 changed"), 0o600); err != nil {
						e.t.Fatal(err)
					}
				}},
			{name: "release without the package", installed: "1.1.0", want: "has no package for this computer", fails: true,
				breaks: func(e *updateEnv) {
					if err := os.WriteFile(filepath.Join(e.release, "checksums.txt"), nil, 0o600); err != nil {
						e.t.Fatal(err)
					}
				}},
			{name: "no release", installed: "1.1.0", want: "Check your internet connection", fails: true,
				env: []string{"ROLECALL_BASE_URL=file:///nonexistent"}},
		} {
			t.Run(kind.name+"/"+tc.name, func(t *testing.T) {
				e := newUpdateEnv(t, kind, tc.installed)
				if tc.breaks != nil {
					tc.breaks(e)
				}
				out, _, err := e.update(tc.env...)
				if (err != nil) != tc.fails || !strings.Contains(out, tc.want) || e.read("sudo.log") != "" {
					t.Fatalf("want %q and no sudo, got sudo %q, %v\n%s", tc.want, e.read("sudo.log"), err, out)
				}
			})
		}
	}
}

// What was true before the password may not be true after it.
func TestUpdateChecksAgainAsAdministrator(t *testing.T) {
	for _, kind := range updateKinds {
		for _, tc := range []struct {
			name, want, now string
			breaks          func(e *updateEnv)
		}{
			{"newer version", "changed while this command was running", "Rolecall " + strings.Fields(kind.prints("1.3.0"))[1] + " is installed.",
				func(e *updateEnv) {
					e.set("sudo.sh", `echo '`+kind.prints("1.3.0")+`' > "$HOME/installed"; echo 1.3.0 > "$HOME/program"`)
				}},
			{"removed", "changed while this command was running", "No Rolecall system package is installed.",
				func(e *updateEnv) { e.set("sudo.sh", `: > "$HOME/installed"`) }},
			{"program opened", "still open, maybe for another person", "Rolecall " + strings.Fields(kind.prints("1.1.0"))[1] + " is installed.",
				func(e *updateEnv) { e.startProgram(true) }},
			{"download changed", "the download changed after it was checked", "Rolecall " + strings.Fields(kind.prints("1.1.0"))[1] + " is installed.",
				func(e *updateEnv) {
					e.set("sudo.sh", `for arg; do case "$arg" in */`+kind.file+`) echo changed > "$arg" ;; esac; done`)
				}},
		} {
			t.Run(kind.name+"/"+tc.name, func(t *testing.T) {
				e := newUpdateEnv(t, kind, "1.1.0")
				tc.breaks(e)
				out, installs, err := e.update()
				if err == nil || installs != "" || !strings.Contains(out, tc.want) || !strings.Contains(out, "changed nothing. "+tc.now) {
					t.Fatalf("want a refusal, got installs %q, %v\n%s", installs, err, out)
				}
			})
		}
	}
}

func TestFailedUpdateSaysWhatIsTrueNow(t *testing.T) {
	for _, kind := range updateKinds {
		version := func(v string) string { return strings.Fields(kind.prints(v))[1] }
		record := func(v string) string { return `echo '` + kind.prints(v) + `' > "$HOME/installed"; ` }
		damage := `echo "error: x" > "$HOME/differs"; `
		for _, tc := range []struct{ name, install, want string }{
			{"failed", "exit 1", "Now: Rolecall " + version("1.1.0") + " is installed.\n"},
			// pacman exits 0 when the Owner lets it skip the package.
			{"skipped", "exit 0", "Now: Rolecall " + version("1.1.0") + " is installed.\n"},
			{"stopped partway", record("1.2.0") + damage + "exit 1", "Now: Rolecall " + version("1.2.0") + " is installed, but some"},
			{"damaged but called a success", record("1.2.0") + damage + "exit 0", "Now: Rolecall " + version("1.2.0") + " is installed, but some"},
			{"installed with a problem", "unpack; exit 1", "Now: Rolecall " + version("1.2.0") + " is installed.\n"},
			{"another version", record("1.3.0") + `echo 1.3.0 > "$HOME/program"; exit 0`, "Now: Rolecall " + version("1.3.0") + " is installed.\n"},
			{"removed", `: > "$HOME/installed"; exit 1`, "Now: No Rolecall system package is installed."},
		} {
			t.Run(kind.name+"/"+tc.name, func(t *testing.T) {
				e := newUpdateEnv(t, kind, "1.1.0")
				e.set("install.sh", tc.install)
				out, _, err := e.update()
				if err == nil || !strings.Contains(out, "was cancelled or did not finish") || !strings.Contains(out, tc.want) ||
					strings.Contains(out, "Updated Rolecall") || exists(strings.TrimSpace(e.read("installs")[strings.LastIndex(e.read("installs"), " ")+1:])) {
					t.Fatalf("want %q: %v\n%s", tc.want, err, out)
				}
			})
		}
	}
}

// A first install must not take the package manager's word for it either.
func TestFirstInstallChecksWhatIsInstalled(t *testing.T) {
	for i, system := range [][2]string{{"ubuntu", "24.04"}, {"arch", "rolling"}} {
		kind := updateKinds[i]
		for _, tc := range []struct{ name, install, now string }{
			{"skipped", ":", "No Rolecall system package is installed."},
			{"damaged", `unpack; echo "error: x" > "$HOME/differs"`, "is installed, but some of its files"},
			{"another version", `unpack; echo '` + kind.prints("1.1.0") + `' > "$HOME/installed"; echo 1.1.0 > "$HOME/program"`, "1.1.0"},
			{"worked", "unpack", ""},
		} {
			t.Run(kind.name+"/"+tc.name, func(t *testing.T) {
				e := newUpdateEnv(t, kind, "")
				e.linuxRelease(system[0], system[1])
				e.set("installed", "")
				e.stub("sudo", tc.install)
				// An old launcher makes what follows a successful install visible.
				launcher := filepath.Join(e.home, ".local/share/applications/dev.rolecall.Rolecall.desktop")
				if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(launcher, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				out, err := e.run("ROLECALL_VERSION=v1.2.0", "XDG_DATA_HOME=")
				worked := tc.now == ""
				if (err == nil) != worked || strings.Contains(out, "Installed Rolecall.") != worked ||
					strings.Contains(out, "The older launcher") != worked || !strings.Contains(out, tc.now) {
					t.Fatalf("want worked=%v and %q, got %v\n%s", worked, tc.now, err, out)
				}
			})
		}
	}
}

func TestFirstInstallChecksTheReleaseBeforeSudo(t *testing.T) {
	for i, system := range [][2]string{{"ubuntu", "24.04"}, {"arch", "rolling"}} {
		for _, tc := range []struct{ version, download, want string }{
			{"v1.2.0", "rolecall 1.1.0", "the download is not Rolecall 1.2.0"},
			{"v1.2.0", "another 1.2.0", "the download is not a Rolecall package"},
			{"latest", "another 1.2.0", "the download is not a Rolecall package"},
			{"latest", "rolecall 1.2.0", ""},
		} {
			t.Run(updateKinds[i].name+"/"+tc.version+"/"+tc.download, func(t *testing.T) {
				e := newUpdateEnv(t, updateKinds[i], "")
				e.linuxRelease(system[0], system[1])
				e.set("installed", "")
				e.publish(e.kind.file, []byte(tc.download))
				out, _, err := e.update("ROLECALL_UPDATE=", "ROLECALL_VERSION="+tc.version)
				if worked := tc.want == ""; (err == nil) != worked || !strings.Contains(out, tc.want) ||
					(e.read("sudo.log") != "") != worked || strings.Contains(out, "Installed Rolecall.") != worked {
					t.Fatalf("want %q, got sudo %q, %v\n%s", tc.want, e.read("sudo.log"), err, out)
				}
			})
		}
	}
}

// curl | sh runs whatever arrived, so a download cut anywhere must do nothing, even one byte short.
func TestPartOfTheScriptInstallsNothing(t *testing.T) {
	e := newUpdateEnv(t, updateKinds[0], "1.1.0")
	content, err := os.ReadFile(e.script)
	if err != nil {
		t.Fatal(err)
	}
	run := func(script []byte) string {
		out, _ := e.runCommand(exec.Command("sh"), string(script), "ROLECALL_VERSION=v1.2.0", "ROLECALL_UPDATE=deb")
		return out
	}
	var ends []int
	for end := 0; end < len(content)-20; end += 97 {
		ends = append(ends, end)
	}
	for end := len(content) - 20; end < len(content); end++ {
		ends = append(ends, end)
	}
	for _, end := range ends {
		// Every path through the script says something or changes something.
		if out := run(content[:end]); strings.Contains(out, "olecall") || exists(filepath.Join(e.home, "sudo.log")) {
			t.Fatalf("the first %d of %d bytes ran part of the script\n%s", end, len(content), out)
		}
	}
	if out := run(content); !strings.Contains(out, "Updated Rolecall") {
		t.Fatalf("the whole script must work\n%s", out)
	}
}
