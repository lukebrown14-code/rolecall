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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/oldinstall"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// This file is the harness for old_install_linux_test.go: how a test makes an old install, how it
// starts the V1 install, and how it compares the whole home folder. It may change how the V1
// install is started here. It may not change what the tests expect.
//
// The entry point is scripts/install.sh, run the way an Owner runs it. The package's own scripts
// cannot do this work: they run as root, for no one Owner. The script runs as the Owner and already
// knows ROLECALL_PREFIX. The tests add no switch to it: they run a copy in which the folders of the
// system package (systemPaths) are in a temporary folder.
//
// How does the script know a file is one Rolecall released? The tests put a list beside the
// packaged program, releasedList. Each line is as sha256sum prints it, for TAG/PATH, so a hash
// belongs to one release. The package is signed, so the list is too, and every Linux package can
// carry the same one. testdata/old-install has the real list.
//
// What the harness keeps away from this computer:
//   - Every program it starts has a temporary HOME, an environment of its own and a PATH that holds
//     only the stand-ins and the tools named below. It runs no program outside the temporary folder.
//   - Commands that would bring the usual environment or PATH back are not on it. In their place are
//     stand-ins that run nothing and fail the test (resets).
//   - A script whose text names any other system path, such as /usr/bin/sudo, or sets a PATH of its
//     own, is not run (systemPathsLeft).
//
// The limit: this is not a sandbox. The text check cannot see a path or a PATH that the script puts
// together while it runs, such as "$empty/usr/bin/sudo" or an eval. Read a draft before running it
// here, and run one you do not trust in a container.
//
// The steps are each use of rm, mv and the like by the script (stepScript), and each deletion by the
// removal code (internal/oldinstall). Both count in one log and stop in the same ways. The packaged
// program is a stand-in (standInProgram): it answers --version itself, and hands `old-install` to a
// copy of this test program, which runs the real code with a hook at each deletion (standInDelete).
// TestOldInstallEveryDeletionIsAStep checks that nothing goes without passing the hook, and
// TestOldInstallWithTheRealProgram runs the built rolecall itself.
//
// TestOldInstallArch runs the cases again on a computer that installs the Arch package.

const (
	appID        = "dev.rolecall.Rolecall"
	newVersion   = "v1.0.0"
	releasedList = "old-install-files.txt"
	oldTestdata  = "testdata/old-install"

	// draftScript names another copy of install.sh to run these tests against, so that a reviewer
	// can try a draft, or an unsafe version.
	draftScript = "ROLECALL_TEST_INSTALL_SCRIPT"
)

// systemPaths are where a system package puts Rolecall. The script under test must name them in
// full, as it does today, or the copy would look for the package on this computer.
var systemPaths = []string{"/usr/bin/rolecall", "/opt/rolecall", "/usr/lib/rolecall", "/usr/share/rolecall", "/usr/share/applications"}

// tools are the commands of this computer that a script under test may use. None can become root,
// install a package, reach the network or start a program with another PATH. curl has a stand-in that
// only gets file:// addresses.
var tools = []string{
	"awk", "basename", "cat", "chmod", "cmp", "comm", "cp", "cut", "date", "diff", "dirname",
	"expr", "false", "find", "grep", "gzip", "head", "id", "ls", "ln", "mkdir", "mktemp", "mv", "od",
	"printf", "readlink", "realpath", "rm", "rmdir", "sed", "sh", "sha256sum", "sleep", "sort", "stat",
	"tail", "tar", "tee", "test", "touch", "tr", "true", "uname", "uniq", "unlink", "wc", "xargs",
}

// resets are commands that can start a program with the usual environment or PATH, or as someone else.
var resets = []string{"env", "getconf", "bash", "busybox", "su", "doas", "pkexec"}

// oldMachine is a temporary computer: an Owner's home, a second disk and the folders of the system
// package. Every test compares all three.
type oldMachine struct {
	*installEnv
	dir       string
	prefix    string // ROLECALL_PREFIX of the old install
	setPrefix bool   // the Owner set it, so the V1 install gets it too
	steps     string
	sudoLog   string
	unpacked  string // exists once the stand-in for apt has put the package in place
	tools     string
	escaped   string // names what the script used of resets
	// pluginInUse is set by a test in which something of the Owner's leads into the old Plugin. The
	// plugin folder then stays whole.
	pluginInUse bool
	// installed is what the old script added, as the tests found it on disk.
	installed snapshot
	// arch is set for a computer that installs the Arch package, which keeps the program in
	// /usr/lib/rolecall. The tests write the paths of the .deb, and system and packaged map them.
	arch bool
}

// archTests is the test under which each machine is an Arch one.
const archTests = "TestOldInstallArch"

// snapshot maps each path below oldMachine.dir to its kind, permissions and content.
type snapshot map[string]string

func newOldMachine(t *testing.T) *oldMachine {
	t.Helper()
	dir := t.TempDir()
	m := &oldMachine{installEnv: newInstallEnv(t, "Linux", "x86_64"), dir: dir, installed: snapshot{}}
	m.arch = strings.HasPrefix(t.Name(), archTests+"/")
	m.home = filepath.Join(dir, "home")
	m.prefix = filepath.Join(m.home, ".local")
	m.steps = filepath.Join(t.TempDir(), "steps")
	m.sudoLog, m.unpacked = filepath.Join(m.steps, "sudo.log"), filepath.Join(m.steps, "unpacked")
	m.tools, m.escaped = t.TempDir(), filepath.Join(m.steps, "escaped")
	for _, tool := range tools {
		link(t, realTool(t, tool), filepath.Join(m.tools, tool))
	}
	for _, folder := range []string{m.home, m.steps, m.disk(""), m.system(""), m.packaged("")} {
		must(t, os.MkdirAll(folder, 0o755))
	}
	if m.arch {
		m.linuxRelease("arch", "rolling")
		// Like dpkg-query below. Only sudo may install.
		m.stub("pacman", `case "$1" in
  -Q) [ -f "`+m.unpacked+`" ] || exit 1; echo "rolecall `+strings.TrimPrefix(newVersion, "v")+`-1" ;;
  -Qkk) echo "rolecall: 3 total files, 0 altered files" ;;
  -Qp) echo "rolecall `+strings.TrimPrefix(newVersion, "v")+`-1" ;;
  -Dk) ;;
  *) exit 99 ;;
esac`)
		m.publish("rolecall_linux_amd64.pkg.tar.zst", []byte("fictional package"))
	} else {
		m.linuxRelease("ubuntu", "24.04")
		m.publish("rolecall_linux_amd64.deb", []byte("fictional package"))
	}
	m.stub("curl", "exec "+realTool(t, "curl")+" --proto '=file' \"$@\"")
	for _, command := range resets {
		m.stub(command, `echo "`+command+` $*" >> "`+m.escaped+`"; exit 99`)
	}
	m.stub("cosign", "exit 0")
	m.stub("apt-get", "exit 99") // only sudo may run it
	// The script asks these what apt did. They know no more than whether it unpacked the package.
	m.stub("dpkg-query", `[ -f "`+m.unpacked+`" ] || exit 1
case "$1" in
  --control-show) echo "0  opt/rolecall/resources/app/main.js" ;;
  *) echo "installed `+strings.TrimPrefix(newVersion, "v")+`" ;;
esac`)
	m.stub("dpkg-deb", "echo rolecall "+strings.TrimPrefix(newVersion, "v"))
	m.stub("dpkg", "exit 0")
	m.stub("sudo", m.sudoScript(m.unpack()))
	// These refresh shared caches. The real ones would add files that differ between computers.
	m.stub("update-desktop-database", "exit 0")
	m.stub("gtk-update-icon-cache", "exit 0")
	for _, command := range []string{"rm", "rmdir", "unlink", "mv", "ln", "find"} {
		m.stub(command, m.stepScript(command))
	}
	m.publish("checksums.txt.sigstore.json", []byte("{}"))
	m.packNew()
	m.fillHome()
	return m
}

func (m *oldMachine) owner(path string) string { return filepath.Join(m.home, path) }
func (m *oldMachine) disk(path string) string  { return filepath.Join(m.dir, "disk", path) }
func (m *oldMachine) system(path string) string {
	return filepath.Join(m.dir, "system", m.layout(path))
}

func (m *oldMachine) packaged(path string) string {
	return filepath.Join(m.steps, "package", m.layout(path))
}

// layout is where this computer's package has what the .deb has at path.
func (m *oldMachine) layout(path string) string {
	if rest, ok := strings.CutPrefix(path, "opt/rolecall"); ok && m.arch && (rest == "" || rest[0] == '/') {
		return "usr/lib/rolecall" + rest
	}
	return path
}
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
		program + "rolecall":                           m.standInProgram(newVersion),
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
	target := m.system("opt/rolecall/rolecall")
	if m.arch {
		target = "../lib/rolecall/rolecall"
	}
	link(m.t, target, m.packaged("usr/bin/rolecall"))
}

// standInProgram is a packaged or unpacked rolecall of version, for this machine.
func (m *oldMachine) standInProgram(version string) string {
	self, err := os.Executable()
	must(m.t, err)
	return "#!/bin/sh\n" +
		`[ "${1:-}" != --version ] || { echo rolecall ` + version + "; exit 0; }\n" +
		standInAs + `="$(readlink -f "$0")" ` + standInSteps + "='" + m.steps + "' " + standInTools + "='" + m.tools +
		"' " + standInSystem + "='" + m.system("") + "' exec '" + self + `' "$@"` + "\n"
}

const (
	standInAs    = "ROLECALL_TEST_PROGRAM" // the path of the program that stands in
	standInSteps = "ROLECALL_TEST_STEPS"
	standInTools = "ROLECALL_TEST_TOOLS"
	// standInSystem is the folder that stands in for the root of the system.
	standInSystem = "ROLECALL_TEST_SYSTEM"
)

// TestMain lets a copy of this test program run the removal code, as the packaged rolecall does.
func TestMain(m *testing.M) {
	if os.Getenv(standInAs) != "" {
		os.Exit(standIn())
	}
	testenv.Main(m)
}

// standIn is cmd/rolecall's old-install, with the deletions counted.
func standIn() int {
	if len(os.Args) < 2 || os.Args[1] != "old-install" {
		fmt.Fprintln(os.Stderr, "the stand-in only has old-install")
		return 2
	}
	env := oldinstall.Env{
		Executable: os.Getenv(standInAs), Getenv: os.Getenv, UID: os.Geteuid(), Out: os.Stdout, Err: os.Stderr,
		Root: os.Getenv(standInSystem), MountInfo: "/proc/self/mountinfo", Delete: standInDelete,
	}
	// A test that cannot mount, or be root, says so in a file beside the steps.
	steps := os.Getenv(standInSteps)
	if _, err := os.Lstat(filepath.Join(steps, "mountinfo")); err == nil {
		env.MountInfo = filepath.Join(steps, "mountinfo")
	}
	if content, err := os.ReadFile(filepath.Join(steps, "uid")); err == nil {
		env.UID, _ = strconv.Atoi(strings.TrimSpace(string(content)))
	}
	// Nor can it give a file away: "owner" is who the files of the test are said to belong to,
	// all but the one path that "others" names. What is in the folder that "builder" names is
	// said to belong to the account that built the release, as after root unpacked an archive.
	if content, err := os.ReadFile(filepath.Join(steps, "owner")); err == nil {
		owner, _ := strconv.Atoi(strings.TrimSpace(string(content)))
		others, _ := os.ReadFile(filepath.Join(steps, "others"))
		builder, _ := os.ReadFile(filepath.Join(steps, "builder"))
		env.Owner = func(path string, uid int) int {
			if uid != os.Getuid() || path == string(others) {
				return uid
			}
			if len(builder) != 0 && strings.HasPrefix(path, string(builder)+"/") {
				return uid + 1
			}
			return owner
		}
	}
	return oldinstall.Command(os.Args[2:], env)
}

// standInDelete is stepScript for a deletion by the removal code.
func standInDelete(path string, remove func() error) error {
	steps := os.Getenv(standInSteps)
	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(steps, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			panic(err)
		}
		return strings.TrimSpace(string(content))
	}
	count, _ := strconv.Atoi(read("count"))
	count++
	log, err := os.OpenFile(filepath.Join(steps, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintf(log, "%s\t\n", path)
	if err := errors.Join(writeErr, log.Close(), os.WriteFile(filepath.Join(steps, "count"), []byte(strconv.Itoa(count)+"\n"), 0o600)); err != nil {
		return err
	}
	at, how, _ := strings.Cut(read("at"), " ")
	if at != strconv.Itoa(count) {
		return remove()
	}
	meanwhile := func() {
		tools := os.Getenv(standInTools)
		cmd := exec.Command(filepath.Join(tools, "sh"), "-e", filepath.Join(steps, "meanwhile"))
		cmd.Env = append(os.Environ(), "PATH="+tools)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			panic(err)
		}
	}
	switch how {
	case "kill", "interrupt":
		signal := syscall.SIGKILL
		if how == "interrupt" {
			signal = syscall.SIGINT
		}
		// The whole process group, as a power cut or Ctrl+C takes it. This process ends while
		// it waits, before anything is deleted.
		_ = syscall.Kill(0, signal)
		time.Sleep(time.Minute)
		os.Exit(130)
	case "fail":
		return errors.New("input/output error")
	case "before":
		meanwhile()
		return remove()
	case "after":
		if err := remove(); err != nil {
			return err
		}
		meanwhile()
		return nil
	}
	return fmt.Errorf("unknown step %q", how)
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
		// The clients that docs/harnesses.md names, connected as it says. None of this uses the old Plugin.
		".claude.json":                                    mcpEntry,
		".gemini/settings.json":                           mcpEntry,
		".config/opencode/opencode.json":                  `{"mcp": {"servers": {"rolecall": {"type": "local", "command": ["rolecall", "mcp"]}}}}` + "\n",
		".codex/config.toml":                              "[mcp_servers.rolecall]\ncommand = \"rolecall\"\nargs = [\"mcp\"]\n",
		"clones/rolecall/plugin/skills/rolecall/SKILL.md": "The Owner's clone.\n",
		".claude/skills/letters/SKILL.md":                 "The Owner's skill.\n",
	} {
		write(m.t, m.owner(path), content, 0o644)
	}
	link(m.t, m.owner("clones/rolecall/plugin/skills/rolecall"), m.owner(".agents/skills/rolecall"))
}

const mcpEntry = `{"mcpServers": {"rolecall": {"command": "rolecall", "args": ["mcp", "--dir", "~/.rolecall/workspace"]}}}` + "\n"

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
			fmt.Fprintf(&list, "%x  %s/%s\n", sha256.Sum256([]byte(oldContent(tag, path))), tag, path)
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
		out, err := m.runScript(filepath.Join(oldTestdata, "install-"+tag+".sh"), nil,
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
			mode := os.FileMode(0o644)
			if path == "rolecall" {
				mode = 0o755
			}
			write(m.t, filepath.Join(m.prefix, "share", folder, path), oldContent(tag, path), mode)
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
	if left := systemPathsLeft(string(content), m.dir); len(left) != 0 {
		m.t.Fatalf("refusing to run %s: these get past the stand-ins: %q", source, left)
	}
	script := filepath.Join(m.t.TempDir(), "install.sh")
	must(m.t, os.WriteFile(script, content, 0o600))

	env := []string{"ROLECALL_VERSION=" + newVersion, "ROLECALL_BASE_URL=file://" + m.release}
	if m.setPrefix {
		env = append(env, "ROLECALL_PREFIX="+m.prefix)
	}
	out, err := m.runScript(script, nil, append(env, settings...)...)
	if log, _ := os.ReadFile(m.escaped); len(log) != 0 {
		m.t.Errorf("the script tried to leave the stand-ins: %s\n%s", log, out)
	}
	// Administrator access is for the package only, never for deleting.
	if log, _ := os.ReadFile(m.sudoLog); len(log) != 0 {
		for _, line := range strings.Split(strings.TrimSpace(string(log)), "\n") {
			install := "apt-get install "
			if m.arch {
				install = "pacman -U --needed "
			}
			if !strings.HasPrefix(line, install) {
				m.t.Errorf("sudo ran something other than the package install: %s", line)
			}
		}
	}
	return out, err
}

func (m *oldMachine) runScript(script string, args []string, settings ...string) (string, error) {
	m.t.Helper()
	if err := checkTemporaryHome(m.home); err != nil {
		m.t.Fatalf("refusing to run %s: %v", script, err)
	}
	script, err := filepath.Abs(script)
	must(m.t, err)
	env := m.env(m.stubs)
	for _, setting := range settings {
		name, _, set := strings.Cut(setting, "=")
		env = slices.DeleteFunc(env, func(old string) bool { return strings.HasPrefix(old, name+"=") })
		if set {
			env = append(env, setting)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(m.tools, "sh"), append([]string{script}, args...)...)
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

// env is the whole environment of every program a test starts. Nothing in it comes from this
// computer. stubs is a folder to put first on the PATH, if any.
func (m *oldMachine) env(stubs string) []string {
	// The old command comes before the system package, as it does on a real computer.
	path := filepath.Join(m.prefix, "bin") + ":" + m.system("usr/bin") + ":" + m.tools
	if stubs != "" {
		path = stubs + ":" + path
	}
	return []string{
		"HOME=" + m.home, "PATH=" + path, "TMPDIR=" + m.t.TempDir(), "LANG=C.UTF-8",
		"USER=fictional-owner", "LOGNAME=fictional-owner",
	}
}

var errOutside = errors.New("not run: it is outside the temporary folder")

// runInside runs a program only if it is, once links are followed, in the temporary folder.
func (m *oldMachine) runInside(program string, args ...string) (string, error) {
	m.t.Helper()
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return "", err
	}
	top, err := filepath.EvalSymlinks(m.dir)
	must(m.t, err)
	if !within(resolved, top) {
		return "", fmt.Errorf("%s leads to %s: %w", program, resolved, errOutside)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, resolved, args...)
	cmd.Dir, cmd.Env = m.dir, m.env("")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

var (
	systemPath = regexp.MustCompile(`/+(?:bin|boot|etc|home|lib|lib32|lib64|media|mnt|nix|opt|root|run|sbin|snap|srv|usr|var)\b[^\s"';|&<>()]*`)
	// Each of these would find the real commands again.
	pathReset = regexp.MustCompile(strings.Join([]string{
		`\bcommand\s+(?:-\w+\s+)*-\w*p`,
		`\bPATH=`, `\$\{PATH:?=`, `(?:^|[;|&({!]|\b(?:do|then|else|if|while|until))\s*(?:unset|read|local|typeset)\b[^;|&]*\bPATH\b`,
		`\b(?:env|getconf|busybox)\b`, `\b(?:sh|bash)\s+-\w*l`, `\bexec\s+-\w*c`,
		`/proc/\S*/(?:root|cwd)\b`,
	}, "|"))
)

// systemPathsLeft returns what in script could reach a real system folder or command: each path that
// starts at the root and is not in dir, and each way to put the usual PATH or environment back. Lines
// that are only a comment do not count. Today's script needs no exception but the release file.
func systemPathsLeft(script, dir string) []string {
	var left []string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		left = append(left, pathReset.FindAllString(line, -1)...)
		for _, at := range systemPath.FindAllStringIndex(line, -1) {
			path, before := line[at[0]:at[1]], line[:at[0]]
			// linuxRelease stands in for the release file, which the script reads with cat.
			if !startsPath(before) || path == "/etc/os-release" || within(path, dir) {
				continue
			}
			left = append(left, path)
		}
	}
	return left
}

// startsPath reports whether a slash after before starts a path, and does not continue one, as it
// does in $prefix/bin and "$prefix"/bin.
func startsPath(before string) bool {
	opened := strings.TrimRight(before, `"'`)
	if opened != before {
		return opened == "" || strings.ContainsAny(opened[len(opened)-1:], " \t=([{,;:|&!`")
	}
	return before == "" || !regexp.MustCompile(`[\w.}/*$@\]~-]$`).MatchString(before)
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

// unpack is what apt does to install the package. It leaves a record of its own, so that a test
// knows the package was installed whatever happened to it since.
func (m *oldMachine) unpack() string {
	return `cp -a "` + m.packaged("") + `/." "` + m.system("") + `/" && : > "` + m.unpacked + `"`
}

// stepScript stands in for a command that can delete. It does the same, and counts each use on the
// home folder as a step, with the paths it was given. At the step a test picks (stopAt), it does what
// the test asks.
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
{ for arg in "$@"; do case "$arg" in /*) printf '%s\t' "$arg" ;; esac; done; echo; } >> "$steps/log"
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
  before) PATH='` + m.tools + `' sh -e "$steps/meanwhile"; exec "$real" "$@" ;;
  after) "$real" "$@" || exit; PATH='` + m.tools + `' exec sh -e "$steps/meanwhile" ;;
esac
exit 99`
}

// stopAt picks what happens at one step of the next run: "kill" and "interrupt" stop the script
// there, and "fail" makes that command fail. "before" and "after" run the script m.steps/meanwhile
// at that side of the step.
func (m *oldMachine) stopAt(step int, how string) {
	m.t.Helper()
	for _, name := range []string{"count", "log"} {
		must(m.t, os.RemoveAll(filepath.Join(m.steps, name)))
	}
	must(m.t, os.WriteFile(filepath.Join(m.steps, "at"), []byte(strconv.Itoa(step)+" "+how+"\n"), 0o600))
}

// stepsTaken returns the paths each step since stopAt was given. Step 1 is the first.
func (m *oldMachine) stepsTaken() [][]string {
	m.t.Helper()
	log, err := os.ReadFile(filepath.Join(m.steps, "log"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	must(m.t, err)
	var steps [][]string
	for _, line := range strings.Split(strings.TrimSuffix(string(log), "\n"), "\n") {
		steps = append(steps, strings.Split(strings.TrimSuffix(line, "\t"), "\t"))
	}
	return steps
}

func (m *oldMachine) snapshot() snapshot {
	m.t.Helper()
	all := snapshot{}
	for _, top := range []string{m.home, m.disk(""), m.system("")} {
		maps.Copy(all, m.tree(top, top))
	}
	return all
}

// tree is the snapshot of what is in folder, with the paths it would have if folder were at place.
func (m *oldMachine) tree(folder, place string) snapshot {
	m.t.Helper()
	all := snapshot{}
	must(m.t, filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		relative, relErr := filepath.Rel(folder, path)
		if relErr != nil {
			return relErr
		}
		key := m.key(filepath.Join(place, relative))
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
	}))
	return all
}

// programFolders are where the old script puts the program, and where it can leave one.
func (m *oldMachine) programFolders() []string {
	return []string{m.program(""), m.program("") + ".previous", m.program("") + ".new"}
}

// programFolder returns the one of programFolders that path is or is in.
func (m *oldMachine) programFolder(path string) string {
	for _, folder := range m.programFolders() {
		if within(path, folder) {
			return folder
		}
	}
	return ""
}

// recognised reports whether folder is an old install: its program is the one the script put there.
func (m *oldMachine) recognised(state snapshot, folder string) bool {
	program := m.key(filepath.Join(folder, "rolecall"))
	entry, ok := m.installed[program]
	return ok && state[program] == entry
}

// afterRemoval is what before should become: without each file the old script installed and nobody
// changed, and without the program folders that are then empty. A file is the script's only if it is
// in a folder with a recognised program, or is the launcher, icon or command of one. An old Plugin in
// use stays whole.
func (m *oldMachine) afterRemoval(before snapshot) snapshot {
	want := maps.Clone(before)
	_, exists := before[m.key(m.program(""))]
	if exists && !m.recognised(before, m.program("")) ||
		!exists && !slices.ContainsFunc(m.programFolders(), func(folder string) bool { return m.recognised(before, folder) }) {
		return want
	}
	var folders []string
	for path, entry := range m.installed {
		folder := m.programFolder(filepath.Join(m.dir, path))
		if folder != "" && !m.recognised(before, folder) || m.pluginInUse && within(path, m.key(m.program("plugin"))) {
			continue
		}
		if !strings.HasPrefix(entry, "d") {
			if before[path] == entry {
				delete(want, path)
			}
		} else if folder != "" {
			folders = append(folders, path)
		}
	}
	slices.Sort(folders)
	for _, folder := range slices.Backward(folders) {
		if strings.HasPrefix(want[folder], "d") && !holds(want, folder) {
			delete(want, folder)
		}
	}
	return want
}

// holds reports whether state has something in folder.
func holds(state snapshot, folder string) bool {
	for path := range state {
		if path != folder && within(path, folder) {
			return true
		}
	}
	return false
}

// withPackage adds the V1 package to want, as it is once installed: its files, folders and links.
func (m *oldMachine) withPackage(want snapshot) snapshot {
	m.t.Helper()
	want = maps.Clone(want)
	if exists(m.unpacked) {
		maps.Copy(want, m.tree(m.packaged(""), m.system("")))
	}
	return want
}

// assertSame compares everything on the machine with want and the V1 package, if it was installed.
func (m *oldMachine) assertSame(want snapshot, out string) {
	m.t.Helper()
	m.compare(m.withPackage(want), m.snapshot(), out)
}

func (m *oldMachine) compare(want, got snapshot, out string) {
	m.t.Helper()
	var wrong []string
	for path := range want {
		if got[path] != want[path] {
			wrong = append(wrong, fmt.Sprintf("%s\n    want %s\n    got  %s", path, want[path], cmp.Or(got[path], "nothing: it was removed")))
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			wrong = append(wrong, path+"\n    should be gone, or was added")
		}
	}
	if len(wrong) != 0 {
		slices.Sort(wrong)
		m.t.Fatalf("%d paths are wrong:\n  %s\n%s", len(wrong), strings.Join(wrong, "\n  "), out)
	}
}

// assertRemoved checks that exactly the script's files went, that the Owner was told so, that each of
// kept is named as still there, and that V1 is now what starts by name.
func (m *oldMachine) assertRemoved(before snapshot, out string, kept ...string) {
	m.t.Helper()
	m.assertSame(m.afterRemoval(before), out)
	m.assertReported(before, out)
	for _, path := range kept {
		m.assertNamed(path, out)
	}
	if got, err := m.byName(); err != nil || got != "rolecall "+newVersion {
		m.t.Errorf("rolecall by name gives %q, %v; want the V1 version\n%s", got, err, out)
	}
}

// assertReported compares what the Owner is told was removed with what is gone since before. Both
// ways must agree, also after a deletion that failed:
//   - "Removed: PATH" is for one thing, with all that was in it, that is gone.
//   - Any other line that starts with "Removed" and names a program folder says that the released
//     files in it are gone, apart from those that another line names.
func (m *oldMachine) assertReported(before snapshot, out string) {
	m.t.Helper()
	m.assertReportedFor(before, m.snapshot(), out)
}

func (m *oldMachine) assertReportedFor(before, got snapshot, out string) {
	m.t.Helper()
	m.assertHonest(before, out)
	single := told(out, "Removed: ")
	clears := func(folder string) bool {
		return slices.ContainsFunc(told(out, "Removed "), func(line string) bool { return names(line, folder) })
	}
	for path := range before {
		_, left := got[path]
		_, parentWas := before[filepath.Dir(path)]
		_, parentLeft := got[filepath.Dir(path)]
		if left || parentWas && !parentLeft {
			continue
		}
		full := filepath.Join(m.dir, path)
		folder := m.programFolder(full)
		if !slices.Contains(single, full) && (folder == "" || folder == full || !clears(folder)) {
			m.t.Errorf("%s is gone and the Owner is not told\n%s", full, out)
		}
	}
	for path, entry := range m.installed {
		full := filepath.Join(m.dir, path)
		if folder := m.programFolder(full); folder != "" && clears(folder) && got[path] == entry && !strings.HasPrefix(entry, "d") {
			m.assertNamed(full, out)
		}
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

// assertNamed checks that the Owner is told about path on a line that does not say "Removed". Naming
// a folder below the program folder is enough for what is in it.
func (m *oldMachine) assertNamed(path, out string) {
	m.t.Helper()
	top := m.programFolder(path)
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Removed") {
			continue
		}
		for named := path; named == path || top != "" && named != top && within(named, top); named = filepath.Dir(named) {
			if names(line, named) {
				return
			}
		}
	}
	m.t.Errorf("the Owner is not told about %s\n%s", path, out)
}

var nothingRemoved = regexp.MustCompile(`(?i)\bnothing (was|has been|is) (removed|changed|deleted)\b`)

// assertNothingGoes checks that everything is as it was, and that the Owner is told so and why. The
// reason names a full path, or matches a pattern.
func (m *oldMachine) assertNothingGoes(before snapshot, out, because string) {
	m.t.Helper()
	m.assertSame(before, out)
	m.assertToldNothingGoes(out)
	if filepath.IsAbs(because) {
		m.assertNamed(because, out)
	} else if !regexp.MustCompile(because).MatchString(out) {
		m.t.Errorf("the Owner is not told why: want %q\n%s", because, out)
	}
}

func (m *oldMachine) assertToldNothingGoes(out string) {
	m.t.Helper()
	if lines := told(out, "Removed"); len(lines) != 0 {
		m.t.Errorf("the Owner is told something was removed: %q", lines)
	}
	if !nothingRemoved.MatchString(out) {
		m.t.Errorf("the Owner is not told that nothing was removed\n%s", out)
	}
}

// assertOnlyReleasedGone is for a run that stopped: everything that is missing is something the
// old script installed, and everything else is as it was.
func (m *oldMachine) assertOnlyReleasedGone(before snapshot, out string) {
	m.t.Helper()
	got := m.snapshot()
	expected := m.withPackage(m.afterRemoval(before))
	for path, entry := range before {
		if _, left := got[path]; left {
			expected[path] = entry
		}
	}
	m.compare(m.withPackage(expected), got, out)
}

// assertOnlyInstalledGone is assertOnlyReleasedGone for a machine that the Owner changed while the
// script ran: want is what it would be if nothing had been removed.
func (m *oldMachine) assertOnlyInstalledGone(want snapshot, out string) {
	m.t.Helper()
	got := m.snapshot()
	want = m.withPackage(want)
	maps.DeleteFunc(want, func(path, entry string) bool {
		_, left := got[path]
		return !left && m.installed[path] == entry
	})
	m.compare(want, got, out)
}

// assertWorkingRolecall checks each way an Owner or AI client starts Rolecall: by name, by the full
// path of the old command, and from the launcher. What is still there must work, and the old program
// needs its Plugin for as long as either leads to it.
func (m *oldMachine) assertWorkingRolecall(out string) {
	m.t.Helper()
	if got, err := m.byName(); err != nil || !strings.HasPrefix(got, "rolecall v") {
		m.t.Errorf("rolecall by name gives %q, %v\n%s", got, err, out)
	}
	starts := false
	if _, err := os.Lstat(m.command()); err == nil {
		starts = true
		if got, err := m.runInside(m.command(), "--version"); err != nil {
			m.t.Errorf("%s is still there and does not work: %v %s\n%s", m.command(), err, got, out)
		}
	}
	if entry, err := os.ReadFile(m.launcher()); err == nil {
		// It hides the launcher of the system package, which has the same name.
		starts = true
		command, err := launcherCommand(string(entry))
		must(m.t, err)
		if got, err := m.runInside(command[0], command[1:]...); err != nil {
			m.t.Errorf("the old launcher is still there and does not work: %v %s\n%s", err, got, out)
		}
	}
	if !starts {
		return
	}
	for path := range m.installed {
		full := filepath.Join(m.dir, path)
		if m.programFolder(full) == m.program("") && !exists(full) {
			m.t.Errorf("%s is gone, and the old command or launcher is still there\n%s", full, out)
		}
	}
}

// byName runs rolecall as an AI client does, and returns what it prints. It looks where the Owner's
// PATH leads on the temporary machine, and never further.
func (m *oldMachine) byName() (string, error) {
	m.t.Helper()
	for _, folder := range []string{filepath.Dir(m.command()), m.system("usr/bin")} {
		program := filepath.Join(folder, "rolecall")
		if info, err := os.Stat(program); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return m.runInside(program, "--version")
		}
	}
	return "", errors.New("no rolecall on the PATH")
}

// launcherCommand reads the Exec line of a launcher: words, which may be in double quotes, where a
// backslash keeps the next character. No shell sees it.
func launcherCommand(entry string) ([]string, error) {
	var line string
	for _, text := range strings.Split(entry, "\n") {
		if rest, ok := strings.CutPrefix(text, "Exec="); ok {
			line = rest
			break
		}
	}
	var words []string
	var word strings.Builder
	quoted, started := false, false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '"':
			quoted, started = !quoted, true
		case c == '\\' && quoted && i+1 < len(line):
			i++
			word.WriteByte(line[i])
		case c == ' ' && !quoted:
			if started {
				words = append(words, word.String())
				word.Reset()
			}
			started = false
		default:
			started = true
			word.WriteByte(c)
		}
	}
	if started {
		words = append(words, word.String())
	}
	if quoted || len(words) == 0 || !filepath.IsAbs(words[0]) {
		return nil, fmt.Errorf("the launcher starts no program by its full path: %q", line)
	}
	return words, nil
}

// names reports whether line names path itself, and not only something that starts the same.
func names(line, path string) bool {
	for {
		at := strings.Index(line, path)
		if at < 0 {
			return false
		}
		line = line[at+len(path):]
		if line == "" || strings.ContainsAny(line[:1], " ,:;)\"'") || line[0] == '.' && (len(line) == 1 || line[1] == ' ') {
			return true
		}
	}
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
