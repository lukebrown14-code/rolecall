package scripts_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// installEnv is a throwaway machine for running install.sh: a HOME, a release
// directory served over file://, and a bin directory of stub commands that
// shadows uname (and hdiutil) so the script's platform branches run on Linux.
type installEnv struct {
	t       *testing.T
	home    string
	release string
	stubs   string
}

func newInstallEnv(t *testing.T, uname, machine string) *installEnv {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is required")
	}
	e := &installEnv{t: t, home: t.TempDir(), release: t.TempDir(), stubs: t.TempDir()}
	e.stub("uname", fmt.Sprintf("case \"$1\" in -s) echo %s ;; -m) echo %s ;; esac", uname, machine))
	return e
}

func (e *installEnv) stub(name, body string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.stubs, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

// publish writes name into the release directory and lists it in checksums.txt.
func (e *installEnv) publish(name string, content []byte) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.release, name), content, 0o644); err != nil {
		e.t.Fatal(err)
	}
	line := fmt.Sprintf("%x  %s\n", sha256.Sum256(content), name)
	f, err := os.OpenFile(filepath.Join(e.release, "checksums.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(line); err != nil {
		e.t.Fatal(err)
	}
}

func (e *installEnv) run(extra ...string) (string, error) {
	e.t.Helper()
	cmd := exec.Command("sh", "../install.sh")
	cmd.Env = append(os.Environ(),
		"PATH="+e.stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+e.home,
		"ROLECALL_VERSION=v9.9.9",
		"ROLECALL_BASE_URL=file://"+e.release,
		"ROLECALL_PREFIX="+filepath.Join(e.home, ".local"),
	)
	cmd.Env = append(cmd.Env, extra...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// fakeMacApp stubs hdiutil so that "attach" mounts a fake Rolecall.app (a script
// standing in for the Universal binary, with a Plugin beside it as in the real bundle).
func (e *installEnv) fakeMacApp() {
	e.t.Helper()
	app := filepath.Join(e.t.TempDir(), "Rolecall.app")
	for path, mode := range map[string]os.FileMode{
		"Contents/MacOS/rolecall":             0o755,
		"Contents/Resources/plugin/README.md": 0o644,
		"Contents/Info.plist":                 0o644,
	} {
		full := filepath.Join(app, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("#!/bin/sh\necho fake rolecall\n"), mode); err != nil {
			e.t.Fatal(err)
		}
	}
	e.stub("hdiutil", `
case "$1" in
  attach)
    while [ "$#" -gt 0 ]; do
      [ "$1" = -mountpoint ] && mount="$2"
      shift
    done
    cp -R "`+app+`" "$mount/Rolecall.app"
    ;;
  detach) ;;
  *) exit 1 ;;
esac`)
}

func TestInstallMacDesktopInstallsAppAndLinksRolecall(t *testing.T) {
	e := newInstallEnv(t, "Darwin", "arm64")
	e.fakeMacApp()
	e.publish("rolecall_macos_universal.dmg", []byte("not a real disk image"))
	appDir := filepath.Join(e.home, "Apps")

	out, err := e.run("ROLECALL_APP_DIR=" + appDir)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	app := filepath.Join(appDir, "Rolecall.app")
	if _, err := os.Stat(filepath.Join(app, "Contents", "Resources", "plugin", "README.md")); err != nil {
		t.Fatalf("Plugin missing from installed app: %v\n%s", err, out)
	}
	link := filepath.Join(e.home, ".local", "bin", "rolecall")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("rolecall is not a symlink: %v\n%s", err, out)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(app, "Contents", "MacOS", "rolecall"))
	got, _ := filepath.EvalSymlinks(target)
	if got != want {
		t.Fatalf("link target %q, want %q", got, want)
	}

	// Running it again replaces the app in place.
	if out, err := e.run("ROLECALL_APP_DIR=" + appDir); err != nil {
		t.Fatalf("reinstall failed: %v\n%s", err, out)
	}
}

func TestInstallMacRefusesToReplaceAFolderThatIsNotAnApp(t *testing.T) {
	e := newInstallEnv(t, "Darwin", "x86_64")
	e.fakeMacApp()
	e.publish("rolecall_macos_universal.dmg", []byte("dmg"))
	appDir := filepath.Join(e.home, "Apps")
	precious := filepath.Join(appDir, "Rolecall.app", "mine.txt")
	if err := os.MkdirAll(filepath.Dir(precious), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(precious, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("ROLECALL_APP_DIR=" + appDir)
	if err == nil || !strings.Contains(out, "is not a Rolecall app") {
		t.Fatalf("want a refusal, got err=%v\n%s", err, out)
	}
	if _, err := os.Stat(precious); err != nil {
		t.Fatalf("existing folder was touched: %v", err)
	}
}

func TestInstallMacRejectsChecksumMismatch(t *testing.T) {
	e := newInstallEnv(t, "Darwin", "arm64")
	e.fakeMacApp()
	e.publish("rolecall_macos_universal.dmg", []byte("dmg"))
	if err := os.WriteFile(filepath.Join(e.release, "rolecall_macos_universal.dmg"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("ROLECALL_APP_DIR=" + filepath.Join(e.home, "Apps"))
	if err == nil || !strings.Contains(out, "checksum mismatch") {
		t.Fatalf("want checksum failure, got err=%v\n%s", err, out)
	}
}

// tarball builds a release archive holding a fake rolecall and plugin/.
func (e *installEnv) tarball(name string) {
	e.t.Helper()
	src := e.t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "plugin"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "rolecall"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	archive := filepath.Join(e.t.TempDir(), name)
	if out, err := exec.Command("tar", "-czf", archive, "-C", src, "rolecall", "plugin").CombinedOutput(); err != nil {
		e.t.Fatalf("tar: %v\n%s", err, out)
	}
	content, err := os.ReadFile(archive)
	if err != nil {
		e.t.Fatal(err)
	}
	e.publish(name, content)
}

func TestInstallMacNoguiUsesTarball(t *testing.T) {
	e := newInstallEnv(t, "Darwin", "arm64")
	e.tarball("rolecall_nogui_darwin_arm64.tar.gz")
	out, err := e.run("ROLECALL_VARIANT=nogui")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".local", "share", "rolecall", "plugin")); err != nil {
		t.Fatalf("tarball layout missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.home, "Applications")); err == nil {
		t.Fatal("nogui must not create an app directory")
	}
}

func TestInstallLinuxStillUsesTarball(t *testing.T) {
	e := newInstallEnv(t, "Linux", "aarch64")
	e.tarball("rolecall_linux_arm64.tar.gz")
	out, err := e.run()
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	link, err := os.Readlink(filepath.Join(e.home, ".local", "bin", "rolecall"))
	if err != nil || !strings.HasSuffix(link, "share/rolecall/rolecall") {
		t.Fatalf("link = %q, %v", link, err)
	}
}
