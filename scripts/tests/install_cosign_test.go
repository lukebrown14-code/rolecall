package scripts_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// These run install.sh on a computer without Cosign. The script holds the checksums of the real
// Cosign, and no setting changes them, so a test that lets a stand-in run puts its checksum in a
// copy of the script. desktop/tests/update-command.py also runs the real Cosign.

const cosignRelease = "https://github.com/sigstore/cosign/releases/download/"

var cosignSum = regexp.MustCompile(`\b[0-9a-f]{64}\b`)

// cosignPackage is a stand-in for Cosign's release file. The program records how it was run.
func (e *installEnv) cosignPackage(arch, verifies string, mode int64) []byte {
	e.t.Helper()
	program := `#!/bin/sh
echo "$1" >> "` + e.home + `/cosign.ran"
[ "$1" = verify-blob ] || exit 0
env > "` + e.home + `/cosign.env"
mkdir -p "$HOME/.sigstore"
` + verifies + "\n"
	var file bytes.Buffer
	zip := gzip.NewWriter(&file)
	archive := tar.NewWriter(zip)
	if err := archive.WriteHeader(&tar.Header{Name: "usr/bin/cosign-linux-" + arch, Mode: mode, Size: int64(len(program))}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := archive.Write([]byte(program)); err != nil {
		e.t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		e.t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		e.t.Fatal(err)
	}
	return file.Bytes()
}

// withoutCosign takes Cosign off this computer, and serves file in its place. trusted puts the
// checksum of file in the script. It returns the settings to run the script with.
func (e *installEnv) withoutCosign(file []byte, trusted bool) []string {
	e.t.Helper()
	if runtime.GOOS != "linux" {
		e.t.Skip("system packages are Linux only")
	}
	for _, name := range []string{"cosign", "curl", "id"} {
		_ = os.Remove(filepath.Join(e.stubs, name))
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		e.t.Fatal(err)
	}
	tools, temp := e.t.TempDir(), filepath.Join(e.home, "temporary files")
	for _, name := range []string{"awk", "cat", "chmod", "cp", "cut", "env", "find", "grep", "gzip", "head", "ln", "mkdir",
		"mktemp", "mv", "readlink", "rm", "sed", "sh", "sha256sum", "sort", "stat", "tail", "tar", "touch", "tr"} {
		path, err := exec.LookPath(name)
		if err != nil {
			e.t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(tools, name)); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := os.Mkdir(temp, 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.home, "cosign.apk"), file, 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.stub("id", "echo 1000")
	// download runs: curl -fsSL -o FILE ADDRESS
	e.stub("curl", `case "$4" in
		`+cosignRelease+`*) echo "$4" >> "$HOME/cosign.fetched"; cp "$HOME/cosign.apk" "$3" ;;
		*) exec `+curl+` "$@" ;;
	esac`)
	if trusted {
		script, err := os.ReadFile(e.script)
		if err != nil {
			e.t.Fatal(err)
		}
		if found := cosignSum.FindAll(script, -1); len(found) != 2 {
			e.t.Fatalf("want one checksum for each processor in install.sh, got %q", found)
		}
		e.script = filepath.Join(e.t.TempDir(), "install.sh")
		script = cosignSum.ReplaceAll(script, []byte(fmt.Sprintf("%x", sha256.Sum256(file))))
		if err := os.WriteFile(e.script, script, 0o600); err != nil {
			e.t.Fatal(err)
		}
	}
	return []string{"PATH=" + e.stubs + string(os.PathListSeparator) + tools, "TMPDIR=" + temp}
}

// kept reports what a run left behind that it should have deleted.
func (e *installEnv) kept() string {
	e.t.Helper()
	left, err := os.ReadDir(filepath.Join(e.home, "temporary files"))
	if err != nil {
		e.t.Fatal(err)
	}
	if exists(filepath.Join(e.home, ".sigstore")) {
		return ".sigstore in the home folder"
	}
	if len(left) > 0 {
		return left[0].Name()
	}
	return ""
}

func (e *installEnv) log(name string) string {
	content, _ := os.ReadFile(filepath.Join(e.home, name))
	return string(content)
}

func TestUpdateFetchesCosignForOneRun(t *testing.T) {
	for _, kind := range updateKinds {
		t.Run(kind.name, func(t *testing.T) {
			e := newUpdateEnv(t, kind, "1.1.0")
			env := e.withoutCosign(e.cosignPackage("amd64", `case "$*" in *"/release.yml@refs/tags/v1.2.0 "*) ;; *) exit 1 ;; esac`, 0o755), true)
			out, installs, err := e.update(append(env,
				// Meant for another Cosign. This one must not take its trust from them.
				"COSIGN_TRUSTED_ROOT=/fictional", "SIGSTORE_ROOT_FILE=/fictional", "TUF_ROOT=/fictional", "HTTPS_PROXY=http://fictional")...)
			if err != nil || !strings.HasPrefix(installs, kind.install) || !strings.Contains(out, "Verified the release signature") {
				t.Fatalf("want a verified update, got %q, %v\n%s", installs, err, out)
			}
			for _, want := range []string{"Cosign is not installed", "v3.1.7", "64 MB", "deletes it"} {
				if !strings.Contains(out, want) {
					t.Errorf("the script must say what it downloads, want %q\n%s", want, out)
				}
			}
			if left := e.kept(); left != "" {
				t.Errorf("left %s behind", left)
			}
			ran := e.log("cosign.env")
			for _, setting := range []string{"COSIGN_", "SIGSTORE_", "TUF_", "HOME=" + e.home + "\n"} {
				if strings.Contains(ran, "\n"+setting) || strings.HasPrefix(ran, setting) {
					t.Errorf("Cosign ran with %s\n%s", setting, ran)
				}
			}
			if !strings.Contains(ran, "HTTPS_PROXY=http://fictional\n") {
				t.Errorf("Cosign needs the proxy settings\n%s", ran)
			}
			if sudo := e.read("sudo.log"); sudo != "sh\n" {
				t.Errorf("only the install may use sudo, got %q", sudo)
			}
		})
	}
}

func TestInstallFetchesCosignForThisProcessor(t *testing.T) {
	for _, tc := range []struct {
		system, version, machine, arch, file string
		kind                                 updateKind
	}{
		{"ubuntu", "24.04", "x86_64", "amd64", "cosign_3.1.7_x86_64.apk", updateKinds[0]},
		{"debian", "13", "aarch64", "arm64", "cosign_3.1.7_aarch64.apk", updateKinds[0]},
		{"arch", "rolling", "x86_64", "amd64", "cosign_3.1.7_x86_64.apk", updateKinds[1]},
		{"archarm", "rolling", "aarch64", "arm64", "cosign_3.1.7_aarch64.apk", updateKinds[1]},
	} {
		t.Run(tc.system, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", tc.machine)
			e.linuxRelease(tc.system, tc.version)
			e.publish(strings.Replace(tc.kind.file, "amd64", tc.arch, 1), []byte("fake package"))
			e.publish("checksums.txt.sigstore.json", []byte("{}"))
			e.systemPackages(tc.kind, "1.0.0")
			e.stub("sudo", "unpack")
			env := e.withoutCosign(e.cosignPackage(tc.arch, "exit 0", 0o755), true)
			out, err := e.run(append(env, "ROLECALL_VERSION=v1.0.0")...)
			if err != nil || !strings.Contains(out, "Installed Rolecall.") {
				t.Fatalf("want an install, got %v\n%s", err, out)
			}
			if fetched := e.log("cosign.fetched"); fetched != cosignRelease+"v3.1.7/"+tc.file+"\n" {
				t.Errorf("want %s, got %q", tc.file, fetched)
			}
			if left := e.kept(); left != "" {
				t.Errorf("left %s behind", left)
			}
		})
	}
}

func TestNothingIsInstalledWithoutCosign(t *testing.T) {
	good := func(e *installEnv) []byte { return e.cosignPackage("amd64", "exit 0", 0o755) }
	for _, tc := range []struct {
		name, want string
		file       func(e *installEnv) []byte
		untrusted  bool
		breaks     func(e *installEnv)
		runs       string // what was asked of Cosign
	}{
		{name: "another file", want: "not the file this script expects", file: good, untrusted: true},
		{name: "no internet or a full disk", want: "could not download Cosign", file: good,
			breaks: func(e *installEnv) {
				e.stub("curl", strings.Replace(e.stubbed("curl"), `cp "$HOME/cosign.apk" "$3"`, `head -c 9 "$HOME/cosign.apk" > "$3"; exit 18`, 1))
			}},
		{name: "the terminal closes", want: "downloads Cosign", file: good,
			breaks: func(e *installEnv) {
				e.stub("curl", strings.Replace(e.stubbed("curl"), ` ;;`, `; kill -HUP "$PPID" ;;`, 1))
			}},
		{name: "the disk fills up", want: "could not unpack Cosign", file: good,
			breaks: func(e *installEnv) { e.stub("tar", "echo 'No space left on device' >&2; exit 2") }},
		{name: "a folder that runs no programs", want: "TMPDIR", // the same error as on such a disk
			file: func(e *installEnv) []byte { return e.cosignPackage("amd64", "exit 0", 0o644) }},
		{name: "a bad signature", want: "did not verify", runs: "version\nverify-blob\n",
			file: func(e *installEnv) []byte { return e.cosignPackage("amd64", "exit 1", 0o755) }},
		{name: "as administrator", want: "without sudo", file: good,
			breaks: func(e *installEnv) { e.stub("id", "echo 0") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newUpdateEnv(t, updateKinds[0], "1.1.0")
			env := e.withoutCosign(tc.file(e.installEnv), !tc.untrusted)
			if tc.breaks != nil {
				tc.breaks(e.installEnv)
			}
			for _, kind := range []string{"deb", ""} {
				name := "update"
				if kind == "" {
					name = "first install"
					e.linuxRelease("ubuntu", "24.04")
					e.set("installed", "")
				}
				_ = os.Remove(filepath.Join(e.home, "cosign.ran"))
				out, installs, err := e.update(append(env, "ROLECALL_UPDATE="+kind)...)
				if err == nil || !strings.Contains(out, tc.want) || installs != "" || e.read("sudo.log") != "" {
					t.Errorf("%s: want %q and no sudo, got %q, %v\n%s", name, tc.want, e.read("sudo.log"), err, out)
				}
				if ran := e.log("cosign.ran"); ran != tc.runs {
					t.Errorf("%s: Cosign ran %q, want %q", name, ran, tc.runs)
				}
				if left := e.kept(); left != "" {
					t.Errorf("%s: left %s behind", name, left)
				}
			}
		})
	}
}

// stubbed returns the body of a stand-in.
func (e *installEnv) stubbed(name string) string {
	e.t.Helper()
	content, err := os.ReadFile(filepath.Join(e.stubs, name))
	if err != nil {
		e.t.Fatal(err)
	}
	return strings.TrimPrefix(string(content), "#!/bin/sh\n")
}

func TestCosignIsFetchedOnlyForASystemPackageWithoutIt(t *testing.T) {
	t.Run("already here", func(t *testing.T) {
		e := newUpdateEnv(t, updateKinds[0], "1.1.0")
		env := e.withoutCosign(nil, false)
		e.stub("cosign", `env > "$HOME/cosign.env"`)
		out, _, err := e.update(append(env, "TUF_ROOT=/fictional")...)
		if err != nil || e.log("cosign.fetched") != "" || !strings.Contains(out, "Verified the release signature") {
			t.Fatalf("want the Owner's own Cosign, got %v\n%s", err, out)
		}
		if ran := e.log("cosign.env"); !strings.Contains(ran, "HOME="+e.home+"\n") || !strings.Contains(ran, "TUF_ROOT=/fictional\n") {
			t.Errorf("the Owner's Cosign must keep the Owner's settings\n%s", ran)
		}
	})
	for name, setting := range map[string]string{"rolecall_linux_amd64.tar.gz": "ROLECALL_VARIANT=", "rolecall_nogui_linux_amd64.tar.gz": "ROLECALL_VARIANT=nogui"} {
		t.Run(name, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", "x86_64")
			e.tarball(name)
			// A setting of the same name as one of the script's own must not stand in for Cosign.
			out, err := e.run(append(e.withoutCosign(nil, false), setting, "cosign=true")...)
			if err != nil || e.log("cosign.fetched") != "" || !strings.Contains(out, "only the SHA-256 checksum") {
				t.Fatalf("want the checksum only, got %v\n%s", err, out)
			}
		})
	}
}
