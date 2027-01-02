//go:build linux

// The build without a window installs in the home folder. Before an update there, check refuses if
// anything is not as Rolecall put it there. The update then moves the program folder aside, and
// tidy deletes it one known file at a time.

package oldinstall

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// update is an update of the build without a window: where it is, and what the new release lists.
func (r *runner) update() (places, releases, error) {
	prefix, err := r.prefix()
	if err != nil {
		return places{}, releases{}, err
	}
	list, err := loadReleases(filepath.Join(filepath.Dir(resolve(r.env.Executable)), listName))
	if err != nil {
		return places{}, releases{}, fmt.Errorf("the list of released files in the new release cannot be used: %w", err)
	}
	return placesIn(prefix), list, nil
}

// refuse stops the update before it changes anything.
func (r *runner) refuse(reason string) int {
	_, _ = fmt.Fprintf(r.env.Err, "rolecall install: %s\nNothing was changed.\n", reason)
	return 1
}

// check returns 1, and says why, if the update may not go on. It changes nothing.
func (r *runner) check() int {
	p, list, err := r.update()
	if err != nil {
		return r.refuse(err.Error())
	}
	if link := r.linked(p); link != "" {
		return r.refuse(show(link) + " is a link, so it may lead to shared files.")
	}
	if len(p.anythingThere()) == 0 {
		return 0
	}
	if reason := r.forbidden(p); reason != "" {
		return r.refuse(reason)
	}
	var mine []string
	for _, folder := range p.folders() {
		mine = append(mine, r.sortOut(list, folder).others...)
	}
	// The command is replaced, so it may only be the link an install script makes.
	if exists(p.command) && !r.accepts(p.command, r.scriptLink(p)) {
		mine = append(mine, p.command)
	}
	if len(mine) == 0 {
		return 0
	}
	slices.Sort(mine)
	_, _ = fmt.Fprintln(r.env.Err, "rolecall install: an update would replace these, which Rolecall did not put there or which were changed:")
	for _, path := range mine {
		_, _ = fmt.Fprintf(r.env.Err, "  %s\n", show(path))
	}
	_, _ = fmt.Fprintln(r.env.Err, "Nothing was changed. Move them somewhere else, then run this again.")
	return 1
}

// sorted is what a program folder holds.
type sorted struct {
	files  map[string]string // path below the folder to the content it has, unchanged since Rolecall put it there
	dirs   []string          // folders below it that Rolecall made
	others []string          // full paths of everything else
}

// sortOut parts folder into what a release or an earlier install put there, and what it did not.
// Nothing in it is a guess: what cannot be read is not Rolecall's.
func (r *runner) sortOut(list releases, folder string) sorted {
	found := sorted{files: map[string]string{}}
	info, err := os.Lstat(folder)
	switch {
	case !exists(folder):
		return found
	case err != nil || !info.IsDir():
		found.others = []string{folder}
		return found
	}
	tag := r.releaseOf(list, folder)
	note := r.note(folder)
	// The note counts only with the program it was written for, so one from elsewhere is not one.
	var installed map[string]string
	if hash, _, err := r.hashFile(filepath.Join(folder, program)); err == nil && note[program] == hash {
		installed = note
	}
	expected := map[string]bool{}
	for _, names := range [][]string{list.paths(tag), keys(installed)} {
		for _, name := range parents(names) {
			expected[name] = true
		}
	}
	// A tidy that was stopped at its last file leaves only the note.
	left, _ := os.ReadDir(folder)
	onlyNote := len(left) == 1 && left[0].Name() == manifestName && note != nil

	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(filepath.Join(folder, dir))
		if err != nil {
			found.others = append(found.others, filepath.Join(folder, dir))
			return
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name())
			switch {
			case entry.IsDir() && expected[name]:
				found.dirs = append(found.dirs, name)
				walk(name)
				continue
			case entry.Type()&fs.ModeType == 0:
				hash, _, err := r.hashFile(filepath.Join(folder, name))
				ours := installed != nil && (installed[name] == hash || name == manifestName) ||
					list.has(tag, name, hash) || name == manifestName && onlyNote
				if err == nil && ours {
					found.files[name] = hash
					continue
				}
			}
			found.others = append(found.others, filepath.Join(folder, name))
		}
	}
	walk("")
	return found
}

// note is what install.sh wrote down that it put in folder, by path, or nil.
func (r *runner) note(folder string) map[string]string {
	content, err := readPlain(filepath.Join(folder, manifestName))
	if err != nil {
		return nil
	}
	files := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || !eligible(name) {
			return nil
		}
		files[name] = hash
	}
	return files
}

// tidy deletes, file by file, what an update moved aside: the previous program folder and a staged
// one, and the launcher of a 0.x desktop install. What is not Rolecall's stays and is named.
func (r *runner) tidy() int {
	p, list, err := r.update()
	if err != nil {
		r.keepAll(err.Error())
		return 1
	}
	// Only the program that the script installed, or is about to, may do this.
	dir := filepath.Dir(resolve(r.env.Executable))
	staged := filepath.Dir(dir) == resolve(p.share) && strings.HasPrefix(filepath.Base(dir), program+".check.")
	if dir != resolve(p.old) && !staged {
		r.keepAll("only the install script runs this.")
		return 1
	}
	// With no folder moved aside, there is nothing to say, as after a first install.
	if !exists(p.previous) && !exists(p.staged) {
		return 0
	}
	if reason := r.forbidden(p); reason != "" {
		r.keepAll(reason)
		return 1
	}
	x := &removal{runner: r, places: p, list: list}
	// Once a newer program is in place, the launcher of the one it replaced starts nothing.
	if x.releaseOf(list, p.old) == "" {
		for _, folder := range []string{p.previous, p.staged} {
			if x.tag = x.releaseOf(list, folder); x.tag != "" {
				x.takeAssets()
				break
			}
		}
	}
	for _, folder := range []string{p.previous, p.staged} {
		if !x.tidyFolder(folder) {
			return 1
		}
	}
	return 0
}

// takeAssets removes the launcher and icon of release x.tag, if they are as its script left them.
func (x *removal) takeAssets() {
	for _, asset := range []struct {
		path  string
		check func(int, string) bool
	}{{x.entry, x.oldLauncher}, {x.icon, x.released(x.tag, appID+".svg")}} {
		if !exists(asset.path) {
			continue
		}
		switch removed, err := x.removeIf(asset.path, 0, asset.check); {
		case err != nil:
			x.failed(asset.path, err)
		case removed:
			x.say("Removed: %s", show(asset.path))
		default:
			x.say("Kept: %s (changed)", show(asset.path))
		}
	}
}

// tidyFolder deletes what sortOut finds to be Rolecall's in folder, then the folder if it is
// empty. The program goes after the rest, and the note last, because they show whose it all is.
func (x *removal) tidyFolder(folder string) bool {
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() {
		return true
	}
	found := x.sortOut(x.list, folder)
	take := func(target string, flags int, check func(int, string) bool) bool {
		if _, err := x.removeIf(target, flags, check); err != nil {
			x.failed(target, err)
			return false
		}
		return true
	}
	file := func(name string) bool {
		seen, ok := found.files[name]
		return !ok || take(filepath.Join(folder, name), 0, func(at int, base string) bool {
			hash, _, err := hashAt(at, base)
			return err == nil && hash == seen
		})
	}
	for _, name := range keys(found.files) {
		if name != program && name != manifestName && !file(name) {
			return false
		}
	}
	// The deepest first.
	slices.Sort(found.dirs)
	for _, dir := range slices.Backward(found.dirs) {
		if full := filepath.Join(folder, dir); empty(full) && !take(full, atRemoveDir, isFolder) {
			return false
		}
	}
	if !file(program) || !file(manifestName) {
		return false
	}
	if empty(folder) {
		return x.removeFolder(folder)
	}
	for _, path := range x.sortOut(x.list, folder).others {
		x.say("Kept: %s", show(path))
	}
	return true
}

// readPlain reads the plain file at path, through links. It does not wait on a pipe.
func readPlain(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return os.ReadFile(path)
}
