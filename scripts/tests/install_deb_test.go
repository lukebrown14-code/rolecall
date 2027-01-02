package scripts_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func (e *installEnv) linuxRelease(id, version string) {
	e.t.Helper()
	e.stub("cat", fmt.Sprintf(`if [ "$1" = /etc/os-release ]; then
	printf 'ID=%%s\nVERSION_ID="%%s"\n' %s %s
else
	exec /bin/cat "$@"
fi`, id, version))
}

func TestInstallLinuxV1ChoosesSignedDeb(t *testing.T) {
	for _, tc := range []struct{ id, version, machine, arch string }{
		{"ubuntu", "24.04", "x86_64", "amd64"},
		{"ubuntu", "26.04", "aarch64", "arm64"},
		{"debian", "13", "x86_64", "amd64"},
	} {
		t.Run(tc.id+tc.version, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", tc.machine)
			e.linuxRelease(tc.id, tc.version)
			name := "rolecall_linux_" + tc.arch + ".deb"
			e.publish(name, []byte("fake package"))
			e.publish("checksums.txt.sigstore.json", []byte("{}"))
			e.stub("cosign", "exit 0")
			e.systemPackages(updateKinds[0], "1.0.0")
			e.stub("apt-get", "exit 99")
			e.stub("sudo", `test "$1:$2" = apt-get:install &&
				test "${3##*/}" = `+name+` && test "$(cat "$3")" = "fake package" &&
				touch "$HOME/apt-called" && unpack`)
			out, err := e.run("ROLECALL_VERSION=v1.0.0")
			if err != nil || !exists(filepath.Join(e.home, "apt-called")) ||
				!strings.Contains(out, "administrator password") {
				t.Fatalf("want a package install through sudo, got %v\n%s", err, out)
			}
			if exists(filepath.Join(e.home, ".local")) {
				t.Fatal("package install wrote to the old install prefix")
			}
		})
	}
}

func TestInstallLinuxV1ChoosesSignedArchPackage(t *testing.T) {
	for _, tc := range []struct{ id, machine, arch string }{
		{"arch", "x86_64", "amd64"},
		{"archarm", "aarch64", "arm64"},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", tc.machine)
			e.linuxRelease(tc.id, "rolling")
			name := "rolecall_linux_" + tc.arch + ".pkg.tar.zst"
			e.publish(name, []byte("fake package"))
			e.publish("checksums.txt.sigstore.json", []byte("{}"))
			e.stub("cosign", "exit 0")
			e.systemPackages(updateKinds[1], "1.0.0")
			e.stub("sudo", `test "$1:$2:$3" = pacman:-U:--needed &&
				test "${4##*/}" = `+name+` && test "$(cat "$4")" = "fake package" &&
				touch "$HOME/pacman-called" && unpack`)
			out, err := e.run("ROLECALL_VERSION=v1.0.0")
			if err != nil || !exists(filepath.Join(e.home, "pacman-called")) ||
				!strings.Contains(out, "administrator password") {
				t.Fatalf("want a package install through sudo, got %v\n%s", err, out)
			}
			if exists(filepath.Join(e.home, ".local")) {
				t.Fatal("package install wrote to the old install prefix")
			}
		})
	}
}

func TestInstallUnversionedArchMirror(t *testing.T) {
	for _, tc := range []struct{ id, machine, arch string }{
		{"arch", "x86_64", "amd64"},
		{"archarm", "aarch64", "arm64"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", tc.machine)
			e.linuxRelease(tc.id, "rolling")
			e.tarball("rolecall_linux_" + tc.arch + ".tar.gz")
			name := "rolecall_linux_" + tc.arch + ".pkg.tar.zst"
			e.publish(name, []byte("fake package"))
			e.publish("checksums.txt.sigstore.json", []byte("{}"))
			e.stub("cosign", "exit 0")
			e.systemPackages(updateKinds[1], "1.0.0")
			e.stub("sudo", `test "$1:$2:$3" = pacman:-U:--needed &&
				test "${4##*/}" = `+name+` && touch "$HOME/pacman-called" && unpack`)
			out, err := e.run("ROLECALL_VERSION=")
			if err != nil || !exists(filepath.Join(e.home, "pacman-called")) ||
				exists(filepath.Join(e.home, ".local", "bin", "rolecall")) {
				t.Fatalf("want unversioned mirror to install the Arch package: %v\n%s", err, out)
			}
		})
	}
}

func TestInstallUnversionedDebianMirrorWithoutDebDoesNotUseArchPackage(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.linuxRelease("debian", "13")
	e.tarball("rolecall_linux_amd64.tar.gz")
	e.publish("rolecall_linux_amd64.pkg.tar.zst", []byte("Arch package"))
	e.publish("checksums.txt.sigstore.json", []byte("{}"))
	e.stub("cosign", "exit 0")
	e.stub("sudo", `touch "$HOME/sudo-called"; exit 99`)
	out, err := e.run("ROLECALL_VERSION=")
	if err == nil || !strings.Contains(out, "desktop window has no package") ||
		exists(filepath.Join(e.home, "sudo-called")) ||
		exists(filepath.Join(e.home, ".local", "bin", "rolecall")) {
		t.Fatalf("want the installer to refuse an Arch-only package on Debian: %v\n%s", err, out)
	}
}

func TestInstallLinuxV1WithoutPackageLeavesInstallAlone(t *testing.T) {
	for _, tc := range []struct{ id, version, machine string }{
		{"fedora", "43", "x86_64"},
		{"ubuntu", "22.04", "x86_64"},
		{"ubuntu", "24.04", "x86_64"}, // Supported distro, but no package in the release.
		{"arch", "rolling", "x86_64"}, // Supported distro, but no package in the release.
		{"archarm", "rolling", "aarch64"},
	} {
		t.Run(tc.id+tc.version, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", tc.machine)
			e.linuxRelease(tc.id, tc.version)
			arch := "amd64"
			if tc.machine == "aarch64" {
				arch = "arm64"
			}
			e.tarball("rolecall_linux_" + arch + ".tar.gz")
			if out, err := e.run(); err != nil {
				t.Fatalf("set up 0.x install: %v\n%s", err, out)
			}
			e.stub("sudo", `touch "$HOME/sudo-called"; exit 99`)
			out, err := e.run("ROLECALL_VERSION=v1.0.0")
			if err == nil {
				t.Fatalf("want a refusal, got %s", out)
			}
			for _, want := range []string{"desktop window has no package", "ROLECALL_VARIANT=nogui", "0.x"} {
				if !strings.Contains(out, want) {
					t.Errorf("want %q in output\n%s", want, out)
				}
			}
			if exists(filepath.Join(e.home, "sudo-called")) ||
				!exists(filepath.Join(e.home, ".local", "bin", "rolecall")) {
				t.Fatal("running the V1 installer changed the existing install or called sudo")
			}
		})
	}
}

func TestInstallLinuxV1UnsupportedArchitectureOffersAlternatives(t *testing.T) {
	e := newInstallEnv(t, "Linux", "riscv64")
	e.linuxRelease("debian", "13")
	out, err := e.run("ROLECALL_VERSION=v1.0.0")
	if err == nil || !strings.Contains(out, "ROLECALL_VARIANT=nogui") || !strings.Contains(out, "stay on 0.x") {
		t.Fatalf("want alternatives for an unsupported architecture, got %v\n%s", err, out)
	}
}

func TestInstallLinuxV1RefusesUnsignedOrDamagedDeb(t *testing.T) {
	for _, signature := range []string{"missing", "bad", "valid"} {
		t.Run(signature, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", "x86_64")
			e.linuxRelease("ubuntu", "24.04")
			name := "rolecall_linux_amd64.deb"
			e.publish(name, []byte("original package"))
			want := "requires cosign and a verified release signature"
			e.stub("cosign", "exit 0")
			if signature != "missing" {
				e.publish("checksums.txt.sigstore.json", []byte("{}"))
				if signature == "bad" {
					e.stub("cosign", "exit 1")
					want = "did not verify"
				} else {
					if err := os.WriteFile(filepath.Join(e.release, name), []byte("changed"), 0o644); err != nil {
						t.Fatal(err)
					}
					want = "checksum mismatch"
				}
			}
			e.stub("sudo", `touch "$HOME/sudo-called"; exit 99`)
			out, err := e.run("ROLECALL_VERSION=v1.0.0")
			if err == nil || !strings.Contains(out, want) || exists(filepath.Join(e.home, "sudo-called")) {
				t.Fatalf("want refusal before sudo with %q, got %v\n%s", want, err, out)
			}
		})
	}
}

func TestInstallUnversionedLinuxMirror(t *testing.T) {
	for _, tc := range []struct {
		name, distro string
		deb, wantDeb bool
	}{
		{"old Fedora mirror", "fedora", false, false},
		{"Debian package preferred", "debian", true, true},
		{"V1 mirror on Fedora", "fedora", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", "x86_64")
			e.linuxRelease(tc.distro, "13")
			e.tarball("rolecall_linux_amd64.tar.gz")
			if tc.deb {
				e.publish("rolecall_linux_amd64.deb", []byte("fake package"))
				e.publish("checksums.txt.sigstore.json", []byte("{}"))
			}
			e.stub("cosign", "exit 0")
			e.systemPackages(updateKinds[0], "1.0.0")
			e.stub("apt-get", "exit 99")
			e.stub("sudo", `test "${3##*/}" = rolecall_linux_amd64.deb && touch "$HOME/apt-called" && unpack`)
			out, err := e.run("ROLECALL_VERSION=")
			if tc.deb && !tc.wantDeb {
				if err == nil || !strings.Contains(out, "desktop window has no package") {
					t.Fatalf("want V1 refusal, got %v\n%s", err, out)
				}
			} else if err != nil {
				t.Fatalf("install failed: %v\n%s", err, out)
			}
			if exists(filepath.Join(e.home, "apt-called")) != tc.wantDeb ||
				exists(filepath.Join(e.home, ".local", "bin", "rolecall")) != !tc.deb {
				t.Fatalf("wrong package selection\n%s", out)
			}
		})
	}
}

func TestInstallDebWarnsAboutLegacyEntriesAndPassesStdin(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.linuxRelease("ubuntu", "24.04")
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo desktop", desktopFiles)
	if out, err := e.run(); err != nil {
		t.Fatalf("install 0.x: %v\n%s", err, out)
	}
	oldBin := filepath.Join(e.home, ".local", "bin", "rolecall")
	oldLauncher := filepath.Join(e.home, ".local", "share", "applications", "dev.rolecall.Rolecall.desktop")
	beforeLink, err := os.Readlink(oldBin)
	if err != nil {
		t.Fatal(err)
	}
	beforeLauncher, err := os.ReadFile(oldLauncher)
	if err != nil {
		t.Fatal(err)
	}
	e.publish("rolecall_linux_amd64.deb", []byte("fake package"))
	e.publish("checksums.txt.sigstore.json", []byte("{}"))
	e.stub("cosign", "exit 0")
	e.systemPackages(updateKinds[0], "1.0.0")
	e.stub("apt-get", "exit 99")
	e.stub("sudo", `if [ -t 0 ]; then unpack; exit 0; fi
		read -r answer && test "$answer" = "yes" && touch "$HOME/apt-read-stdin" && unpack`)
	out, err := e.runWithInput("yes\n", "ROLECALL_VERSION=v1.0.0", "XDG_DATA_HOME=")
	if err != nil {
		t.Fatalf("install V1: %v\n%s", err, out)
	}
	if runtime.GOOS == "linux" && !exists(filepath.Join(e.home, "apt-read-stdin")) {
		t.Fatal("apt did not receive the fallback stdin")
	}
	for _, path := range []string{oldLauncher, oldBin, "/usr/bin/rolecall", "/usr/share/applications/dev.rolecall.Rolecall.desktop"} {
		if !strings.Contains(out, path) {
			t.Errorf("missing warning path %s\n%s", path, out)
		}
	}
	afterLauncher, err := os.ReadFile(oldLauncher)
	if err != nil || string(afterLauncher) != string(beforeLauncher) {
		t.Fatalf("legacy launcher changed: %v", err)
	}
	if afterLink, err := os.Readlink(oldBin); err != nil || afterLink != beforeLink {
		t.Fatalf("legacy symlink changed: %v", err)
	}
}

func TestInstallArchWarnsAboutLegacyEntries(t *testing.T) {
	e := newInstallEnv(t, "Linux", "aarch64")
	e.linuxRelease("archarm", "rolling")
	e.tarballWith("rolecall_linux_arm64.tar.gz", "echo desktop", desktopFiles)
	if out, err := e.run(); err != nil {
		t.Fatalf("install 0.x: %v\n%s", err, out)
	}
	oldBin := filepath.Join(e.home, ".local", "bin", "rolecall")
	oldLauncher := filepath.Join(e.home, ".local", "share", "applications", "dev.rolecall.Rolecall.desktop")
	beforeLink, err := os.Readlink(oldBin)
	if err != nil {
		t.Fatal(err)
	}
	beforeLauncher, err := os.ReadFile(oldLauncher)
	if err != nil {
		t.Fatal(err)
	}
	name := "rolecall_linux_arm64.pkg.tar.zst"
	e.publish(name, []byte("fake package"))
	e.publish("checksums.txt.sigstore.json", []byte("{}"))
	e.stub("cosign", "exit 0")
	e.systemPackages(updateKinds[1], "1.0.0")
	e.stub("sudo", `test "$1:$2:$3" = pacman:-U:--needed &&
		test "${4##*/}" = `+name+` && touch "$HOME/pacman-called" && unpack`)
	out, err := e.run("ROLECALL_VERSION=v1.0.0", "XDG_DATA_HOME=")
	if err != nil || !exists(filepath.Join(e.home, "pacman-called")) {
		t.Fatalf("install Arch package: %v\n%s", err, out)
	}
	for _, path := range []string{oldLauncher, oldBin, "/usr/bin/rolecall", "/usr/share/applications/dev.rolecall.Rolecall.desktop"} {
		if !strings.Contains(out, path) {
			t.Errorf("missing warning path %s\n%s", path, out)
		}
	}
	if afterLink, err := os.Readlink(oldBin); err != nil || afterLink != beforeLink {
		t.Fatalf("legacy symlink changed: %v", err)
	}
	if afterLauncher, err := os.ReadFile(oldLauncher); err != nil || string(afterLauncher) != string(beforeLauncher) {
		t.Fatalf("legacy launcher changed: %v", err)
	}
}

func TestInstallDebReadsAptPromptFromTerminal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires util-linux script")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("requires util-linux script")
	}
	e := newInstallEnv(t, "Linux", "x86_64")
	e.linuxRelease("ubuntu", "24.04")
	e.publish("rolecall_linux_amd64.deb", []byte("fake package"))
	e.publish("checksums.txt.sigstore.json", []byte("{}"))
	e.stub("cosign", "exit 0")
	e.systemPackages(updateKinds[0], "1.0.0")
	e.stub("apt-get", "exit 99")
	e.stub("sudo", `test -t 0 && touch "$HOME/apt-has-terminal" && unpack`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "script", "-qec", "cat '"+e.script+"' | sh", "/dev/null")
	out, err := e.runCommand(cmd, "", "ROLECALL_VERSION=v1.0.0")
	if err != nil || !exists(filepath.Join(e.home, "apt-has-terminal")) {
		t.Fatalf("apt must receive the controlling terminal through a piped install: %v\n%s", err, out)
	}
}

func TestInstallDebExplainsMissingCosignBeforeDownload(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.linuxRelease("debian", "13")
	e.publish("rolecall_linux_amd64.deb", []byte("fake package"))
	// Restrict PATH so this also tests a missing cosign on developer machines that have it.
	for _, name := range []string{"awk", "curl", "mktemp", "rm", "sed", "touch"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(e.stubs, name)); err != nil {
			t.Fatal(err)
		}
	}
	e.stub("sudo", `touch "$HOME/sudo-called"; exit 99`)
	out, err := e.run("ROLECALL_VERSION=v1.0.0", "PATH="+e.stubs)
	if err == nil || !strings.Contains(out, "https://docs.sigstore.dev/cosign/") ||
		strings.Contains(out, "Downloading rolecall_linux") || exists(filepath.Join(e.home, "sudo-called")) {
		t.Fatalf("expected Cosign instructions before package download or sudo: %v\n%s", err, out)
	}
}
