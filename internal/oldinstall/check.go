//go:build linux

// The build without a window installs in the home folder, and an update replaces its program
// folder, command and launcher. This refuses the update if that would delete something of the
// Owner's. It changes nothing.

package oldinstall

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// check returns 1, and names each file, if the update would delete a file that Rolecall did not
// put there or that was changed. Nothing in it is a guess: what cannot be read is not Rolecall's.
func (r *runner) check() int {
	prefix := r.env.Getenv("ROLECALL_PREFIX")
	if prefix == "" {
		prefix = r.env.Getenv("HOME") + "/.local"
	}
	prefix, err := filepath.Abs(prefix)
	if err != nil {
		_, _ = fmt.Fprintf(r.env.Err, "rolecall install: %v\nNothing was changed.\n", err)
		return 1
	}
	list, err := loadReleases(filepath.Join(filepath.Dir(resolve(r.env.Executable)), listName))
	if err != nil {
		_, _ = fmt.Fprintf(r.env.Err, "rolecall install: the list of released files in the new release cannot be used: %v\nNothing was changed.\n", err)
		return 1
	}
	p := placesIn(prefix)
	var mine []string
	for _, folder := range p.folders() {
		mine = append(mine, r.ownersIn(list, folder)...)
	}
	// The command is replaced, so it may only be the link this script makes.
	if exists(p.command) {
		target, err := os.Readlink(p.command)
		if err != nil || !filepath.IsAbs(target) || filepath.Base(target) != program || resolve(filepath.Dir(target)) != resolve(p.old) {
			mine = append(mine, p.command)
		}
	}
	mine = append(mine, changedAssets(p)...)
	if len(mine) == 0 {
		return 0
	}
	slices.Sort(mine)
	_, _ = fmt.Fprintln(r.env.Err, "rolecall install: an update would delete or replace these, which Rolecall did not put there or which were changed:")
	for _, path := range mine {
		_, _ = fmt.Fprintf(r.env.Err, "  %s\n", show(path))
	}
	_, _ = fmt.Fprintln(r.env.Err, "Nothing was changed. Move them somewhere else, then run this again.")
	return 1
}

// ownersIn names what in a program folder is not as a release or an earlier install left it.
func (r *runner) ownersIn(list releases, folder string) []string {
	info, err := os.Lstat(folder)
	switch {
	case err != nil && !exists(folder):
		return nil
	case err != nil || !info.IsDir():
		return []string{folder}
	}
	// A link on the way here, such as a share folder on another disk, is where Rolecall installs.
	real := filepath.Join(resolve(filepath.Dir(folder)), filepath.Base(folder))
	tag := r.releaseOf(list, real)
	installed := r.manifest(real)
	var mine []string
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(filepath.Join(real, dir))
		if err != nil {
			mine = append(mine, filepath.Join(folder, dir))
			return
		}
		for _, entry := range entries {
			name := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				walk(name)
				continue
			}
			if entry.Type()&fs.ModeType == 0 {
				hash, _, err := r.hashFile(filepath.Join(real, name))
				ours := installed[name] == hash || list.has(tag, name, hash) || name == manifestName && installed != nil
				if err == nil && ours {
					continue
				}
			}
			mine = append(mine, filepath.Join(folder, name))
		}
	}
	walk("")
	return mine
}

// manifest is what install.sh put in folder, by path, or nil. It counts only with the program it
// was written for, so a file of that name from elsewhere is not one.
func (r *runner) manifest(folder string) map[string]string {
	content, err := readPlain(filepath.Join(folder, manifestName))
	if err != nil {
		return nil
	}
	files := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		hash, name, ok := strings.Cut(line, "  ")
		if !ok || !plainPath(name) {
			return nil
		}
		files[name] = hash
	}
	if hash, _, err := r.hashFile(filepath.Join(folder, program)); err != nil || files[program] != hash {
		return nil
	}
	return files
}

// changedAssets names a launcher or icon that the update would take away although the Owner made
// it theirs. install.sh removes a launcher that differs from the release's only in its Exec line,
// and an icon that is the release's.
func changedAssets(p places) []string {
	from := p.old
	if !exists(from) {
		from = p.previous
	}
	withoutExec := func(content []byte) []byte {
		lines := bytes.Split(bytes.TrimRight(content, "\n"), []byte("\n"))
		return bytes.Join(slices.DeleteFunc(lines, func(line []byte) bool { return bytes.HasPrefix(line, []byte("Exec=")) }), []byte("\n"))
	}
	isLink := func(path string) bool {
		info, err := os.Lstat(path)
		return err == nil && info.Mode()&fs.ModeSymlink != 0
	}
	var mine []string
	entry, err := readPlain(p.entry)
	released, releasedErr := readPlain(filepath.Join(from, appID+".desktop"))
	if err == nil && releasedErr == nil && bytes.Equal(withoutExec(entry), withoutExec(released)) {
		_, execs := launcherHash(string(entry))
		if isLink(p.entry) || len(execs) != 1 || !execLine(execs[0], p.command) {
			mine = append(mine, p.entry)
		}
	}
	icon, err := readPlain(p.icon)
	released, releasedErr = readPlain(filepath.Join(from, appID+".svg"))
	if err == nil && releasedErr == nil && bytes.Equal(icon, released) && isLink(p.icon) {
		mine = append(mine, p.icon)
	}
	return mine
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
