//go:build linux

package oldinstall

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

// keepAll says that nothing goes, and why. paths are named one a line.
func (r *runner) keepAll(reason string, paths ...string) {
	r.say("Nothing was removed: %s", reason)
	for _, path := range paths {
		r.say("  %s", show(path))
	}
}

// prefix is where the 0.x script installed: ROLECALL_PREFIX, or ~/.local.
func (r *runner) prefix() (string, error) {
	prefix := r.env.Getenv("ROLECALL_PREFIX")
	if prefix == "" {
		if !filepath.IsAbs(r.home) || r.home == "/" {
			return "", errors.New("HOME is not set to your home folder, so an older Rolecall could not be looked for.")
		}
		return filepath.Join(r.home, ".local"), nil
	}
	parts := strings.Split(prefix, "/")
	if !filepath.IsAbs(prefix) || slices.Contains(parts, "..") || slices.Contains(parts, ".") || filepath.Clean(prefix) == "/" {
		return "", fmt.Errorf("ROLECALL_PREFIX %s is not a plain full path", show(prefix))
	}
	return filepath.Clean(prefix), nil
}

// stagedCommands are the links a stopped install left beside the command: command.new.NUMBER.
func stagedCommands(command string) []string {
	entries, err := os.ReadDir(filepath.Dir(command))
	if err != nil {
		return nil
	}
	var found []string
	for _, entry := range entries {
		number, ok := strings.CutPrefix(entry.Name(), filepath.Base(command)+".new.")
		if _, err := strconv.ParseUint(number, 10, 64); ok && err == nil {
			found = append(found, filepath.Join(filepath.Dir(command), entry.Name()))
		}
	}
	return found
}

// anythingThere returns what of the old install is on disk. An empty folder shows nothing of
// whose it was, and is as good as none.
func (p places) anythingThere() []string {
	var seen []string
	for _, path := range p.everything() {
		info, err := os.Lstat(path)
		if err == nil && info.IsDir() && slices.Contains(p.folders(), path) && empty(path) {
			continue
		}
		if exists(path) {
			seen = append(seen, path)
		}
	}
	return seen
}

// empty reports whether the folder at path can be read and has nothing in it.
func empty(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}

// errNotInstalled is for a program that is not the one the system package installed.
var errNotInstalled = errors.New("not the installed package")

// installedPackage returns the folder and list of the system package that this program is, if it
// is whole and this user can start it.
func (r *runner) installedPackage() (string, releases, error) {
	self := resolve(r.env.Executable)
	dir := filepath.Dir(self)
	installed := slices.ContainsFunc([]string{"opt/rolecall", "usr/lib/rolecall"}, func(folder string) bool {
		return self == resolve(filepath.Join(r.env.Root, folder, program))
	})
	if !installed || resolve(filepath.Join(r.env.Root, "usr/bin", program)) != self {
		return dir, releases{}, errNotInstalled
	}
	list, err := loadReleases(filepath.Join(dir, listName))
	if err != nil {
		return dir, list, err
	}
	if entries, err := os.ReadDir(filepath.Join(dir, pluginDir)); err != nil || len(entries) == 0 {
		return dir, list, errors.New("no Plugin")
	}
	for _, name := range []string{program, program + "-desktop"} {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || unix.Access(path, unix.X_OK) != nil {
			return dir, list, errors.New(name + " cannot be started")
		}
	}
	return dir, list, nil
}

// workspaceMarks are the files that say a folder is a Workspace or a backup of one.
var workspaceMarks = []string{"rolecall.sqlite", "workspace.json"}

// workspaceIn is the first folder in folder that holds a Workspace or backup, or "".
func workspaceIn(folder string) (string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if slices.Contains(workspaceMarks, entry.Name()) {
			return folder, nil
		}
		if entry.IsDir() {
			if found, err := workspaceIn(filepath.Join(folder, entry.Name())); found != "" || err != nil {
				return found, err
			}
		}
	}
	return "", nil
}

// ownersData is why the Owner's data or settings keep everything, or "".
func (r *runner) ownersData(p places, found settings) string {
	for _, folder := range p.folders() {
		info, err := os.Lstat(folder)
		if err != nil || !info.IsDir() {
			continue
		}
		workspace, err := workspaceIn(folder)
		if err != nil {
			return show(folder) + " cannot be read."
		}
		if workspace != "" {
			return "your Rolecall data is inside the older program's folder: " + show(workspace)
		}
	}
	for dir := p.share; ; dir = filepath.Dir(dir) {
		if slices.ContainsFunc(workspaceMarks, func(mark string) bool { return exists(filepath.Join(dir, mark)) }) {
			return "the older Rolecall is inside the Workspace " + show(dir)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, folder := range p.folders() {
		for value, files := range found.workspaces {
			// The program folder is in the Workspace that the settings name.
			if value != "" && exists(folder) && within(resolve(folder), resolve(r.fromHome(value))) {
				return "the older Rolecall is inside the Workspace that " + show(files[0]) + " names: " + show(folder)
			}
		}
		for _, setting := range []map[string][]string{found.workspaces, found.downloads} {
			for value, files := range setting {
				if r.leadsInto(value, folder) {
					return "the settings in " + show(files[0]) + " use " + show(folder)
				}
			}
		}
	}
	return ""
}

// removal is one removal of an old install, after every check has passed.
type removal struct {
	*runner
	places
	list releases
	// tag is the release of the program, which the launcher, icon and command belong to.
	tag string
	// program is the old program as it was recognised, if it is in its usual folder.
	program *unix.Stat_t
	// newPlugin is the Plugin of the system package.
	newPlugin string
	// searched is set once what uses an old Plugin has been looked for.
	searched bool
}

func (r *runner) remove() {
	prefix, err := r.prefix()
	if err != nil {
		r.keepAll(err.Error())
		return
	}
	x := &removal{runner: r, places: placesIn(prefix)}
	if seen := x.anythingThere(); len(seen) != 0 && x.check(seen) {
		x.run()
	}
}

// check reports whether the old install may go, and says why if not.
func (x *removal) check(seen []string) bool {
	if reason := x.forbidden(x.places); reason != "" {
		x.keepAll(reason)
		return false
	}
	dir, list, err := x.installedPackage()
	switch {
	case errors.Is(err, errNotInstalled):
		x.keepAll(fmt.Sprintf("%s is not the installed Rolecall package. Once it is installed, run /usr/bin/rolecall old-install remove.", show(dir)))
		return false
	case err != nil:
		x.keepAll(fmt.Sprintf("the new package in %s is incomplete.", show(dir)))
		return false
	}
	x.list, x.newPlugin = list, filepath.Join(dir, pluginDir)

	if reason := x.ownersData(x.places, x.readSettings()); reason != "" {
		x.keepAll(reason)
		return false
	}
	if !x.recognise(seen) {
		return false
	}

	// What starts it is what the old script left.
	if exists(x.command) && !x.accepts(x.command, x.scriptLink(x.places)) {
		x.keepAll(show(x.command) + " was not made by the install script.")
		return false
	}
	if exists(x.entry) && !x.accepts(x.entry, x.oldLauncher) {
		x.keepAll(show(x.entry) + " was changed.")
		return false
	}

	switch busy, err := running(x.folders()); {
	case err != nil:
		x.keepAll("it could not be checked whether the older Rolecall is running.")
		return false
	case busy:
		x.keepAll("the older Rolecall is still running. Close Rolecall and your AI client, then run this again.")
		return false
	}
	return true
}

// recognise finds the release that this is an old install of: its program is a released one.
func (x *removal) recognise(seen []string) bool {
	if info, err := os.Lstat(x.old); exists(x.old) && (err != nil || !info.IsDir() || !empty(x.old)) {
		path := filepath.Join(x.old, program)
		hash, at, err := x.hashFile(path)
		if x.tag = x.list.programs[hash]; err != nil || x.tag == "" {
			reason := show(path) + " is not a program that a 0.x release of Rolecall put there."
			if !exists(path) {
				reason = "there is no Rolecall program in " + show(x.old) + ", so it cannot be told whose files these are. Look in it before you delete anything."
			}
			x.keepAll(reason+" Still there:", seen...)
			return false
		}
		x.program = &at
		return true
	}
	// A stop between the two renames of an update leaves only what is beside the program.
	for _, folder := range []string{x.staged, x.previous} {
		if info, err := os.Lstat(folder); x.tag == "" && err == nil && info.IsDir() {
			x.tag = x.releaseOf(x.list, folder)
		}
	}
	if x.tag == "" {
		x.keepAll("there is no program that a 0.x release of Rolecall put there. Still there:", seen...)
		return false
	}
	return true
}

// accepts reports whether check accepts the file or link at path.
func (r *runner) accepts(path string, check func(folder int, name string) bool) bool {
	folder, err := r.openFolder(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(folder) }()
	return check(folder, filepath.Base(path))
}

// written is the prefix as the Owner wrote it, and as cd and pwd give it, which a link in it
// leaves as it is.
func (r *runner) written() (raw, full string) {
	raw = r.env.Getenv("ROLECALL_PREFIX")
	if raw == "" {
		raw = r.env.Getenv("HOME") + "/.local"
	}
	full, err := filepath.Abs(raw)
	if err != nil {
		return raw, raw
	}
	return raw, full
}

// scriptLink accepts the link that an install script makes to the program: to the real folder,
// to the folder as cd and pwd give it or, up to v0.7.4, with the prefix as the Owner wrote it.
func (r *runner) scriptLink(p places) func(int, string) bool {
	raw, full := r.written()
	below := "/share/" + program + "/" + program
	texts := []string{p.old + "/" + program, raw + below, full + below}
	return func(folder int, name string) bool { return slices.Contains(texts, linkAt(folder, name)) }
}

// oldLauncher accepts the launcher of the release, with the Exec line the old script wrote.
func (x *removal) oldLauncher(folder int, name string) bool {
	var content bytes.Buffer
	if _, err := readAt(folder, name, &content); err != nil {
		return false
	}
	hash, execs := launcherHash(content.String())
	written := func(value string) bool { return len(execs) == 1 && execs[0] == "Exec="+value }
	_, full := x.written()
	commands := append(execValues(x.command), execValues(filepath.Join(full, "bin", program))...)
	return x.list.has(x.tag, appID+".desktop", hash) && slices.ContainsFunc(commands, written)
}

// released accepts a plain file that holds what release tag had at path.
func (x *removal) released(tag, path string) func(int, string) bool {
	return func(folder int, name string) bool {
		hash, _, err := hashAt(folder, name)
		return err == nil && x.list.has(tag, path, hash)
	}
}

func isFolder(folder int, name string) bool {
	var at unix.Stat_t
	return unix.Fstatat(folder, name, &at, unix.AT_SYMLINK_NOFOLLOW) == nil && at.Mode&unix.S_IFMT == unix.S_IFDIR
}

// failed says why the work stops at a deletion.
func (x *removal) failed(path string, err error) {
	var link *linkError
	if errors.As(err, &link) {
		x.say("Stopped: %s is now a link. What is behind it stays.", show(link.path))
		return
	}
	x.say("Could not remove: %s. Run this again. (%s)", show(path), show(err.Error()))
}

// stillOld checks, before each deletion, that the program which showed this to be an old install
// has not changed. If it has, something else is at work here, and the rest stays.
func (x *removal) stillOld() bool {
	if x.program == nil {
		return true
	}
	path := filepath.Join(x.old, program)
	folder, err := x.openFolder(x.old)
	if err != nil {
		x.failed(path, err)
		return false
	}
	defer func() { _ = unix.Close(folder) }()
	var at unix.Stat_t
	if unix.Fstatat(folder, program, &at, unix.AT_SYMLINK_NOFOLLOW) == nil && same(at, *x.program) {
		return true
	}
	if hash, now, err := hashAt(folder, program); err == nil && x.list.programs[hash] == x.tag {
		x.program = &now
		return true
	}
	x.say("Stopped: %s was changed while this ran, so the rest of the older Rolecall stays.", show(path))
	return false
}

// take removes what is at path, outside the program folders, if check still accepts it, and says
// so. It returns false when the work must stop: kept names what else to say if it changed.
func (x *removal) take(path, kept string, check func(int, string) bool) bool {
	if !exists(path) {
		return true
	}
	if !x.stillOld() {
		return false
	}
	removed, err := x.removeIf(path, 0, check)
	switch {
	case err != nil:
		x.failed(path, err)
		return false
	case removed:
		x.say("Removed: %s", show(path))
	case exists(path):
		x.say("Kept: %s %s", show(path), kept)
		return false
	}
	return true
}

// takeCommand removes the old command, and says what a client that starts it by its path must do.
func (x *removal) takeCommand() bool {
	there := exists(x.command)
	if !x.take(x.command, "(changed), so the older Rolecall stays.", x.scriptLink(x.places)) {
		return false
	}
	if there && !exists(x.command) {
		x.say("If an AI client starts %s by that path, set it to %s with the same arguments, then restart it.",
			show(x.command), show(filepath.Join(x.env.Root, "usr/bin", program)))
	}
	return true
}

// run removes what starts the old program first, then the rest, and the program last, because it
// shows that the folder is an old install. Stopped anywhere, what is left still works, and the
// next run ends it.
func (x *removal) run() {
	if !x.take(x.entry, "(changed), so the older Rolecall stays.", x.oldLauncher) {
		return
	}
	// Nothing depends on the icon, so a changed one only stays.
	if exists(x.icon) {
		if !x.stillOld() {
			return
		}
		removed, err := x.removeIf(x.icon, 0, x.released(x.tag, appID+".svg"))
		switch {
		case err != nil:
			x.failed(x.icon, err)
			return
		case removed:
			x.say("Removed: %s", show(x.icon))
		default:
			x.say("Kept: %s (changed)", show(x.icon))
		}
	}
	if !x.takeCommand() {
		return
	}
	for _, link := range stagedCommands(x.command) {
		if !x.accepts(link, x.scriptLink(x.places)) {
			x.say("Kept: %s (not made by the install script)", show(link))
		} else if !x.take(link, "(changed)", x.scriptLink(x.places)) {
			return
		}
	}
	for _, folder := range x.folders() {
		if !x.programFolder(folder) {
			break
		}
	}
	if x.searched {
		x.say("Project folders other than your Workspace were not searched for uses of the old Plugin. The new Plugin is %s.", show(x.newPlugin))
	}
}

// programFolder removes the released files in folder, and the folder if nothing is then in it. It
// returns false when the work must stop.
func (x *removal) programFolder(folder string) bool {
	info, err := os.Lstat(folder)
	if err != nil {
		return true
	}
	tag := ""
	if info.IsDir() {
		if empty(folder) {
			return true
		}
		tag = x.releaseOf(x.list, folder)
	}
	if tag == "" {
		x.say("Kept: %s (it has no program that Rolecall released)", show(folder))
		return true
	}

	isPlugin := func(file string) bool { return strings.HasPrefix(file, pluginDir+"/") }
	files := slices.DeleteFunc(x.list.paths(tag), func(file string) bool { return file == program || isPlugin(file) })
	plugins := slices.DeleteFunc(x.list.paths(tag), func(file string) bool { return !isPlugin(file) })
	var held users
	kept := func() bool { return len(held.used)+len(held.unsure) != 0 }

	removed := false
	// take removes one thing in folder. A link below folder is the Owner's: what is behind it
	// is left alone. A link at folder or above stops everything.
	take := func(target string, flags int, check func(int, string) bool) bool {
		if !x.stillOld() {
			return false
		}
		done, err := x.removeIf(target, flags, check)
		var link *linkError
		if errors.As(err, &link) && link.path != folder && within(link.path, folder) {
			return true
		}
		if err != nil {
			x.failed(target, err)
			return false
		}
		removed = removed || done
		return true
	}
	stopped := func() bool {
		if removed {
			x.say("Removed some of the older program in %s. Still there:", show(folder))
			for _, file := range x.list.paths(tag) {
				if kept() && isPlugin(file) {
					continue
				}
				if full := filepath.Join(folder, file); exists(full) {
					x.say("  %s", show(full))
				}
			}
		}
		return false
	}
	for _, file := range files {
		if !take(filepath.Join(folder, file), 0, x.released(tag, file)) {
			return stopped()
		}
	}
	// What uses the Plugin is looked for just before it would go.
	if plugin := filepath.Join(folder, pluginDir); exists(plugin) {
		x.searched = true
		if held = x.pluginUsers(x.readSettings(), folder); kept() {
			x.sayPluginStays(plugin, held)
			plugins = nil
		}
	}
	for _, file := range plugins {
		if !take(filepath.Join(folder, file), 0, x.released(tag, file)) {
			return stopped()
		}
	}
	// The deepest first.
	for _, dir := range slices.Backward(parents(append(files, plugins...))) {
		full := filepath.Join(folder, dir)
		if x.firstLink(full) == "" && empty(full) && !take(full, atRemoveDir, isFolder) {
			return stopped()
		}
	}
	// Last, because it is what shows that the folder is an old install.
	if !take(filepath.Join(folder, program), 0, x.released(tag, program)) {
		return stopped()
	}
	if empty(folder) {
		if !x.removeFolder(folder) {
			return stopped()
		}
	}
	switch {
	case !exists(folder):
		x.say("Removed: %s", show(folder))
		return true
	case removed:
		x.say("Removed the older program in %s. What is left stays, because Rolecall did not put it there, it was changed or it is still in use.", show(folder))
	}
	x.sayLeft(folder, tag, kept())
	return true
}

// removeFolder removes the empty program folder itself. The program is gone, so there is nothing
// left to check it against.
func (x *removal) removeFolder(folder string) bool {
	if _, err := x.removeIf(folder, atRemoveDir, isFolder); err != nil {
		x.failed(folder, err)
		return false
	}
	return true
}

func (x *removal) sayPluginStays(plugin string, held users) {
	name := func(paths []string) {
		for _, path := range paths {
			x.say("  %s", show(path))
		}
	}
	if len(held.used) != 0 {
		x.say("Kept: %s, the whole folder, because these still lead to it:", show(plugin))
		name(held.used)
		if len(held.unsure) != 0 {
			x.say("  These may use it too, and could not be checked:")
		}
	} else {
		x.say("Kept: %s, the whole folder, because it may still be used. These could not be checked:", show(plugin))
	}
	name(held.unsure)
	x.say("  The new Plugin is %s. Point them at that one.", show(x.newPlugin))
	x.say("  Once nothing uses %s, you can delete it yourself. Save anything of your own in it first. Running this again will not remove it.", show(plugin))
}

// sayLeft names what is still in a program folder. A folder that Rolecall never had is named
// once, with all that is in it.
func (x *removal) sayLeft(folder, tag string, pluginKept bool) {
	ours := parents(x.list.paths(tag))
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(filepath.Join(folder, dir))
		if err != nil {
			x.say("Kept: %s", show(filepath.Join(folder, dir)))
			return
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name())
			full := filepath.Join(folder, name)
			switch {
			case pluginKept && name == pluginDir:
			case entry.IsDir() && slices.Contains(ours, name) && !empty(full):
				walk(name)
			default:
				x.sayKept(full)
			}
		}
	}
	walk("")
}

// parents are the folders that files are in, each once and in order, so that a folder is before
// what is in it.
func parents(files []string) []string {
	var found []string
	for _, file := range files {
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			found = append(found, dir)
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// fromHome is a setting's value as a full path, as far as it says one.
func (r *runner) fromHome(value string) string {
	if value = config.ExpandHome(r.home, value); !filepath.IsAbs(value) {
		value = r.home + "/" + value
	}
	return value
}
