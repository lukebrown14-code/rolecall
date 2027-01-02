//go:build linux

// The build without a window installs in the home folder. Before an update there, check refuses if
// anything is not as Rolecall put it there. The update then moves the program folder aside, link
// points the command at the new one, and tidy deletes the old one a known file at a time.

package oldinstall

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// stagedName starts the name of the folder that install.sh makes for one update.
const stagedName = program + ".install."

// update is an update of the build without a window: where it is, and what the new release lists.
// The script worked out share and bin once. A link in either would let them mean another folder
// here than there.
func (r *runner) update(share, bin string) (places, releases, error) {
	if err := r.unclearHome(); err != nil {
		return places{}, releases{}, err
	}
	for _, folder := range []string{share, bin} {
		if !filepath.IsAbs(folder) || resolve(folder) != folder {
			return places{}, releases{}, fmt.Errorf("%s is not the full path of a real folder", show(folder))
		}
	}
	p := placesAt(share, bin)
	for _, folder := range p.folders() {
		if within(p.command, folder) || within(folder, p.command) {
			return places{}, releases{}, fmt.Errorf("%s is the place of both the command and the program", show(p.command))
		}
	}
	list, err := loadReleases(filepath.Join(filepath.Dir(resolve(r.env.Executable)), listName))
	if err != nil {
		return places{}, releases{}, fmt.Errorf("the list of released files in the new release cannot be used: %w", err)
	}
	return p, list, nil
}

// refuse stops the update before it changes anything.
func (r *runner) refuse(reason string) int {
	_, _ = fmt.Fprintf(r.env.Err, "rolecall install: %s\nNothing was changed.\n", reason)
	return 1
}

// check returns 1, and says why, if the update may not go on. It changes nothing.
func (r *runner) check(share, bin string) int {
	p, list, err := r.update(share, bin)
	if err != nil {
		return r.refuse(err.Error())
	}
	if len(p.anythingThere()) == 0 {
		return 0
	}
	if reason := r.forbiddenUpdate(p); reason != "" {
		return r.refuse(reason)
	}
	var mine, caches []string
	for _, folder := range p.replaced() {
		for _, path := range r.sortOut(list, folder, r.originOf(list, folder)).others {
			if pythonCache(path) {
				caches = append(caches, path)
			} else {
				mine = append(mine, path)
			}
		}
	}
	// The command is replaced, so it may only be the link an install script makes.
	if exists(p.command) && !r.accepts(p.command, r.scriptLink(p)) {
		mine = append(mine, p.command)
	}
	if len(mine)+len(caches) == 0 {
		return 0
	}
	name := func(heading string, paths []string) {
		if len(paths) == 0 {
			return
		}
		slices.Sort(paths)
		_, _ = fmt.Fprintln(r.env.Err, heading)
		for _, path := range paths {
			_, _ = fmt.Fprintf(r.env.Err, "  %s\n", show(path))
		}
	}
	name("rolecall install: an update would replace these, which Rolecall did not put there or which were changed:", mine)
	name("rolecall install: Python made these folders when it ran the old Plugin. You can delete them:", caches)
	_, _ = fmt.Fprintln(r.env.Err, "Nothing was changed. Move or delete what is listed, then run this again.")
	return 1
}

// link points the command at the program of this update. It returns 1 if something else is there.
// The command was the install script's when check looked, and is looked at again here.
func (r *runner) link(share, bin string) int {
	p, _, err := r.update(share, bin)
	target := filepath.Join(p.old, program)
	if err == nil && resolve(r.env.Executable) != target {
		err = errors.New("only the install script runs this")
	}
	if err == nil {
		err = r.linkCommand(p, target)
	}
	if err != nil {
		_, _ = fmt.Fprintf(r.env.Err, "rolecall install: the command %s was not made: %s.\n", show(filepath.Join(bin, program)), show(err.Error()))
		return 1
	}
	return 0
}

func (r *runner) linkCommand(p places, target string) error {
	folder, err := r.openFolder(p.bin)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(folder) }()
	if linkAt(folder, program) == target {
		return nil
	}
	// This fails if anything is there.
	err = unix.Symlinkat(target, folder, program)
	if !errors.Is(err, unix.EEXIST) {
		return err
	}
	// A link that an older script wrote another way. The rename leaves no moment without a command.
	fresh := fmt.Sprintf("%s.new.%d", program, os.Getpid())
	if err := unix.Symlinkat(target, folder, fresh); err != nil {
		return err
	}
	if !r.scriptLink(p)(folder, program) {
		err = errors.New("there is something else, which stays")
	} else {
		err = r.step(p.command, func() error { return unix.Renameat(folder, fresh, folder, program) })
	}
	if err != nil {
		if linkAt(folder, fresh) == target { // made above, by this process
			_ = unix.Unlinkat(folder, fresh, 0)
		}
	}
	return err
}

// tidy deletes, file by file, what an update moved aside or a stopped one left: the previous
// program folder, a staged one of an older script, and the launcher of a 0.x desktop install. What
// is not Rolecall's stays and is named.
func (r *runner) tidy(share, bin string) int {
	p, list, err := r.update(share, bin)
	if err != nil {
		r.keepAll(err.Error())
		return 1
	}
	// Only the program that the script installed, or is about to, may do this.
	dir := filepath.Dir(resolve(r.env.Executable))
	if dir != p.old && (filepath.Dir(dir) != p.share || !strings.HasPrefix(filepath.Base(dir), stagedName)) {
		r.keepAll("only the install script runs this.")
		return 1
	}
	// With no folder moved aside, there is nothing to say, as after a first install.
	if !exists(p.previous) && !exists(p.staged) {
		return 0
	}
	if reason := r.forbiddenUpdate(p); reason != "" {
		r.keepAll(reason)
		return 1
	}
	x := &removal{runner: r, places: p, list: list, update: true}
	// Once a newer program is in place, the launcher of the one it replaced starts nothing.
	if r.originOf(list, p.old).tag == "" {
		for _, folder := range []string{p.previous, p.staged} {
			if x.tag = r.originOf(list, folder).tag; x.tag != "" {
				x.takeAssets()
				break
			}
		}
	}
	if !x.clear(p.previous) || !x.clear(p.staged) {
		return 1
	}
	return 0
}

// takeAssets removes the launcher and icon of release x.tag, if they are as its script left them.
func (x *removal) takeAssets() {
	take := func(path string, check func(int, string) bool) {
		if exists(path) && x.firstLink(filepath.Dir(path)) != "" {
			x.say("Kept: %s (it is reached through a link)", show(path))
			return
		}
		x.take(path, false, check)
	}
	take(x.entry, x.oldLauncher)
	take(x.icon, x.released(x.tag, appID+".svg"))
}
