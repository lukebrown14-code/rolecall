//go:build linux

package oldinstall

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	appID = "dev.rolecall.Rolecall"
	// program is the name of the Rolecall executable in a program folder, and of the command.
	program = "rolecall"
	// pluginDir is the folder of the Plugin, beside the program.
	pluginDir = "plugin"
	// listName is the list of every file Rolecall released, as every Linux package ships it.
	listName = "old-install-files.txt"
	// usageError is the exit status for arguments that make no sense, as in cmd/rolecall.
	usageError = 2
	// manifestName is what install.sh writes beside the build without a window: what it put there.
	manifestName = "installed-files.txt"
)

// Env is everything the command takes from the process that runs it.
type Env struct {
	// Executable is the running Rolecall program. Its folder holds the list, and for a system
	// package also the new Plugin.
	Executable string
	Getenv     func(string) string
	// UID is the effective user ID.
	UID int
	// Owner is who the file at path is said to belong to, when uid owns it. Only tests set it,
	// because they cannot give a file away. Nil means uid.
	Owner func(path string, uid int) int
	// Root is where the system is, "/". The package is installed below it.
	Root string
	// MountInfo is the file that lists what is mounted, /proc/self/mountinfo.
	MountInfo string
	Out, Err  io.Writer
	// Delete runs one deletion: remove takes path away. Nil calls remove at once. Only tests set
	// it, to stop or disturb the work at each thing that is deleted. Every deletion goes through it.
	Delete func(path string, remove func() error) error
}

const usage = "usage: rolecall old-install remove | check SHARE BIN | tidy SHARE BIN"

// Command runs `rolecall old-install` and returns the exit status. SHARE and BIN are the folders
// that an update without a window installs into, as full paths with no link in them.
func Command(args []string, env Env) int {
	known := len(args) == 1 && args[0] == "remove" || len(args) == 3 && slices.Contains([]string{"check", "tidy"}, args[0])
	if !known {
		_, _ = fmt.Fprintln(env.Err, usage)
		return usageError
	}
	run := &runner{env: env, home: env.Getenv("HOME")}
	if filepath.IsAbs(run.home) {
		run.home = filepath.Clean(run.home)
		run.realHome = resolve(run.home)
	}
	switch args[0] {
	case "check":
		return run.check(args[1], args[2])
	case "tidy":
		return run.tidy(args[1], args[2])
	}
	run.remove()
	return 0
}

type runner struct {
	env Env
	// home is HOME as it is named, and realHome with its links followed. The Owner's home is
	// often reached through a link, which is no reason to distrust what is below it.
	home, realHome string
}

func (r *runner) say(format string, args ...any) {
	_, _ = fmt.Fprintf(r.env.Out, format+"\n", args...)
}

// places are where the 0.x script put things under its prefix.
type places struct {
	old, previous, staged string // share/rolecall, .previous and .new
	share, bin            string
	apps, icons           string
	command, entry, icon  string
}

func placesIn(prefix string) places {
	return placesAt(filepath.Join(prefix, "share"), filepath.Join(prefix, "bin"))
}

func placesAt(share, bin string) places {
	p := places{
		share: share, bin: bin,
		old:   filepath.Join(share, program),
		apps:  filepath.Join(share, "applications"),
		icons: filepath.Join(share, "icons", "hicolor", "scalable", "apps"),
	}
	p.previous, p.staged = p.old+".previous", p.old+".new"
	p.command = filepath.Join(p.bin, program)
	p.entry = filepath.Join(p.apps, appID+".desktop")
	p.icon = filepath.Join(p.icons, appID+".svg")
	return p
}

// folders are the program folder and what a stopped install can leave beside it.
func (p places) folders() []string { return []string{p.previous, p.staged, p.old} }

// show makes a path safe to print. A name with a line break goes on in a line that starts with
// a mark, so no file name can pass for a line of its own, and no name can control the terminal.
func show(path string) string {
	return strings.Map(func(c rune) rune {
		if c != '\n' && (c < ' ' || c >= 0x7f && c < 0xa0) {
			return '?'
		}
		return c
	}, strings.ReplaceAll(path, "\n", "\n  … "))
}

// exists reports whether something is at path, a link to nothing included. A path that cannot
// be looked at counts as there.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil || !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
}
