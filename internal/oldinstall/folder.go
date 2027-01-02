//go:build linux

// One program folder: what in it is Rolecall's, and taking that away.

package oldinstall

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// origin is what shows which files of a program folder are Rolecall's: the 0.x release that its
// program belongs to, and the note that install.sh wrote when it put a V1 there.
type origin struct {
	tag  string
	note map[string]string // path below the folder, to its content
}

func (o origin) known() bool { return o.tag != "" || o.note != nil }

// has reports whether Rolecall put this content at name.
func (o origin) has(list releases, name, hash string) bool {
	return list.has(o.tag, name, hash) || o.note != nil && (o.note[name] == hash || name == manifestName)
}

// originOf finds the origin of folder. A note counts only beside the program it was written for, so
// one from elsewhere is not one, or alone, as a stop just before the last file of all leaves it.
func (r *runner) originOf(list releases, folder string) origin {
	note := r.note(folder)
	program := filepath.Join(folder, program)
	hash, _, err := r.hashFile(program)
	if err != nil {
		if entries, err := os.ReadDir(folder); err != nil || len(entries) != 1 || exists(program) {
			note = nil
		}
		return origin{note: note}
	}
	if note[filepath.Base(program)] != hash {
		note = nil
	}
	return origin{tag: list.programs[hash], note: note}
}

// noteLine is one line of a note: the SHA-256 of a file, and its path below the folder.
var noteLine = regexp.MustCompile(`^([0-9a-f]{64})  (.+)$`)

// note is what install.sh wrote down that it put in folder, by path. It is nil if any line is not as
// the script writes it: somebody wrote in it, so it is theirs, and shows nothing.
func (r *runner) note(folder string) map[string]string {
	content, err := readPlain(filepath.Join(folder, manifestName))
	if err != nil {
		return nil
	}
	files := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		part := noteLine.FindStringSubmatch(line)
		if part == nil || !eligible(part[2]) {
			return nil
		}
		files[part[2]] = part[1]
	}
	return files
}

// sorted is what a program folder holds.
type sorted struct {
	files  map[string]string // path below the folder to the content it has, unchanged since Rolecall put it there
	dirs   []string          // folders below it that Rolecall made, each before what is in it
	others []string          // full paths of everything else
}

// sortOut parts folder into what Rolecall put there, as o shows, and what it did not. Nothing in
// it is a guess: what cannot be read is not Rolecall's.
func (r *runner) sortOut(list releases, folder string, o origin) sorted {
	found := sorted{files: map[string]string{}}
	if info, err := os.Lstat(folder); !exists(folder) {
		return found
	} else if err != nil || !info.IsDir() {
		found.others = []string{folder}
		return found
	}
	expected := parents(append(list.paths(o.tag), keys(o.note)...))
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(filepath.Join(folder, dir))
		if err != nil {
			found.others = append(found.others, filepath.Join(folder, dir))
			return
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name())
			if entry.IsDir() && slices.Contains(expected, name) {
				found.dirs = append(found.dirs, name)
				walk(name)
				continue
			}
			if entry.Type().IsRegular() {
				hash, _, err := r.hashFile(filepath.Join(folder, name))
				if err == nil && o.has(list, name, hash) {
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

// pythonCache reports whether path is a folder that Python made when it ran a script: a
// __pycache__ with nothing in it but compiled files.
func pythonCache(path string) bool {
	if info, err := os.Lstat(path); err != nil || !info.IsDir() || filepath.Base(path) != "__pycache__" {
		return false
	}
	entries, err := os.ReadDir(path)
	return err == nil && !slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".pyc")
	})
}

// clear removes what Rolecall put in folder, and the folder if nothing is then in it. It names what
// stays, and returns false when the work must stop.
func (x *removal) clear(folder string) bool {
	info, err := os.Lstat(folder)
	if err != nil {
		return true
	}
	var o origin
	if info.IsDir() {
		if empty(folder) {
			// An update needs the name. Nobody loses anything.
			return !x.update || x.removeFolder(folder)
		}
		if o = x.originOf(x.list, folder); !x.update {
			o.note = nil // the folder of a V1 without a window is not an old install
		}
	}
	if !o.known() {
		x.say("Kept: %s (it has no program that Rolecall put there)", show(folder))
		return true
	}
	found := x.sortOut(x.list, folder, o)
	inPlugin := func(name string) bool { return name == pluginDir || strings.HasPrefix(name, pluginDir+"/") }
	removed, pluginStays := false, false

	// take removes one thing in folder. A link below folder is the Owner's: what is behind it
	// is left alone. A link at folder or above stops everything.
	take := func(name string, flags int, check func(int, string) bool) bool {
		if !x.stillOld() {
			return false
		}
		target := filepath.Join(folder, name)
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
	files := func(wanted func(name string) bool) bool {
		for _, name := range keys(found.files) {
			if wanted(name) && !take(name, 0, holding(found.files[name])) {
				return false
			}
		}
		return true
	}
	last := func(name string) bool { return name == program || name == manifestName }
	done := files(func(name string) bool { return !last(name) && !inPlugin(name) })
	// What uses the Plugin is looked for once, just before it would go: a use that starts while its
	// files go is not seen. An update puts a new one there.
	if plugin := filepath.Join(folder, pluginDir); done && !x.update && exists(plugin) {
		x.searched = true
		if held := x.pluginUsers(x.readSettings(), folder); len(held.used)+len(held.unsure) != 0 {
			x.sayPluginStays(plugin, held)
			pluginStays = true
		}
	}
	if !pluginStays {
		done = done && files(inPlugin)
		for _, dir := range slices.Backward(found.dirs) { // the deepest first
			done = done && (!empty(filepath.Join(folder, dir)) || take(dir, atRemoveDir, isFolder))
		}
	}
	// The program goes after the rest, and the note after it, because they show whose it all is.
	done = done && files(func(name string) bool { return name == program })
	if done && !exists(filepath.Join(folder, program)) && folder == x.old {
		x.tellClients()
	}
	done = done && files(func(name string) bool { return name == manifestName }) &&
		(!empty(folder) || x.removeFolder(folder))

	if !exists(folder) {
		if !x.update {
			x.say("Removed: %s", show(folder))
		}
		return done
	}
	// A Plugin that stays was named as a whole.
	named := func(path string) bool { return pluginStays && within(path, filepath.Join(folder, pluginDir)) }
	if !done {
		if removed {
			x.say("Removed some of the older program in %s. Still there:", show(folder))
			for _, name := range keys(found.files) {
				if path := filepath.Join(folder, name); !named(path) && exists(path) {
					x.say("  %s", show(path))
				}
			}
		}
		return false
	}
	if removed {
		x.say("Removed the older program in %s. What is left stays, because Rolecall did not put it there, it was changed or it is still in use.", show(folder))
	}
	for _, path := range x.sortOut(x.list, folder, o).others {
		if !named(path) {
			x.sayKept(path)
		}
	}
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

// holding accepts a plain file that has this content.
func holding(want string) func(int, string) bool {
	return func(folder int, name string) bool {
		hash, _, err := hashAt(folder, name)
		return err == nil && hash == want
	}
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
