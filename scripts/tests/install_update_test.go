package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// These run install.sh as the app's update command does, with stand-ins for the package
// managers. desktop/tests/update-command.py runs the command with real ones.

type updateKind struct {
	name, file, sudo string
	// prints is what the package manager says of an installed or downloaded version.
	prints func(version string) string
}

var updateKinds = []updateKind{
	{"deb", "rolecall_linux_amd64.deb", "apt-get install ", func(v string) string { return "installed " + v }},
	{"arch", "rolecall_linux_amd64.pkg.tar.zst", "pacman -U ", func(v string) string { return "rolecall " + v + "-1" }},
}

const newerThan = `[ "$1" != "$2" ] && [ "$(printf '%s\n' "$1" "$2" | sort -V | tail -n 1)" = "$1" ]`

// newUpdateEnv is a computer with installed of this kind, and a signed release v1.2.0. Linux Mint
// is not a system that the script installs on, but a .deb works there, so an update must too.
func newUpdateEnv(t *testing.T, kind updateKind, installed string) *installEnv {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("system packages are Linux only")
	}
	e := newInstallEnv(t, "Linux", "x86_64")
	e.linuxRelease("linuxmint", "22")
	e.publish(kind.file, []byte("rolecall 1.2.0"))
	e.publish("checksums.txt.sigstore.json", []byte("v1.2.0"))
	e.setInstalled(kind.prints(installed))
	e.stub("cosign", `for arg; do case "$arg" in
		*/release.yml@refs/tags/"$(cat "`+e.release+`/checksums.txt.sigstore.json")") exit 0 ;;
	esac; done; exit 1`)
	e.stub("dpkg-query", `cat "$HOME/installed"`)
	e.stub("dpkg", `set -- "$2" "$4"; `+newerThan)
	e.stub("dpkg-deb", `cat "$3"`)
	e.stub("vercmp", `set -- "${1%-1}" "${2%-1}"; if `+newerThan+`; then echo 1; else echo 0; fi`)
	e.stub("pacman", `case "$1" in -Q) cat "$HOME/installed" ;; -Qkq) cat "$HOME/broken" 2>/dev/null ;; -Qp) echo "$(cat "$2")-1" ;; *) exit 99 ;; esac`)
	e.stub("apt-get", "exit 99")
	e.stub("sudo", `echo "$*" >> "$HOME/sudo.log"; echo '`+kind.prints("1.2.0")+`' > "$HOME/installed"`)
	return e
}

func (e *installEnv) setInstalled(state string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.home, "installed"), []byte(state), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *installEnv) update(kind updateKind, extra ...string) (out, sudo string, err error) {
	e.t.Helper()
	out, err = e.run(append([]string{"ROLECALL_VERSION=v1.2.0", "ROLECALL_UPDATE=" + kind.name, "XDG_DATA_HOME="}, extra...)...)
	log, _ := os.ReadFile(filepath.Join(e.home, "sudo.log"))
	return out, string(log), err
}

func TestUpdateInstallsTheSameKindOfPackage(t *testing.T) {
	for _, kind := range updateKinds {
		t.Run(kind.name, func(t *testing.T) {
			e := newUpdateEnv(t, kind, "1.1.0")
			out, sudo, err := e.update(kind)
			if err != nil || !strings.HasPrefix(sudo, kind.sudo) || !strings.HasSuffix(sudo, "/"+kind.file+"\n") || strings.Count(sudo, "\n") != 1 {
				t.Fatalf("want one %q of %s, got %q, %v\n%s", kind.sudo, kind.file, sudo, err, out)
			}
			if !strings.Contains(out, "administrator password") || !strings.Contains(out, "Updated Rolecall to 1.2.0") {
				t.Errorf("output must announce the password and the result\n%s", out)
			}
			if exists(filepath.Join(e.home, ".local")) {
				t.Error("update wrote to the home-folder install")
			}
		})
	}
}

func TestUpdateFinishesAnInstallThatStopped(t *testing.T) {
	kind := updateKinds[0]
	e := newUpdateEnv(t, kind, "1.2.0")
	e.setInstalled("half-configured 1.2.0")
	if out, sudo, err := e.update(kind); err != nil || !strings.HasPrefix(sudo, kind.sudo) {
		t.Fatalf("want the same version installed again, got %q, %v\n%s", sudo, err, out)
	}
}

func TestUpdateStopsBeforeSudo(t *testing.T) {
	for _, kind := range updateKinds {
		for _, tc := range []struct {
			name, installed, want string
			fails                 bool
			breaks                func(e *installEnv)
			env                   []string
		}{
			{name: "same version", installed: "1.2.0", want: "already installed"},
			{name: "newer version", installed: "1.10.0", want: "newer than 1.2.0", fails: true},
			{name: "not installed", installed: "1.1.0", want: "nothing to update", fails: true,
				breaks: func(e *installEnv) { e.setInstalled("") }},
			{name: "no finished version", installed: "1.1.0", want: "needs the version", fails: true,
				env: []string{"ROLECALL_VERSION="}},
			{name: "another release's signature", installed: "1.1.0", want: "did not verify", fails: true,
				breaks: func(e *installEnv) { e.publish("checksums.txt.sigstore.json", []byte("v1.1.0")) }},
			{name: "another version in the package", installed: "1.1.0", want: "the download is not Rolecall 1.2.0", fails: true,
				breaks: func(e *installEnv) { e.publish(kind.file, []byte("rolecall 1.0.0")) }},
			{name: "changed package", installed: "1.1.0", want: "checksum mismatch", fails: true,
				breaks: func(e *installEnv) {
					if err := os.WriteFile(filepath.Join(e.release, kind.file), []byte("rolecall 1.2.0 changed"), 0o600); err != nil {
						e.t.Fatal(err)
					}
				}},
			{name: "release without the package", installed: "1.1.0", want: "has no package for this computer", fails: true,
				breaks: func(e *installEnv) {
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
				out, sudo, err := e.update(kind, tc.env...)
				if (err != nil) != tc.fails || !strings.Contains(out, tc.want) || sudo != "" {
					t.Fatalf("want %q and no sudo, got sudo %q, %v\n%s", tc.want, sudo, err, out)
				}
			})
		}
	}
}

func TestFailedUpdateSaysWhatIsInstalled(t *testing.T) {
	for _, kind := range updateKinds {
		t.Run(kind.name, func(t *testing.T) {
			e := newUpdateEnv(t, kind, "1.1.0")
			// pacman exits 0 when the Owner lets it skip the package.
			for _, status := range []string{"1", "0"} {
				e.stub("sudo", "exit "+status)
				out, _, err := e.update(kind)
				if err == nil || !strings.Contains(out, "cancelled or could not be installed") || !strings.Contains(out, "Nothing was changed. Rolecall 1.1.0") {
					t.Fatalf("an update that did nothing must say the old version stays: %v\n%s", err, out)
				}
			}
			// The second try starts from the broken state, where pacman already gives the new version.
			e.stub("sudo", `echo "$*" >> "$HOME/sudo.log"
				case "$1" in
					apt-get) echo "half-installed 1.1.0" > "$HOME/installed" ;;
					pacman) echo "rolecall 1.2.0-1" > "$HOME/installed"; echo "error: could not open file" > "$HOME/broken" ;;
				esac; exit 1`)
			for try := range 2 {
				out, sudo, err := e.update(kind)
				if err == nil || strings.Count(sudo, "\n") != try+1 || !strings.Contains(out, "stopped partway") || strings.Contains(out, "Nothing was changed") {
					t.Fatalf("a broken install must not be called unchanged: %v\n%s", err, out)
				}
			}
		})
	}
}

// curl | sh runs whatever arrived, so a download cut anywhere must do nothing.
func TestPartOfTheScriptInstallsNothing(t *testing.T) {
	kind := updateKinds[0]
	e := newUpdateEnv(t, kind, "1.1.0")
	script, err := os.ReadFile("../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	whole := len(strings.TrimRight(string(script), "\n"))
	for end := 0; end < whole-len(` "$@"`); end += 97 {
		out, _ := e.runCommand(exec.Command("sh"), string(script[:end]), "ROLECALL_VERSION=v1.2.0", "ROLECALL_UPDATE=deb")
		if exists(filepath.Join(e.home, "sudo.log")) {
			t.Fatalf("the first %d bytes of the script ran sudo\n%s", end, out)
		}
	}
}
