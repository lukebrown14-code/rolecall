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

// owner is the user that path belongs to, or -1.
func owner(path string) int {
	var at unix.Stat_t
	if unix.Stat(path, &at) != nil {
		return -1
	}
	return int(at.Uid)
}

// notTheOwner says why this run may not be the Owner's, or "".
func (r *runner) notTheOwner() string {
	root := r.env.UID == 0 && (r.env.Getenv("SUDO_USER") != "" || owner(r.home) != 0)
	if root || r.env.UID != 0 && owner(r.home) != r.env.UID {
		return "an older Rolecall in a home folder can only be removed by its owner. Run this again as yourself, without sudo."
	}
	return ""
}

// prefix is where the 0.x script installed: ROLECALL_PREFIX, or ~/.local.
func (r *runner) prefix() (string, error) {
	prefix := r.env.Getenv("ROLECALL_PREFIX")
	if prefix == "" {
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
	for _, path := range append([]string{p.old, p.previous, p.staged, p.command, p.entry, p.icon}, stagedCommands(p.command)...) {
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

// newPackage checks that the Rolecall running this is a whole V1 system package, and returns its
// folder and its list.
func (r *runner) newPackage() (string, releases, error) {
	dir := filepath.Dir(resolve(r.env.Executable))
	list, err := loadReleases(filepath.Join(dir, listName))
	if err != nil {
		return dir, list, err
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "plugin")); err != nil || len(entries) == 0 {
		return dir, list, errors.New("no Plugin")
	}
	window, err := os.Stat(filepath.Join(dir, program+"-desktop"))
	if err != nil || !window.Mode().IsRegular() || window.Mode()&0o111 == 0 {
		return dir, list, errors.New("no window")
	}
	return dir, list, nil
}

// closed is the first path in folder that cannot be read and changed, or "". Nobody can tell what
// is behind it.
func closed(folder string) string {
	if unix.Access(folder, unix.R_OK|unix.W_OK|unix.X_OK) != nil {
		return folder
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return folder
	}
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		switch {
		case entry.Type()&os.ModeSymlink != 0:
		case entry.IsDir():
			if found := closed(path); found != "" {
				return found
			}
		case unix.Access(path, unix.R_OK) != nil:
			return path
		}
	}
	return ""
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
	// newPlugin is the Plugin of the system package, and users what leads into each old one.
	newPlugin string
	users     map[string][]string
}

func (r *runner) remove() {
	if !filepath.IsAbs(r.home) || r.home == "/" {
		r.keepAll("HOME is not set to your home folder, so an older Rolecall could not be looked for.")
		return
	}
	prefix, err := r.prefix()
	if err != nil {
		r.keepAll(err.Error())
		return
	}
	x := &removal{runner: r, places: placesIn(prefix), users: map[string][]string{}}
	seen := x.anythingThere()
	if len(seen) == 0 {
		return
	}
	if reason := r.notTheOwner(); reason != "" {
		r.keepAll(reason)
		return
	}
	if x.check(seen) {
		x.run()
	}
}

// check reports whether the old install may go, and says why if not.
func (x *removal) check(seen []string) bool {
	dir, list, err := x.newPackage()
	if err != nil {
		x.keepAll(fmt.Sprintf("the new package in %s is incomplete.", show(dir)))
		return false
	}
	x.list, x.newPlugin = list, filepath.Join(dir, "plugin")

	// Every folder on the way is a plain one.
	for _, path := range []string{x.old, x.bin, x.apps, x.icons} {
		if link := x.firstLink(path); link != "" {
			x.keepAll(show(link) + " is a link, so it may lead to shared files.")
			return false
		}
	}
	for _, folder := range x.folders() {
		if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
			continue
		}
		if real, system := resolve(folder), resolve(dir); within(real, system) || within(system, real) {
			x.keepAll(show(folder) + " is the system package.")
			return false
		}
	}

	// Everything can be read and changed.
	for _, path := range []string{x.share, x.bin, x.apps, x.icons} {
		if info, err := os.Stat(path); err == nil && info.IsDir() && unix.Access(path, unix.R_OK|unix.W_OK|unix.X_OK) != nil {
			x.keepAll(show(path) + " cannot be changed.")
			return false
		}
	}
	for _, folder := range x.folders() {
		if info, err := os.Lstat(folder); err == nil && info.IsDir() {
			if path := closed(folder); path != "" {
				x.keepAll(show(path) + " cannot be read or changed.")
				return false
			}
		}
	}

	found := x.readSettings()
	if reason := x.ownersData(x.places, found); reason != "" {
		x.keepAll(reason)
		return false
	}
	if !x.recognise(seen) {
		return false
	}

	// What starts it is what the old script left.
	if exists(x.command) && !x.accepts(x.command, x.oldLink) {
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

	for _, folder := range x.folders() {
		x.users[folder] = x.pluginUsers(found, folder)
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
func (x *removal) accepts(path string, check func(folder int, name string) bool) bool {
	folder, err := x.openFolder(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(folder) }()
	return check(folder, filepath.Base(path))
}

// oldLink accepts the link that the old script made to its program.
func (x *removal) oldLink(folder int, name string) bool {
	target := linkAt(folder, name)
	return filepath.IsAbs(target) && path.Base(target) == program && resolve(path.Dir(target)) == resolve(x.old)
}

// oldLauncher accepts the launcher of the release, with the Exec line the old script wrote.
func (x *removal) oldLauncher(folder int, name string) bool {
	var content bytes.Buffer
	if _, err := readAt(folder, name, &content); err != nil {
		return false
	}
	hash, execs := launcherHash(content.String())
	return len(execs) == 1 && x.list.has(x.tag, appID+".desktop", hash) && execLine(execs[0], x.command)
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
	if !x.take(x.command, "(changed), so the older Rolecall stays.", x.oldLink) {
		return
	}
	for _, link := range stagedCommands(x.command) {
		if !x.accepts(link, x.oldLink) {
			x.say("Kept: %s (not made by the install script)", show(link))
		} else if !x.take(link, "(changed)", x.oldLink) {
			return
		}
	}
	for _, folder := range x.folders() {
		if !x.programFolder(folder) {
			return
		}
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

	files := slices.DeleteFunc(x.list.paths(tag), func(file string) bool { return file == program })
	users := x.users[folder]
	if len(users) != 0 {
		files = slices.DeleteFunc(files, func(file string) bool { return strings.HasPrefix(file, "plugin/") })
		x.sayPluginStays(folder, users)
	}
	var parents []string
	for _, file := range files {
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			parents = append(parents, dir)
		}
	}
	// The deepest first.
	slices.Sort(parents)
	slices.Reverse(parents)
	parents = slices.Compact(parents)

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
				if len(users) != 0 && strings.HasPrefix(file, "plugin/") {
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
	for _, dir := range parents {
		full := filepath.Join(folder, dir)
		if x.firstLink(full) == "" && empty(full) && !take(full, unix.AT_REMOVEDIR, isFolder) {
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
	x.sayLeft(folder, tag, len(users) != 0)
	return true
}

// removeFolder removes the empty program folder itself. The program is gone, so there is nothing
// left to check it against.
func (x *removal) removeFolder(folder string) bool {
	if _, err := x.removeIf(folder, unix.AT_REMOVEDIR, isFolder); err != nil {
		x.failed(folder, err)
		return false
	}
	return true
}

func (x *removal) sayPluginStays(folder string, users []string) {
	plugin := filepath.Join(folder, "plugin")
	x.say("Kept: %s, the whole folder, because these still lead to it:", show(plugin))
	for _, user := range users {
		x.say("  %s", show(user))
	}
	x.say("  The new Plugin is %s. Point them at that one.", show(x.newPlugin))
	x.say("  Once nothing uses %s, you can delete it yourself. Save anything of your own in it first. Running this again will not remove it.", show(plugin))
}

// sayLeft names what is still in a program folder. A folder that Rolecall never had is named
// once, with all that is in it.
func (x *removal) sayLeft(folder, tag string, pluginKept bool) {
	ours := map[string]bool{}
	for _, file := range x.list.paths(tag) {
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			ours[dir] = true
		}
	}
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
			case pluginKept && name == "plugin":
			case entry.IsDir() && ours[name] && !empty(full):
				walk(name)
			default:
				x.say("Kept: %s", show(full))
			}
		}
	}
	walk("")
}

// fromHome is a setting's value as a full path, as far as it says one.
func (r *runner) fromHome(value string) string {
	if value = config.ExpandHome(r.home, value); !filepath.IsAbs(value) {
		value = r.home + "/" + value
	}
	return value
}
