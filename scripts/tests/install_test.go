package scripts_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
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
	testenv.SkipOnWindows(t, "install.sh installs on Linux and macOS; the Windows installer is #512")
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
	sums := filepath.Join(e.release, "checksums.txt")
	var kept []string
	if old, err := os.ReadFile(sums); err == nil {
		for _, l := range strings.Split(strings.TrimSpace(string(old)), "\n") {
			if l != "" && !strings.HasSuffix(l, "  "+name) {
				kept = append(kept, l)
			}
		}
	}
	kept = append(kept, fmt.Sprintf("%x  %s", sha256.Sum256(content), name))
	if err := os.WriteFile(sums, []byte(strings.Join(kept, "\n")+"\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *installEnv) run(extra ...string) (string, error) {
	e.t.Helper()
	return e.runWithInput("", extra...)
}

func (e *installEnv) runWithInput(input string, extra ...string) (string, error) {
	e.t.Helper()
	cmd := exec.Command("sh", "../install.sh")
	if input != "" && runtime.GOOS == "linux" {
		cmd = exec.Command("setsid", "--wait", "sh", "../install.sh")
	}
	return e.runCommand(cmd, input, extra...)
}

func (e *installEnv) runCommand(cmd *exec.Cmd, input string, extra ...string) (string, error) {
	e.t.Helper()
	cmd.Stdin = strings.NewReader(input)
	cmd.Env = append(os.Environ(),
		"PATH="+e.stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+e.home,
		"ROLECALL_VERSION=v0.99.9",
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
	e.tarballWith(name, "echo rolecall fake", nil)
}

// tarballWith builds a release archive whose rolecall runs body and whose extra files
// (name to content) sit beside it. It replaces any earlier archive and checksum for name.
func (e *installEnv) tarballWith(name, body string, extra map[string]string) {
	e.t.Helper()
	src := e.t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "plugin"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin", "README.md"), []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "rolecall"), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		e.t.Fatal(err)
	}
	files := []string{"rolecall", "plugin"}
	for file, content := range extra {
		if err := os.WriteFile(filepath.Join(src, file), []byte(content), 0o644); err != nil {
			e.t.Fatal(err)
		}
		files = append(files, file)
	}
	archive := filepath.Join(e.t.TempDir(), name)
	if out, err := exec.Command("tar", append([]string{"-czf", archive, "-C", src}, files...)...).CombinedOutput(); err != nil {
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

// runInstalled runs the installed rolecall link and returns what it prints.
func (e *installEnv) runInstalled() (string, error) {
	e.t.Helper()
	out, err := exec.Command(filepath.Join(e.home, ".local", "bin", "rolecall"), "--version").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// assertNoStagingLeftovers fails if an install left a staged or previous copy behind.
func (e *installEnv) assertNoStagingLeftovers() {
	e.t.Helper()
	for _, name := range []string{"rolecall.new", "rolecall.previous"} {
		if _, err := os.Stat(filepath.Join(e.home, ".local", "share", name)); err == nil {
			e.t.Errorf("%s left behind", name)
		}
	}
}

func TestInstallUpgradeReplacesBinaryAndPluginTogether(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v1", nil)
	if out, err := e.run(); err != nil {
		t.Fatalf("first install failed: %v\n%s", err, out)
	}
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v2", nil)
	if out, err := e.run(); err != nil {
		t.Fatalf("upgrade failed: %v\n%s", err, out)
	}
	if got, err := e.runInstalled(); err != nil || got != "v2" {
		t.Fatalf("installed rolecall = %q, %v; want v2", got, err)
	}
	plugin, _ := os.ReadFile(filepath.Join(e.home, ".local", "share", "rolecall", "plugin", "README.md"))
	if string(plugin) != "echo v2" {
		t.Fatalf("plugin is %q, want the v2 plugin", plugin)
	}
	e.assertNoStagingLeftovers()
}

func TestInstallKeepsOldInstallWhenNewBinaryDoesNotRun(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v1", nil)
	if out, err := e.run(); err != nil {
		t.Fatalf("first install failed: %v\n%s", err, out)
	}
	// The v2 binary checksums fine but cannot start, as with a missing GTK library.
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo 'error while loading shared libraries: libgtk-4.so.1' >&2; exit 127", nil)
	out, err := e.run()
	if err == nil || !strings.Contains(out, "does not run on this machine") {
		t.Fatalf("want a refusal, got err=%v\n%s", err, out)
	}
	if got, err := e.runInstalled(); err != nil || got != "v1" {
		t.Fatalf("old install = %q, %v; want it still running as v1", got, err)
	}
	plugin, _ := os.ReadFile(filepath.Join(e.home, ".local", "share", "rolecall", "plugin", "README.md"))
	if string(plugin) != "echo v1" {
		t.Fatalf("plugin is %q, want the v1 plugin", plugin)
	}
	e.assertNoStagingLeftovers()
}

func TestInstallRecoversAfterBeingKilledBetweenTheTwoRenames(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v1", nil)
	if out, err := e.run(); err != nil {
		t.Fatalf("first install failed: %v\n%s", err, out)
	}

	// Kill the installer (SIGKILL, so no trap runs) the moment it moves the new copy into
	// place: the old install has been renamed aside and the new one is not there yet.
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v2", nil)
	e.stub("mv", `case "$1" in *share/rolecall.new) kill -9 $PPID; exit 1 ;; esac
exec `+realTool(t, "mv")+` "$@"`)
	if _, err := e.run(); err == nil {
		t.Fatal("the killed install reported success")
	}
	if _, err := e.runInstalled(); err == nil {
		t.Fatal("expected the killed install to leave no rolecall in place before recovery")
	}

	// Retrying with a bad release must not strand the user either: the old install comes back.
	if err := os.Remove(filepath.Join(e.stubs, "mv")); err != nil {
		t.Fatal(err)
	}
	e.tarballWith("rolecall_linux_amd64.tar.gz", "exit 127", nil)
	if out, err := e.run(); err == nil {
		t.Fatalf("a bad release installed: %s", out)
	}
	if got, err := e.runInstalled(); err != nil || got != "v1" {
		t.Fatalf("after recovery rolecall = %q, %v; want v1", got, err)
	}
	e.assertNoStagingLeftovers()

	// And a good release then installs normally.
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v3", nil)
	if out, err := e.run(); err != nil {
		t.Fatalf("install after recovery failed: %v\n%s", err, out)
	}
	if got, _ := e.runInstalled(); got != "v3" {
		t.Fatalf("rolecall = %q, want v3", got)
	}
	e.assertNoStagingLeftovers()
}

func TestInstallRestoresOldInstallWhenTheFinalRenameFails(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v1", nil)
	if out, err := e.run(); err != nil {
		t.Fatalf("first install failed: %v\n%s", err, out)
	}
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo v2", nil)
	e.stub("mv", `case "$1" in *share/rolecall.new) exit 1 ;; esac
exec `+realTool(t, "mv")+` "$@"`)
	out, err := e.run()
	if err == nil || !strings.Contains(out, "previous install was restored") {
		t.Fatalf("want a restore message, got err=%v\n%s", err, out)
	}
	if got, err := e.runInstalled(); err != nil || got != "v1" {
		t.Fatalf("old install = %q, %v; want v1", got, err)
	}
	e.assertNoStagingLeftovers()
}

func TestInstallMacKeepsOldAppWhenNewAppDoesNotRun(t *testing.T) {
	e := newInstallEnv(t, "Darwin", "arm64")
	e.fakeMacApp()
	e.publish("rolecall_macos_universal.dmg", []byte("dmg"))
	appDir := filepath.Join(e.home, "Apps")
	if out, err := e.run("ROLECALL_APP_DIR=" + appDir); err != nil {
		t.Fatalf("first install failed: %v\n%s", err, out)
	}
	bin := filepath.Join(appDir, "Rolecall.app", "Contents", "MacOS", "rolecall")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho old app\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// The next release's app cannot start.
	bad := t.TempDir()
	badApp := filepath.Join(bad, "Rolecall.app")
	if err := os.MkdirAll(filepath.Join(badApp, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(badApp, "Contents", "Resources", "plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badApp, "Contents", "MacOS", "rolecall"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.stub("hdiutil", `
case "$1" in
  attach)
    while [ "$#" -gt 0 ]; do
      [ "$1" = -mountpoint ] && mount="$2"
      shift
    done
    cp -R "`+badApp+`" "$mount/Rolecall.app"
    ;;
  detach) ;;
  *) exit 1 ;;
esac`)
	out, err := e.run("ROLECALL_APP_DIR=" + appDir)
	if err == nil || !strings.Contains(out, "does not run on this machine") {
		t.Fatalf("want a refusal, got err=%v\n%s", err, out)
	}
	got, err := exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(got)) != "old app" {
		t.Fatalf("old app = %q, %v; want it intact", got, err)
	}
	for _, name := range []string{"Rolecall.app.new", "Rolecall.app.previous"} {
		if _, err := os.Stat(filepath.Join(appDir, name)); err == nil {
			t.Errorf("%s left behind", name)
		}
	}
}

// realTool returns the absolute path of a system command, for stubs that wrap it.
func realTool(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is required", name)
	}
	return path
}

const launcherEntry = "[Desktop Entry]\nName=Rolecall\nExec=rolecall\nIcon=dev.rolecall.Rolecall\n"

// desktopFiles are the launcher assets the desktop tarball carries beside rolecall.
var desktopFiles = map[string]string{
	"dev.rolecall.Rolecall.desktop": launcherEntry,
	"dev.rolecall.Rolecall.svg":     "<svg/>",
}

func (e *installEnv) launcher() (entry, icon string) {
	share := filepath.Join(e.home, ".local", "share")
	return filepath.Join(share, "applications", "dev.rolecall.Rolecall.desktop"),
		filepath.Join(share, "icons", "hicolor", "scalable", "apps", "dev.rolecall.Rolecall.svg")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestInstallSwitchingLinuxToNoguiRetiresTheLauncherAndSwitchingBackRestoresIt(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	entry, icon := e.launcher()

	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo desktop", desktopFiles)
	out, err := e.run()
	if err != nil {
		t.Fatalf("desktop install failed: %v\n%s", err, out)
	}
	if !exists(entry) || !exists(icon) || !strings.Contains(out, "Installed desktop entry") {
		t.Fatalf("desktop install should add the launcher\n%s", out)
	}

	e.tarballWith("rolecall_nogui_linux_amd64.tar.gz", "echo nogui", nil)
	out, err = e.run("ROLECALL_VARIANT=nogui")
	if err != nil {
		t.Fatalf("nogui install failed: %v\n%s", err, out)
	}
	if exists(entry) || exists(icon) {
		t.Fatalf("a nogui install left the desktop launcher behind\n%s", out)
	}
	if strings.Contains(out, "Installed desktop entry") {
		t.Fatalf("a nogui install claimed to install a desktop entry\n%s", out)
	}
	if !strings.Contains(out, "Removed the desktop entry") {
		t.Fatalf("the summary should say the entry was removed\n%s", out)
	}

	out, err = e.run()
	if err != nil {
		t.Fatalf("switch back failed: %v\n%s", err, out)
	}
	if !exists(entry) || !exists(icon) || !strings.Contains(out, "Installed desktop entry") {
		t.Fatalf("switching back should restore the launcher\n%s", out)
	}
	if got, _ := os.ReadFile(entry); !strings.Contains(string(got), "Exec="+filepath.Join(e.home, ".local", "bin", "rolecall")) {
		t.Fatalf("restored entry should launch the installed binary:\n%s", got)
	}
}

func TestInstallNoguiKeepsALauncherTheOwnerEdited(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	entry, _ := e.launcher()
	e.tarballWith("rolecall_linux_amd64.tar.gz", "echo desktop", desktopFiles)
	if out, err := e.run(); err != nil {
		t.Fatalf("desktop install failed: %v\n%s", err, out)
	}
	if err := os.WriteFile(entry, []byte(launcherEntry+"Categories=Mine;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.tarballWith("rolecall_nogui_linux_amd64.tar.gz", "echo nogui", nil)
	out, err := e.run("ROLECALL_VARIANT=nogui")
	if err != nil {
		t.Fatalf("nogui install failed: %v\n%s", err, out)
	}
	if !exists(entry) || !strings.Contains(out, "because it was edited") {
		t.Fatalf("an edited entry must stay, with a note\n%s", out)
	}
	if strings.Contains(out, "Installed desktop entry") || strings.Contains(out, "Removed the desktop entry") {
		t.Fatalf("summary reports work this run did not do\n%s", out)
	}
}

func TestInstallNoguiFirstInstallReportsNoDesktopEntry(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarballWith("rolecall_nogui_linux_amd64.tar.gz", "echo nogui", nil)
	out, err := e.run("ROLECALL_VARIANT=nogui")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "desktop entry") {
		t.Fatalf("nothing to say about a launcher\n%s", out)
	}
}

func TestInstallVerifiesTheSignatureWhenCosignIsPresent(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarball("rolecall_linux_amd64.tar.gz")
	e.publish("checksums.txt.sigstore.json", []byte("{}"))
	// The stub records its arguments and succeeds.
	log := filepath.Join(e.home, "cosign.args")
	e.stub("cosign", `echo "$@" > `+log+`; exit 0`)
	out, err := e.run()
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Verified the release signature") {
		t.Fatalf("output should say the signature was verified\n%s", out)
	}
	args, _ := os.ReadFile(log)
	for _, want := range []string{"verify-blob", "--bundle", "release\\.yml@refs/tags/v", "https://token.actions.githubusercontent.com"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("cosign was not called with %q: %s", want, args)
		}
	}
}

func TestInstallRefusesWhenTheSignatureDoesNotVerify(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarball("rolecall_linux_amd64.tar.gz")
	e.publish("checksums.txt.sigstore.json", []byte("{}"))
	e.stub("cosign", `echo "Error: none of the expected identities matched" >&2; exit 1`)
	out, err := e.run()
	if err == nil || !strings.Contains(out, "did not verify") {
		t.Fatalf("want a refusal, got err=%v\n%s", err, out)
	}
	if exists(filepath.Join(e.home, ".local", "share", "rolecall")) {
		t.Fatal("an unverified release was installed")
	}
}

func TestInstallSaysWhenOnlyTheChecksumWasChecked(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarball("rolecall_linux_amd64.tar.gz")

	if _, err := exec.LookPath("cosign"); err != nil {
		out, err := e.run()
		if err != nil {
			t.Fatalf("install failed: %v\n%s", err, out)
		}
		if !strings.Contains(out, "cosign is not installed") || !strings.Contains(out, "only the SHA-256 checksum") {
			t.Fatalf("output should say what was and was not checked\n%s", out)
		}
	}

	// cosign present but the release publishes no signature.
	e.stub("cosign", "exit 0")
	out, err := e.run()
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "signature was NOT verified") {
		t.Fatalf("output should say the signature was not verified\n%s", out)
	}
}

// An update replaces the program folder, so it must stop when a Workspace is inside it.
func TestInstallRefusesToDeleteAWorkspaceInTheProgramFolder(t *testing.T) {
	e := newInstallEnv(t, "Linux", "x86_64")
	e.tarball("rolecall_linux_amd64.tar.gz")
	if out, err := e.run(); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	for _, folder := range []string{"rolecall", "rolecall.previous", "rolecall.new"} {
		data := filepath.Join(e.home, ".local", "share", folder, "mine", "rolecall.sqlite")
		if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(data, []byte("records"), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := e.run()
		if err == nil || !strings.Contains(out, "inside the program folder") {
			t.Errorf("%s: want a refusal, got err=%v\n%s", folder, err, out)
		}
		if _, err := os.Stat(data); err != nil {
			t.Fatalf("%s: the update removed the Workspace: %v", folder, err)
		}
		if err := os.RemoveAll(filepath.Dir(data)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInstallMacRefusesToDeleteAWorkspaceInTheApp(t *testing.T) {
	e := newInstallEnv(t, "Darwin", "arm64")
	e.fakeMacApp()
	e.publish("rolecall_macos_universal.dmg", []byte("dmg"))
	appDir := filepath.Join(e.home, "Apps")
	if out, err := e.run("ROLECALL_APP_DIR=" + appDir); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	data := filepath.Join(appDir, "Rolecall.app", "mine", "workspace.json")
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("ROLECALL_APP_DIR=" + appDir)
	if err == nil || !strings.Contains(out, "inside the program folder") {
		t.Fatalf("want a refusal, got err=%v\n%s", err, out)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatalf("the update removed the Workspace: %v", err)
	}
}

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
			e.stub("apt-get", "exit 99")
			e.stub("sudo", `test "$1:$2" = apt-get:install &&
				test "${3##*/}" = `+name+` && test "$(cat "$3")" = "fake package" &&
				touch "$HOME/apt-called"`)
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

func TestInstallLinuxV1WithoutPackageLeavesInstallAlone(t *testing.T) {
	for _, tc := range []struct{ id, version string }{
		{"fedora", "43"},
		{"ubuntu", "22.04"},
		{"ubuntu", "24.04"}, // Supported distro, but no package in the release.
	} {
		t.Run(tc.id+tc.version, func(t *testing.T) {
			e := newInstallEnv(t, "Linux", "x86_64")
			e.linuxRelease(tc.id, tc.version)
			e.tarball("rolecall_linux_amd64.tar.gz")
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
			e.stub("apt-get", "exit 99")
			e.stub("sudo", `test "${3##*/}" = rolecall_linux_amd64.deb && touch "$HOME/apt-called"`)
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
	e.stub("apt-get", "exit 99")
	e.stub("sudo", `if [ -t 0 ]; then exit 0; fi
		read -r answer && test "$answer" = "yes" && touch "$HOME/apt-read-stdin"`)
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
	e.stub("apt-get", "exit 99")
	e.stub("sudo", `test -t 0 && touch "$HOME/apt-has-terminal"`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "script", "-qec", "cat ../install.sh | sh", "/dev/null")
	out, err := e.runCommand(cmd, "", "ROLECALL_VERSION=v1.0.0")
	if err != nil || !exists(filepath.Join(e.home, "apt-has-terminal")) {
		t.Fatalf("apt must receive the controlling terminal through a piped install: %v\n%s", err, out)
	}
}
