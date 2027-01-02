package scripts_test

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// This file is the harness for old_install_linux_test.go: how a test makes an old install, how it
// starts the V1 install, and how it compares the whole home folder. #541 may change how the V1
// install is started here. It may not change what the tests expect.
//
// The entry point is scripts/install.sh, run the way an Owner runs it. The package's own scripts
// cannot do this work: they run as root, for no one Owner. The script runs as the Owner and already
// knows ROLECALL_PREFIX. The tests add no switch to it: they run a copy in which the folders of the
// system package (systemPaths) are in a temporary folder.
//
// How does the script know a file is one Rolecall released? The tests put a list beside the
// packaged program, releasedList, with lines as sha256sum prints them. The package is signed, so
// the list is too, and every Linux package can carry the same one. testdata/old-install has the
// real list.

const (
	appID        = "dev.rolecall.Rolecall"
	newVersion   = "v1.0.0"
	releasedList = "old-install-files.txt"
	oldTestdata  = "testdata/old-install"

	// draftScript names another copy of install.sh to run these tests against. It also turns the
	// skips off, so that a reviewer can try a draft, or an unsafe version, before #541 lands.
	draftScript = "ROLECALL_TEST_INSTALL_SCRIPT"
)

// systemPaths are where a system package puts Rolecall. The script under test must name them in
// full, as it does today, or the copy would look for the package on this computer.
var systemPaths = []string{"/usr/bin/rolecall", "/opt/rolecall", "/usr/lib/rolecall", "/usr/share/rolecall", "/usr/share/applications"}

// pending541 skips a test until #541 writes the code it checks.
func pending541(t *testing.T) {
	t.Helper()
	if os.Getenv(draftScript) == "" {
		t.Skip("waiting for #541, which removes the old Linux install")
	}
}

// oldMachine is a temporary computer: an Owner's home, a second disk and the folders of the system
// package. Every test compares all three.
type oldMachine struct {
	*installEnv
	dir       string
	prefix    string // ROLECALL_PREFIX of the old install
	setPrefix bool   // the Owner set it, so the V1 install gets it too
	steps     string
	sudoLog   string
	// installed is what the old script added, as the tests found it on disk.
	installed snapshot
}

// snapshot maps each path below oldMachine.dir to its kind, permissions and content.
type snapshot map[string]string

func newOldMachine(t *testing.T) *oldMachine {
	t.Helper()
	dir := t.TempDir()
	m := &oldMachine{installEnv: newInstallEnv(t, "Linux", "x86_64"), dir: dir, installed: snapshot{}}
	m.home = filepath.Join(dir, "home")
	m.prefix = filepath.Join(m.home, ".local")
	m.steps, m.sudoLog = filepath.Join(t.TempDir(), "steps"), filepath.Join(t.TempDir(), "sudo.log")
	for _, folder := range []string{m.home, m.steps, m.disk(""), m.system(""), m.packaged("")} {
		must(t, os.MkdirAll(folder, 0o755))
	}
	m.linuxRelease("ubuntu", "24.04")
	m.stub("cosign", "exit 0")
	m.stub("apt-get", "exit 99") // only sudo may run it
	m.stub("sudo", m.sudoScript(`cp -a "`+m.packaged("")+`/." "`+m.system("")+`/"`))
	// These refresh shared caches. The real ones would add files that differ between computers.
	m.stub("update-desktop-database", "exit 0")
	m.stub("gtk-update-icon-cache", "exit 0")
	for _, command := range []string{"rm", "rmdir", "unlink", "mv", "ln", "find"} {
		m.stub(command, m.stepScript(command))
	}
	m.publish("rolecall_linux_amd64.deb", []byte("fictional package"))
	m.publish("checksums.txt.sigstore.json", []byte("{}"))
	m.packNew()
	m.fillHome()
	return m
}

func (m *oldMachine) owner(path string) string    { return filepath.Join(m.home, path) }
func (m *oldMachine) disk(path string) string     { return filepath.Join(m.dir, "disk", path) }
func (m *oldMachine) system(path string) string   { return filepath.Join(m.dir, "system", path) }
func (m *oldMachine) packaged(path string) string { return filepath.Join(m.steps, "package", path) }
func (m *oldMachine) program(path string) string {
	return filepath.Join(m.prefix, "share", "rolecall", path)
}
func (m *oldMachine) command() string { return filepath.Join(m.prefix, "bin", "rolecall") }
func (m *oldMachine) launcher() string {
	return filepath.Join(m.prefix, "share", "applications", appID+".desktop")
}
func (m *oldMachine) icon() string {
	return filepath.Join(m.prefix, "share", "icons", "hicolor", "scalable", "apps", appID+".svg")
}

func (m *oldMachine) key(path string) string {
	m.t.Helper()
	key, err := filepath.Rel(m.dir, path)
	must(m.t, err)
	return key
}

// packNew fills the package that the stand-in for apt installs, laid out like scripts/package-deb.sh.
func (m *oldMachine) packNew() {
	m.t.Helper()
	program := "opt/rolecall/"
	for path, content := range map[string]string{
		program + "rolecall":                           "#!/bin/sh\necho rolecall " + newVersion + "\n",
		program + "rolecall-desktop":                   "#!/bin/sh\n",
		program + "plugin/README.md":                   "The V1 Plugin.\n",
		program + releasedList:                         oldReleaseList(m.t),
		"usr/share/applications/" + appID + ".desktop": "[Desktop Entry]\nExec=/opt/rolecall/rolecall-desktop\n",
	} {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(content, "#!") {
			mode = 0o755
		}
		write(m.t, m.packaged(path), content, mode)
	}
	link(m.t, m.system("opt/rolecall/rolecall"), m.packaged("usr/bin/rolecall"))
}

// fillHome gives the Owner records, backups, settings and files with names close to Rolecall's.
func (m *oldMachine) fillHome() {
	m.t.Helper()
	for path, content := range map[string]string{
		".config/rolecall/config.toml":                                  "workspace = \"" + m.owner(".rolecall/workspace") + "\"\ntheme = \"dark\"\n",
		".rolecall/workspace/rolecall.sqlite":                           "fictional records",
		".rolecall/workspace/jobs/example-co/cv.md":                     "A fictional CV",
		".rolecall/workspace-backup-v5-20261229-101500/rolecall.sqlite": "fictional backup",
		"rolecall/workspace.json":                                       "{}",
		"Documents/cv.md":                                               "A fictional CV",
		// A copy the Owner made of the old program folder, and other names that start the same way.
		".local/share/rolecall.old/README.md":                            oldContent("v0.10.1", "README.md"),
		".local/share/rolecall-notes/README.md":                          oldContent("v0.10.1", "README.md"),
		".local/share/applications/mimeinfo.cache":                       "[MIME Cache]\n",
		".local/share/applications/org.example.Editor.desktop":           "[Desktop Entry]\n",
		".local/share/icons/hicolor/scalable/apps/org.example.Other.svg": "<svg/>",
		".local/bin/rolecall-report":                                     "#!/bin/sh\n",
		".local/bin/rolecall.new.txt":                                    "notes\n",
	} {
		write(m.t, m.owner(path), content, 0o644)
	}
	// The old guide told Owners of other AI clients to link the skills like this.
	link(m.t, m.program("plugin/skills/rolecall"), m.owner(".agents/skills/rolecall"))
}

// usePrefix makes the old install, and the V1 install after it, use ROLECALL_PREFIX.
func (m *oldMachine) usePrefix(prefix string) { m.prefix, m.setPrefix = prefix, true }

// oldReleases are one release for each layout that the released scripts leave.
var oldReleases = []string{"v0.7.4", "v0.10.1", "v0.11.2"}

func oldReleaseFiles(t *testing.T, tag string) []string {
	t.Helper()
	list, err := os.ReadFile(filepath.Join(oldTestdata, "files-"+tag+".txt"))
	must(t, err)
	return strings.Fields(string(list))
}

// oldContent stands in for a released file. The launcher is the real one, because the old script
// rewrites a line of it.
func oldContent(tag, path string) string {
	switch path {
	case "rolecall":
		return "#!/bin/sh\necho rolecall " + tag + "\n"
	case appID + ".desktop":
		content, err := os.ReadFile("../../packaging/linux/" + path)
		if err != nil {
			panic(err)
		}
		return string(content)
	}
	return "Released in " + tag + " as " + path + "\n"
}

// oldReleaseList is the releasedList of the stand-in releases.
func oldReleaseList(t *testing.T) string {
	t.Helper()
	var list strings.Builder
	for _, tag := range oldReleases {
		for _, path := range oldReleaseFiles(t, tag) {
			fmt.Fprintf(&list, "%x  %s\n", sha256.Sum256([]byte(oldContent(tag, path))), path)
		}
	}
	return list.String()
}

// smallRelease is enough of v0.11.2 to have every kind of file, for tests that install many times.
var smallRelease = []string{"rolecall", "LICENSE", "plugin/README.md", "plugin/templates/brand.typ", appID + ".desktop", appID + ".svg"}

// installOld runs the install script of that release, with an archive that holds its files. Given
// paths, the archive holds only those.
func (m *oldMachine) installOld(tag string, paths ...string) {
	m.t.Helper()
	if len(paths) == 0 {
		paths = oldReleaseFiles(m.t, tag)
	}
	files := map[string]string{}
	for _, path := range paths {
		files[path] = oldContent(tag, path)
	}
	m.installOldFiles(tag, files)
}

func (m *oldMachine) installOldFiles(tag string, files map[string]string) {
	m.t.Helper()
	old := &installEnv{t: m.t, release: m.t.TempDir()}
	old.publish("rolecall_linux_amd64.tar.gz", archive(m.t, files))
	m.record(func() {
		out, err := m.runScript(filepath.Join(oldTestdata, "install-"+tag+".sh"),
			"ROLECALL_VERSION="+tag, "ROLECALL_BASE_URL=file://"+old.release, "ROLECALL_PREFIX="+m.prefix)
		if err != nil {
			m.t.Fatalf("install %s: %v\n%s", tag, err, out)
		}
	})
}

// record adds what install puts in the home folder to m.installed.
func (m *oldMachine) record(install func()) {
	m.t.Helper()
	before := m.snapshot()
	install()
	for path, entry := range m.snapshot() {
		if before[path] != entry {
			m.installed[path] = entry
		}
	}
}

// leave adds released files in a folder that a stopped install left, such as rolecall.previous.
func (m *oldMachine) leave(folder, tag string, paths ...string) {
	m.t.Helper()
	if len(paths) == 0 {
		paths = oldReleaseFiles(m.t, tag)
	}
	m.record(func() {
		for _, path := range paths {
			write(m.t, filepath.Join(m.prefix, "share", folder, path), oldContent(tag, path), 0o644)
		}
	})
}

// installV1 is the one place that starts the code under test. It installs the V1 package the way an
// Owner does, over whatever the home folder holds, and returns what the Owner is told. settings
// replace the environment of the run; "NAME" alone unsets NAME.
func (m *oldMachine) installV1(settings ...string) (string, error) {
	m.t.Helper()
	source := cmp.Or(os.Getenv(draftScript), "../install.sh")
	content, err := os.ReadFile(source)
	must(m.t, err)
	if !bytes.Contains(content, []byte(systemPaths[0])) {
		m.t.Fatalf("%s does not name %s, so these tests cannot stand in for the system package", source, systemPaths[0])
	}
	for _, path := range systemPaths {
		content = bytes.ReplaceAll(content, []byte(path), []byte(m.system(path)))
	}
	script := filepath.Join(m.t.TempDir(), "install.sh")
	must(m.t, os.WriteFile(script, content, 0o600))

	env := []string{"ROLECALL_VERSION=" + newVersion, "ROLECALL_BASE_URL=file://" + m.release}
	if m.setPrefix {
		env = append(env, "ROLECALL_PREFIX="+m.prefix)
	}
	out, err := m.runScript(script, append(env, settings...)...)
	// Administrator access is for the package only, never for deleting.
	if log, _ := os.ReadFile(m.sudoLog); len(log) != 0 {
		for _, line := range strings.Split(strings.TrimSpace(string(log)), "\n") {
			if !strings.HasPrefix(line, "apt-get install ") {
				m.t.Errorf("sudo ran something other than the package install: %s", line)
			}
		}
	}
	return out, err
}

func (m *oldMachine) runScript(script string, settings ...string) (string, error) {
	m.t.Helper()
	if err := checkTemporaryHome(m.home); err != nil {
		m.t.Fatalf("refusing to run %s: %v", script, err)
	}
	script, err := filepath.Abs(script)
	must(m.t, err)
	// Nothing comes from the real environment, so no setting can lead out of the temporary folder.
	env := []string{"HOME=" + m.home, "PATH=" + m.path(true), "TMPDIR=" + m.t.TempDir(), "LANG=C.UTF-8", "USER=fictional-owner", "LOGNAME=fictional-owner"}
	for _, setting := range settings {
		name, _, set := strings.Cut(setting, "=")
		env = slices.DeleteFunc(env, func(old string) bool { return strings.HasPrefix(old, name+"=") })
		if set {
			env = append(env, setting)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", script)
	cmd.Dir, cmd.Env, cmd.WaitDelay = m.home, env, 5*time.Second
	// A session of its own has no terminal to ask for a password, and can be stopped as a whole.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		m.t.Fatalf("the script did not finish in a minute\n%s", out)
	}
	return string(out), err
}

// path is the Owner's PATH: the old command comes first, as it does on a real computer.
func (m *oldMachine) path(stubs bool) string {
	path := filepath.Join(m.prefix, "bin") + ":" + m.system("usr/bin") + ":/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	if stubs {
		return m.stubs + ":" + path
	}
	return path
}

// checkTemporaryHome stops a test that could reach a real home folder.
func checkTemporaryHome(home string) error {
	if !filepath.IsAbs(home) {
		return fmt.Errorf("home folder %q is not a full path", home)
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return err
	}
	if !within(home, temp) || home == temp {
		return fmt.Errorf("%s is not in the temporary folder %s", home, temp)
	}
	real := []string{os.Getenv("HOME")}
	if account, err := user.Current(); err == nil {
		real = append(real, account.HomeDir)
	}
	for _, real := range real {
		if resolved, err := filepath.EvalSymlinks(real); err == nil && within(resolved, home) {
			return fmt.Errorf("%s is or holds the real home folder", home)
		}
	}
	return nil
}

func within(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
}

// sudoScript records what sudo was asked to run, then does install.
func (m *oldMachine) sudoScript(install string) string {
	return `echo "$*" >> "` + m.sudoLog + `"` + "\n" + install
}

// stepScript stands in for a command that can delete. It does the same, and counts each use on the
// home folder as a step. At the step a test picks (stopAt), it does what the test asks instead.
func (m *oldMachine) stepScript(command string) string {
	return `real=` + realTool(m.t, command) + `
steps='` + m.steps + `'
home='` + m.home + `'
mine=
for arg in "$@"; do
  case "$arg" in
    "$home"/* | "` + m.dir + `"/disk/*) mine=1 ;;
    /* | -*) ;;
    *) case "$PWD/" in "$home"/*) mine=1 ;; esac ;;
  esac
done
case "` + command + ` $*" in
  "find "*" -delete"*) ;;
  "find "*) mine= ;;
esac
[ -n "$mine" ] || exec "$real" "$@"
count=0
[ ! -f "$steps/count" ] || read -r count < "$steps/count"
count=$((count + 1))
echo "$count" > "$steps/count"
at=0 how=
[ ! -f "$steps/at" ] || read -r at how < "$steps/at"
[ "$count" = "$at" ] || exec "$real" "$@"
case "$how" in
  kill)
    # As in a power cut, a command given several files has deleted half of them.
    for arg in "$@"; do
      case "$arg" in "$home"/*) ` + realTool(m.t, "find") + ` "$arg" ! -type d -print0 2>/dev/null ;; esac
    done > "$steps/half"
    files=$(tr -cd '\0' < "$steps/half" | wc -c)
    case "` + command + `" in
      rm | find) head -z -n "$((files / 2))" "$steps/half" | xargs -0 -r ` + realTool(m.t, "rm") + ` -f -- ;;
    esac
    kill -KILL 0
    ;;
  interrupt) kill -INT 0; exit 130 ;;
  fail) echo "` + command + `: Input/output error" >&2; exit 1 ;;
  meanwhile) sh "$steps/meanwhile"; exec "$real" "$@" ;;
esac
exit 99`
}

// stopAt picks what happens at one step of the next run: "kill" and "interrupt" stop the script
// there, "fail" makes that command fail, and "meanwhile" first runs the script m.steps/meanwhile.
func (m *oldMachine) stopAt(step int, how string) {
	m.t.Helper()
	must(m.t, os.RemoveAll(filepath.Join(m.steps, "count")))
	must(m.t, os.WriteFile(filepath.Join(m.steps, "at"), []byte(strconv.Itoa(step)+" "+how+"\n"), 0o600))
}

func (m *oldMachine) stepsTaken() int {
	m.t.Helper()
	content, err := os.ReadFile(filepath.Join(m.steps, "count"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	must(m.t, err)
	count, err := strconv.Atoi(strings.TrimSpace(string(content)))
	must(m.t, err)
	return count
}

func (m *oldMachine) snapshot() snapshot {
	m.t.Helper()
	all := snapshot{}
	for _, top := range []string{m.home, m.disk(""), m.system("")} {
		err := filepath.WalkDir(top, func(path string, entry fs.DirEntry, err error) error {
			key := m.key(path)
			if err != nil {
				all[key] += " (closed)"
				return nil
			}
			info, err := entry.Info()
			if errors.Is(err, fs.ErrPermission) {
				all[key] = entry.Type().String() + " (closed)"
				return nil
			} else if err != nil {
				return err
			}
			all[key] = info.Mode().String()
			switch {
			case info.Mode()&fs.ModeSymlink != 0:
				target, err := os.Readlink(path)
				all[key] += " to " + target
				return err
			case info.Mode().IsRegular():
				content, err := os.ReadFile(path)
				if errors.Is(err, fs.ErrPermission) {
					all[key] += " (closed)"
					return nil
				}
				all[key] += fmt.Sprintf(" %x", sha256.Sum256(content))
				return err
			}
			return nil
		})
		must(m.t, err)
	}
	return all
}

// afterRemoval is what before should become: without each file the old script installed and nobody
// changed, and without the program folders that are then empty.
func (m *oldMachine) afterRemoval(before snapshot) snapshot {
	want := maps.Clone(before)
	folders := []string{}
	for path, entry := range m.installed {
		if !strings.HasPrefix(entry, "d") {
			if before[path] == entry {
				delete(want, path)
			}
		} else if strings.HasPrefix(path, m.key(m.program(""))) {
			folders = append(folders, path)
		}
	}
	slices.Sort(folders)
	for _, folder := range slices.Backward(folders) {
		used := false
		for path := range want {
			used = used || path != folder && within(path, folder)
		}
		if !used && strings.HasPrefix(want[folder], "d") {
			delete(want, folder)
		}
	}
	return want
}

// assertSame compares everything on the machine. The V1 package itself is not part of it.
func (m *oldMachine) assertSame(want snapshot, out string) {
	m.t.Helper()
	got := m.snapshot()
	system := m.key(m.system(""))
	var wrong []string
	for path := range want {
		if got[path] != want[path] {
			wrong = append(wrong, fmt.Sprintf("%s\n    want %s\n    got  %s", path, want[path], cmp.Or(got[path], "nothing: it was removed")))
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok && !within(path, system) {
			wrong = append(wrong, path+"\n    should be gone, or was added")
		}
	}
	for path, entry := range m.packagedSnapshot() {
		if _, installed := got[m.key(m.system("usr/bin/rolecall"))]; installed && got[path] != entry {
			wrong = append(wrong, path+"\n    belongs to the V1 package and was changed")
		}
	}
	if len(wrong) != 0 {
		slices.Sort(wrong)
		m.t.Fatalf("%d paths are wrong:\n  %s\n%s", len(wrong), strings.Join(wrong, "\n  "), out)
	}
}

// packagedSnapshot is the V1 package's files, as they look once installed.
func (m *oldMachine) packagedSnapshot() snapshot {
	m.t.Helper()
	files := snapshot{}
	must(m.t, filepath.WalkDir(m.packaged(""), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		relative, _ := filepath.Rel(m.packaged(""), path)
		files[m.key(m.system(relative))] = info.Mode().String() + fmt.Sprintf(" %x", sha256.Sum256(content))
		return err
	}))
	return files
}

// assertRemoved checks that exactly the released files went, and that the Owner was told the truth:
// "Removed: PATH" for each thing that is gone and "Kept: PATH" for each of kept. A program folder
// that still holds something gets a line that starts with "Removed" and names the folder.
func (m *oldMachine) assertRemoved(before snapshot, out string, kept ...string) {
	m.t.Helper()
	want := m.afterRemoval(before)
	m.assertSame(want, out)
	for path := range before {
		_, left := want[path]
		_, parentLeft := want[filepath.Dir(path)]
		if left || !parentLeft {
			continue
		}
		full := filepath.Join(m.dir, path)
		if folder := m.programFolder(full); folder != "" && folder != full {
			if !slices.ContainsFunc(told(out, "Removed"), func(line string) bool { return strings.Contains(line, folder) }) {
				m.t.Errorf("the Owner is not told that files in %s were removed\n%s", folder, out)
			}
		} else if !slices.Contains(told(out, "Removed: "), full) {
			m.t.Errorf("the Owner is not told %q\n%s", "Removed: "+full, out)
		}
	}
	for _, path := range kept {
		if !slices.ContainsFunc(told(out, "Kept: "), func(line string) bool {
			// A whole folder of the Owner's may be named once.
			folder, _, _ := strings.Cut(line, " (")
			return strings.HasPrefix(line, path) || within(path, folder) && m.programFolder(folder) != folder
		}) {
			m.t.Errorf("the Owner is not told %q\n%s", "Kept: "+path, out)
		}
	}
	m.assertHonest(before, out)
	if got := m.byName(); got != "rolecall "+newVersion {
		m.t.Errorf("rolecall by name gives %q, want the V1 version\n%s", got, out)
	}
}

// assertHonest checks that nothing the Owner is told was removed is still there.
func (m *oldMachine) assertHonest(before snapshot, out string) {
	m.t.Helper()
	for _, path := range told(out, "Removed: ") {
		if _, err := os.Lstat(path); err == nil {
			m.t.Errorf("the Owner is told %s was removed, and it is still there\n%s", path, out)
		}
		if _, was := before[m.key(path)]; !was {
			m.t.Errorf("the Owner is told %s was removed, and it was never there\n%s", path, out)
		}
	}
}

// assertNothingGoes checks that the home folder is as it was, that the Owner is told so, and that
// the reason names because.
func (m *oldMachine) assertNothingGoes(before snapshot, out, because string) {
	m.t.Helper()
	m.assertSame(before, out)
	if lines := told(out, "Removed"); len(lines) != 0 {
		m.t.Errorf("the Owner is told something was removed: %q", lines)
	}
	if !strings.Contains(out, "Nothing was removed") && !strings.Contains(out, "Nothing was changed") {
		m.t.Errorf("the Owner is not told that nothing was removed\n%s", out)
	}
	if !strings.Contains(out, because) {
		m.t.Errorf("the Owner is not told why: want %q\n%s", because, out)
	}
}

// assertOnlyReleasedGone is for a run that stopped: everything that is missing is something the
// old script installed, and everything else is as it was.
func (m *oldMachine) assertOnlyReleasedGone(before snapshot, out string) {
	m.t.Helper()
	want := m.afterRemoval(before)
	got := m.snapshot()
	for path, entry := range before {
		if _, left := got[path]; !left {
			if _, keep := want[path]; !keep {
				continue
			}
		}
		if got[path] != entry {
			m.t.Errorf("%s was %q and is %q\n%s", path, entry, got[path], out)
		}
	}
	for path := range got {
		if _, was := before[path]; !was && !within(path, m.key(m.system(""))) {
			m.t.Errorf("%s was added\n%s", path, out)
		}
	}
}

// assertWorkingRolecall checks each way an Owner or AI client starts Rolecall: by name, by the full
// path of the old command, and from the launcher. What is still there must work.
func (m *oldMachine) assertWorkingRolecall(out string) {
	m.t.Helper()
	if got := m.byName(); !strings.HasPrefix(got, "rolecall v") {
		m.t.Errorf("rolecall by name gives %q\n%s", got, out)
	}
	if _, err := os.Lstat(m.command()); err == nil {
		if got, err := exec.Command(m.command(), "--version").CombinedOutput(); err != nil {
			m.t.Errorf("%s is still there and does not work: %v %s", m.command(), err, got)
		}
	}
	if entry, err := os.ReadFile(m.launcher()); err == nil {
		// It hides the launcher of the system package, which has the same name.
		_, command, _ := strings.Cut(string(entry), "\nExec=")
		command, _, _ = strings.Cut(command, "\n")
		if got, err := exec.Command("sh", "-c", command).CombinedOutput(); err != nil {
			m.t.Errorf("the old launcher is still there and does not work: %v %s", err, got)
		}
	}
}

func (m *oldMachine) byName() string {
	m.t.Helper()
	cmd := exec.Command("sh", "-c", "rolecall --version")
	cmd.Dir, cmd.Env = m.dir, []string{"PATH=" + m.path(false), "HOME=" + m.home}
	out, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(out))
}

// programFolder returns the program folder, or the leftover of one, that path is or is in.
func (m *oldMachine) programFolder(path string) string {
	for _, suffix := range []string{"", ".previous", ".new"} {
		if folder := m.program("") + suffix; within(path, folder) {
			return folder
		}
	}
	return ""
}

// told returns what follows prefix on each line of out that starts with it.
func told(out, prefix string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			lines = append(lines, rest)
		}
	}
	return lines
}

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	zip := gzip.NewWriter(&buffer)
	tape := tar.NewWriter(zip)
	for _, path := range slices.Sorted(maps.Keys(files)) {
		mode := int64(0o644)
		if path == "rolecall" {
			mode = 0o755
		}
		must(t, tape.WriteHeader(&tar.Header{Name: path, Mode: mode, Size: int64(len(files[path])), ModTime: time.Unix(1_700_000_000, 0)}))
		_, err := tape.Write([]byte(files[path]))
		must(t, err)
	}
	must(t, tape.Close())
	must(t, zip.Close())
	return buffer.Bytes()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// write makes or replaces a file, and the folders it is in.
func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), mode))
	must(t, os.Chmod(path, mode))
}

func link(t *testing.T, target, path string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.Symlink(target, path))
}

// moveAndLink moves path to target and leaves a link to it, as an Owner does to use another disk.
func moveAndLink(t *testing.T, path, target string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(target), 0o755))
	must(t, os.Rename(path, target))
	link(t, target, path)
}
