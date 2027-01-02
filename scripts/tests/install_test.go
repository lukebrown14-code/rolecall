package scripts_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
	script  string
}

func newInstallEnv(t *testing.T, uname, machine string) *installEnv {
	testenv.SkipOnWindows(t, "install.sh installs on Linux and macOS; the Windows installer is #512")
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is required")
	}
	e := &installEnv{t: t, home: t.TempDir(), release: t.TempDir(), stubs: t.TempDir(), script: "../install.sh"}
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
	cmd := exec.Command("sh", e.script)
	if input != "" && runtime.GOOS == "linux" {
		cmd = exec.Command("setsid", "--wait", "sh", e.script)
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
	for _, want := range []string{"verify-blob", "--bundle", "release.yml@refs/tags/v0.99.9", "https://token.actions.githubusercontent.com"} {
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

// ghRelease is one release as GitHub's API lists it. The fields are in GitHub's order.
type ghRelease struct {
	URL        string    `json:"url"`
	Author     ghUser    `json:"author"`
	Tag        string    `json:"tag_name"`
	Name       string    `json:"name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
	Body       string    `json:"body"`
}

type ghAsset struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	State    string `json:"state"`
	Uploader ghUser `json:"uploader"`
}

type ghUser struct {
	Name string `json:"name"`
}

const (
	macApp      = "rolecall_macos_universal.dmg"
	macHeadless = "rolecall_nogui_darwin_arm64.tar.gz"
	linuxApp    = "rolecall_linux_amd64.tar.gz"
)

// release describes a finished release. Every place a name can appear other than the release's
// own files names the Mac downloads too, so a search of the whole text finds the wrong release.
func release(tag string, files ...string) ghRelease {
	r := ghRelease{
		URL: "https://api.github.com/releases/1", Tag: tag, Name: macApp, Author: ghUser{Name: macHeadless},
		Assets: []ghAsset{},
		Body: "## \"Notes\" }]} [{\r\n\"tag_name\": \"v99.0.0\", \"assets\": [{\"name\": \"" + macApp + "\"}, {\"name\": \"" +
			macHeadless + "\"}] caf\u00e9 C:\\",
	}
	for _, file := range files {
		r.Assets = append(r.Assets,
			ghAsset{Name: file, Label: macApp, State: "uploaded", Uploader: ghUser{Name: macHeadless}},
			ghAsset{Name: file + ".sbom.json", State: "uploaded"})
	}
	return r
}

// github is a stand-in for GitHub: curl serves the files under root and logs each address.
type github struct {
	*installEnv
	root string
}

func newGitHub(t *testing.T, uname, machine string) *github {
	t.Helper()
	g := &github{installEnv: newInstallEnv(t, uname, machine), root: t.TempDir()}
	g.stub("curl", `out=$3
echo "$4" >> "`+g.root+`/log"
case "$4" in
  https://api.github.com/repos/lukebrown14-code/rolecall/releases/tags/*) file=tags/${4##*/} ;;
  https://api.github.com/repos/lukebrown14-code/rolecall/releases*) file=${4##*/} ;;
  https://github.com/lukebrown14-code/rolecall/releases/download/*) file=${4##*/download/} ;;
  *) echo "unexpected address $4" >&2; exit 3 ;;
esac
[ -f "`+g.root+`/$file" ] || { echo "curl: (22) The requested URL returned error: 404" >&2; exit 22; }
exec cp "`+g.root+`/$file" "$out"`)
	return g
}

func (g *github) write(name string, content []byte) {
	g.t.Helper()
	path := filepath.Join(g.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		g.t.Fatal(err)
	}
}

// list publishes page n of the release list, indented as GitHub sends it.
func (g *github) list(page int, releases ...ghRelease) {
	g.t.Helper()
	content, err := json.MarshalIndent(releases, "", "  ")
	if err != nil {
		g.t.Fatal(err)
	}
	g.write(fmt.Sprintf("releases?per_page=100&page=%d", page), content)
}

// describe publishes GitHub's answer about one release.
func (g *github) describe(r ghRelease) {
	g.t.Helper()
	content, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		g.t.Fatal(err)
	}
	g.write("tags/"+r.Tag, content)
}

// upload puts one download and its checksums on the release tag. An archive's rolecall prints
// the tag.
func (g *github) upload(tag, name string) {
	g.t.Helper()
	g.release = g.t.TempDir()
	if name == macApp {
		g.publish(name, []byte("disk image "+tag))
	} else {
		g.tarballWith(name, "echo "+tag, nil)
	}
	for _, file := range []string{name, "checksums.txt"} {
		content, err := os.ReadFile(filepath.Join(g.release, file))
		if err != nil {
			g.t.Fatal(err)
		}
		g.write(tag+"/"+file, content)
	}
}

// install runs the script against the stand-in with no version asked for.
func (g *github) install(extra ...string) (string, error) {
	g.t.Helper()
	return g.run(append([]string{"ROLECALL_VERSION=", "ROLECALL_BASE_URL=", "ROLECALL_APP_DIR=" + g.appDir()}, extra...)...)
}

func (g *github) appDir() string { return filepath.Join(g.home, "Apps") }

func (g *github) requests() string {
	log, _ := os.ReadFile(filepath.Join(g.root, "log"))
	return string(log)
}

func TestInstallMacTakesTheNewestReleaseWithAMacDownload(t *testing.T) {
	prerelease := release("v0.13.0", macApp, macHeadless)
	prerelease.Prerelease = true
	draft := release("v0.14.0", macApp, macHeadless)
	draft.Draft = true
	unfinished := release("v0.16.0", macApp, macHeadless)
	for i := range unfinished.Assets {
		unfinished.Assets[i].State = "starter"
	}
	releases := []ghRelease{
		unfinished,
		// Not versions, unless the quote or the backslash is lost.
		release(`v0.17.0"`, macApp, macHeadless),
		release(`v0.18.0\`, macApp, macHeadless),
		// Published last, but not the highest version.
		release("v0.9.1", macApp, macHeadless, linuxApp),
		release("v1.0.0", linuxApp),
		draft,
		prerelease,
		release("v0.15.0-rc.1", macApp, macHeadless),
		release("nightly", macApp, macHeadless),
		release("v0.9.0", macApp, macHeadless, linuxApp),
		release("v0.12.1", macHeadless, linuxApp),
		release("v0.12.0", macApp, "rolecall_nogui_darwin_amd64.tar.gz", linuxApp),
		release("v0.1.1"),
	}
	indented, err := json.MarshalIndent(releases, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	compact, err := json.Marshal(releases)
	if err != nil {
		t.Fatal(err)
	}
	for layout, list := range map[string][]byte{"indented": indented, "compact": compact} {
		t.Run(layout, func(t *testing.T) {
			g := newGitHub(t, "Darwin", "arm64")
			g.fakeMacApp()
			g.write("releases?per_page=100&page=1", list)
			g.upload("v0.12.0", macApp)
			g.upload("v0.12.1", macHeadless)

			if out, err := g.install(); err != nil || !strings.Contains(out, macApp+" (v0.12.0)") {
				t.Fatalf("want the app from v0.12.0, got err=%v\n%s", err, out)
			}
			if !exists(filepath.Join(g.appDir(), "Rolecall.app")) {
				t.Fatal("the app was not installed")
			}
			if out, err := g.install("ROLECALL_VARIANT=nogui"); err != nil {
				t.Fatalf("headless install failed: %v\n%s", err, out)
			}
			if got, err := g.runInstalled(); err != nil || got != "v0.12.1" {
				t.Fatalf("headless rolecall = %q, %v; want v0.12.1", got, err)
			}
		})
	}
}

func TestInstallMacReadsEveryPageOfReleases(t *testing.T) {
	g := newGitHub(t, "Darwin", "arm64")
	var first []ghRelease
	for i := range 99 {
		first = append(first, release(fmt.Sprintf("v1.0.%d", i), linuxApp))
	}
	g.list(1, append(first, release("v0.9.0", macHeadless))...)
	g.list(2, release("v0.12.0", macHeadless))
	g.upload("v0.12.0", macHeadless)
	if out, err := g.install("ROLECALL_VARIANT=nogui"); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if got, err := g.runInstalled(); err != nil || got != "v0.12.0" {
		t.Fatalf("rolecall = %q, %v; want v0.12.0", got, err)
	}
	if strings.Contains(g.requests(), "page=3") {
		t.Fatalf("asked for a page after the last one:\n%s", g.requests())
	}
}

// Every way of finding no Mac download stops with a plain message and keeps the old install.
func TestInstallMacKeepsTheOldInstallWhenThereIsNoMacDownload(t *testing.T) {
	full := make([]ghRelease, 100)
	for i := range full {
		full[i] = release(fmt.Sprintf("v0.11.%d", i), macHeadless)
	}
	for name, c := range map[string]struct {
		prepare func(g *github)
		version string
		want    string
	}{
		"no release has one": {
			prepare: func(g *github) { g.list(1, release("v1.0.0", linuxApp)) },
			want:    "no finished release has a Mac download",
		},
		"GitHub does not answer": {
			prepare: func(*github) {},
			want:    "could not read the list of releases",
		},
		"GitHub stops answering part way": {
			prepare: func(g *github) { g.list(1, full...) },
			want:    "could not read the list of releases",
		},
		"the answer is not a list": {
			prepare: func(g *github) { g.write("releases?per_page=100&page=1", []byte("<html>Sign in</html>\n")) },
			want:    "could not read the list of releases",
		},
		"the answer is cut short": {
			prepare: func(g *github) {
				g.write("releases?per_page=100&page=1", []byte(`[{"tag_name":"v0.11.2","draft":false,"prerelease":false,"assets":[{"name":"`+macHeadless+`"}]},`))
			},
			want: "could not read the list of releases",
		},
		"the version asked for has none": {
			prepare: func(g *github) {
				g.upload("v1.0.0", linuxApp)
				g.describe(release("v1.0.0", linuxApp))
			},
			version: "v1.0.0",
			want:    "v1.0.0 has no Mac download",
		},
		"the version asked for has no files at all": {
			prepare: func(g *github) { g.describe(release("v0.1.1")) },
			version: "v0.1.1",
			want:    "v0.1.1 has no Mac download",
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t, "Darwin", "arm64")
			g.list(1, release("v0.11.1", macHeadless))
			g.upload("v0.11.1", macHeadless)
			if out, err := g.install("ROLECALL_VARIANT=nogui"); err != nil {
				t.Fatalf("first install failed: %v\n%s", err, out)
			}
			if err := os.Remove(filepath.Join(g.root, "releases?per_page=100&page=1")); err != nil {
				t.Fatal(err)
			}
			c.prepare(g)
			out, err := g.install("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+c.version)
			if err == nil || !strings.Contains(out, c.want) || !strings.Contains(out, "othing was changed") {
				t.Fatalf("want %q, got err=%v\n%s", c.want, err, out)
			}
			if got, err := g.runInstalled(); err != nil || got != "v0.11.1" {
				t.Fatalf("old install = %q, %v; want v0.11.1", got, err)
			}
			g.assertNoStagingLeftovers()
		})
	}
}

// A failed download is not proof that the version has no Mac download.
func TestInstallMacDoesNotGuessWhyADownloadFailed(t *testing.T) {
	candidate := release("v0.12.0-rc.1", macHeadless)
	candidate.Prerelease = true
	for name, c := range map[string]struct {
		prepare func(g *github)
		version string
	}{
		"GitHub does not answer":            {func(*github) {}, "v0.12.0"},
		"the answer is not about a release": {func(g *github) { g.write("tags/v0.12.0", []byte(`{"message":"Sign in"}`)) }, "v0.12.0"},
		"the answer is another release": {func(g *github) {
			other, _ := json.Marshal(release("v0.11.0", linuxApp))
			g.write("tags/v0.12.0", other)
		}, "v0.12.0"},
		"the answer lists no files": {func(g *github) {
			g.write("tags/v0.12.0", []byte(`{"tag_name":"v0.12.0","draft":false,"prerelease":false}`))
		}, "v0.12.0"},
		"the release has the file":     {func(g *github) { g.describe(release("v0.12.0", macHeadless)) }, "v0.12.0"},
		"the pre-release has the file": {func(g *github) { g.describe(candidate) }, "v0.12.0-rc.1"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t, "Darwin", "arm64")
			c.prepare(g)
			out, err := g.install("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+c.version)
			if err == nil || !strings.Contains(out, "could not download") || strings.Contains(out, "no Mac download") {
				t.Fatalf("want a download failure and no guess, got err=%v\n%s", err, out)
			}
			if exists(filepath.Join(g.home, ".local", "share", "rolecall")) {
				t.Fatal("something was installed")
			}
		})
	}
}

func TestInstallMacInstallsTheVersionAskedFor(t *testing.T) {
	g := newGitHub(t, "Darwin", "arm64")
	g.fakeMacApp()
	g.upload("v0.11.1", macApp)
	if out, err := g.install("ROLECALL_VERSION=v0.11.1"); err != nil || !exists(filepath.Join(g.appDir(), "Rolecall.app")) {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if strings.Contains(g.requests(), "api.github.com") {
		t.Fatalf("a named version needs no list of releases:\n%s", g.requests())
	}
}

func TestInstallMacChecksTheReleaseItPicked(t *testing.T) {
	for name, c := range map[string]struct {
		tamper func(g *github)
		want   string
	}{
		"checksum": {
			tamper: func(g *github) { g.write("v0.12.0/"+macApp, []byte("tampered")) },
			want:   "checksum mismatch",
		},
		"signature": {
			tamper: func(g *github) {
				g.write("v0.12.0/checksums.txt.sigstore.json", []byte("{}"))
				g.stub("cosign", "exit 1")
			},
			want: "did not verify",
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGitHub(t, "Darwin", "arm64")
			g.fakeMacApp()
			g.list(1, release("v1.0.0", linuxApp), release("v0.12.0", macApp))
			g.upload("v0.12.0", macApp)
			c.tamper(g)
			out, err := g.install()
			if err == nil || !strings.Contains(out, c.want) {
				t.Fatalf("want %q, got err=%v\n%s", c.want, err, out)
			}
			if exists(filepath.Join(g.appDir(), "Rolecall.app")) {
				t.Fatal("an unchecked app was installed")
			}
		})
	}
}

// Linux keeps taking the release GitHub calls latest, whatever else is published.
func TestInstallLinuxTakesGitHubsLatestRelease(t *testing.T) {
	g := newGitHub(t, "Linux", "x86_64")
	// From v1.0.0 only the build without a window is a tarball.
	linuxHeadless := "rolecall_nogui_linux_amd64.tar.gz"
	latest, err := json.MarshalIndent(release("v1.0.0", linuxHeadless), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	g.write("latest", latest)
	g.list(1, release("v2.0.0", linuxHeadless), release("v1.0.0", linuxHeadless))
	g.upload("v1.0.0", linuxHeadless)
	if out, err := g.install("ROLECALL_VARIANT=nogui"); err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	if got, err := g.runInstalled(); err != nil || got != "v1.0.0" {
		t.Fatalf("rolecall = %q, %v; want v1.0.0", got, err)
	}
	if strings.Contains(g.requests(), "per_page") {
		t.Fatalf("Linux read the list of releases:\n%s", g.requests())
	}
}
