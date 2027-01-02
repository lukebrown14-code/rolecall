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

// updateEnv is a computer whose /usr and /opt are in a temporary folder, so that the script sees
// neither a real Rolecall nor its processes. The stand-ins keep their state in the home folder:
// "installed" is the package manager's record, "program" the version that the program gives, and
// "differs" what does not match the package.
type updateEnv struct {
	*installEnv
	kind         updateKind
	root, script string
}

// newUpdateEnv is a computer with installed of this kind, and a signed release v1.2.0. Linux Mint
// is not a system that the script installs on, but a .deb works there, so an update must too.
func newUpdateEnv(t *testing.T, kind updateKind, installed string) *updateEnv {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("system packages are Linux only")
	}
	e := &updateEnv{installEnv: newInstallEnv(t, "Linux", "x86_64"), kind: kind, root: t.TempDir()}
	script, err := os.ReadFile("../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	e.script = string(script)
	for _, path := range []string{"/usr/bin/rolecall", "/opt/rolecall", "/usr/lib/rolecall"} {
		e.script = strings.ReplaceAll(e.script, path, e.root+path)
	}
	for _, folder := range []string{"/usr/bin", kind.program} {
		if err := os.MkdirAll(e.root+folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(e.root+"/usr/bin/rolecall", []byte("#!/bin/sh\necho \"rolecall v$(cat \"$HOME/program\")\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.linuxRelease("linuxmint", "22")
	e.publish(kind.file, []byte("rolecall 1.2.0"))
	e.publish("checksums.txt.sigstore.json", []byte("v1.2.0"))
	e.set("installed", kind.prints(installed))
	e.set("program", installed)
	e.stub("cosign", `for arg; do case "$arg" in
		*/release.yml@refs/tags/"$(cat "`+e.release+`/checksums.txt.sigstore.json")") exit 0 ;;
	esac; done; exit 1`)

	install := `echo "${0##*/} $*" >> "$HOME/installs"
		if [ -f "$HOME/install.sh" ]; then . "$HOME/install.sh"; fi
		echo '` + kind.prints("1.2.0") + `' > "$HOME/installed"; echo 1.2.0 > "$HOME/program"; rm -f "$HOME/differs"`
	e.stub("sudo", `if [ -f "$HOME/sudo.sh" ]; then . "$HOME/sudo.sh"; fi; echo "$1" >> "$HOME/sudo.log"; exec "$@"`)
	e.stub("dpkg-query", `cat "$HOME/installed"`)
	e.stub("dpkg", `case "$1" in --verify) cat "$HOME/differs" 2>/dev/null; exit 0 ;; esac
		op=$3; set -- "$2" "$4"; `+order+`
		case "$op:$order" in lt:-1 | eq:0 | gt:1) exit 0 ;; esac; exit 1`)
	e.stub("dpkg-deb", `cat "$3"`)
	e.stub("apt-get", install)
	e.stub("vercmp", `set -- "${1%-1}" "${2%-1}"; `+order+`; echo "$order"`) // it ignores a release that only one has
	e.stub("pacman", `case "$1" in
		-Q) cat "$HOME/installed"; exit ;;
		-Qkk) cat "$HOME/differs" 2>/dev/null; exit ;;
		-Qp) echo "$(cat "$2")-1"; exit ;;
		-Dk) cat "$HOME/unfinished" >&2 2>/dev/null; exit ;;
		-R) echo "pacman $*" >> "$HOME/installs"; rm "$HOME/unfinished"; exit ;;
	esac
	`+install)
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
	out, err = e.runCommand(exec.Command("sh", "-c", e.script), "",
		append([]string{"ROLECALL_VERSION=v1.2.0", "ROLECALL_UPDATE=" + e.kind.name, "XDG_DATA_HOME="}, extra...)...)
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

// pacman records the new version even when the disk filled up, so its record proves nothing.
func TestUpdateInstallsADamagedCopyAgain(t *testing.T) {
	for _, kind := range updateKinds {
		for name, breaks := range map[string]func(e *updateEnv){
			"file changed":            func(e *updateEnv) { e.set("differs", "x "+e.root+kind.program+"/icudtl.dat\n") },
			"program does not run":    func(e *updateEnv) { _ = os.Remove(e.root + "/usr/bin/rolecall"); e.set("install.sh", e.restore()) },
			"program of another copy": func(e *updateEnv) { e.set("program", "1.1.0") },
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

// restore is a script that puts back the program.
func (e *updateEnv) restore() string {
	return `printf '#!/bin/sh\necho "rolecall v$(cat "$HOME/program")"\n' > "` + e.root + `/usr/bin/rolecall"; chmod +x "` + e.root + `/usr/bin/rolecall"`
}

func TestUpdateFinishesAnInstallThatStopped(t *testing.T) {
	t.Run("deb", func(t *testing.T) {
		e := newUpdateEnv(t, updateKinds[0], "1.2.0")
		e.set("installed", "half-configured 1.2.0")
		if out, installs, err := e.update(); err != nil || !strings.HasPrefix(installs, e.kind.install) {
			t.Fatalf("want the same version installed again, got %q, %v\n%s", installs, err, out)
		}
	})
	t.Run("arch", func(t *testing.T) {
		e := newUpdateEnv(t, updateKinds[1], "1.2.0")
		e.set("unfinished", "error: 'rolecall-1.2.0-1': description file is missing\n")
		e.set("differs", "error: could not open file /var/lib/pacman/local/rolecall-1.2.0-1/files\n")
		out, installs, err := e.update()
		if err != nil || !strings.HasPrefix(installs, "pacman -R rolecall\npacman -U --overwrite *rolecall* ") {
			t.Fatalf("want the unfinished record replaced, got %q, %v\n%s", installs, err, out)
		}
	})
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
			{name: "no finished version", installed: "1.1.0", want: "needs the version", fails: true,
				env: []string{"ROLECALL_VERSION="}},
			{name: "versions cannot be compared", installed: "1.1.0", want: "could not compare", fails: true,
				breaks: func(e *updateEnv) {
					e.stub("vercmp", "exit 127")
					e.stub("dpkg", `case "$1" in --verify) exit 0 ;; esac; exit 2`)
				}},
			{name: "comparison says nothing", installed: "1.2.0", want: "could not compare", fails: true,
				breaks: func(e *updateEnv) {
					e.stub("vercmp", "exit 0")
					e.stub("dpkg", `case "$1" in --verify) exit 0 ;; esac; exit 1`)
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
		for _, tc := range []struct{ name, install, want, never string }{
			{"failed", "exit 1", "changed nothing. Rolecall " + version("1.1.0") + " is installed.", "did not finish"},
			// pacman exits 0 when the Owner lets it skip the package.
			{"skipped", "exit 0", "changed nothing. Rolecall " + version("1.1.0") + " is installed.", "Updated"},
			{"stopped partway", `echo '` + kind.prints("1.2.0") + `' > "$HOME/installed"; echo "error: x" > "$HOME/differs"; exit 1`,
				"did not finish", "changed nothing"},
			{"damaged but called a success", `echo '` + kind.prints("1.2.0") + `' > "$HOME/installed"; echo "error: x" > "$HOME/differs"; exit 0`,
				"did not finish", "Updated"},
			{"installed with a problem", `echo '` + kind.prints("1.2.0") + `' > "$HOME/installed"; echo 1.2.0 > "$HOME/program"; exit 1`,
				"is installed, but", "changed nothing"},
			{"another version", `echo '` + kind.prints("1.3.0") + `' > "$HOME/installed"; echo 1.3.0 > "$HOME/program"; exit 0`,
				"Rolecall " + version("1.3.0") + " is installed now, not 1.2.0", "changed nothing"},
			{"removed", `: > "$HOME/installed"; exit 1`, "did not finish", "changed nothing"},
		} {
			t.Run(kind.name+"/"+tc.name, func(t *testing.T) {
				e := newUpdateEnv(t, kind, "1.1.0")
				e.set("install.sh", tc.install)
				out, _, err := e.update()
				if err == nil || !strings.Contains(out, tc.want) || strings.Contains(out, tc.never) {
					t.Fatalf("want %q and never %q: %v\n%s", tc.want, tc.never, err, out)
				}
			})
		}
	}
}

// curl | sh runs whatever arrived, so a download cut anywhere must do nothing.
func TestPartOfTheScriptInstallsNothing(t *testing.T) {
	e := newUpdateEnv(t, updateKinds[0], "1.1.0")
	whole := len(strings.TrimRight(e.script, "\n"))
	for end := 0; end < whole-len(` "$@"`); end += 97 {
		out, _ := e.runCommand(exec.Command("sh"), e.script[:end], "ROLECALL_VERSION=v1.2.0", "ROLECALL_UPDATE=deb")
		if exists(filepath.Join(e.home, "sudo.log")) {
			t.Fatalf("the first %d bytes of the script ran sudo\n%s", end, out)
		}
	}
}
