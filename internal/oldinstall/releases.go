//go:build linux

package oldinstall

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// releases is the list of released files: release, path, and each content a file there had. A
// release has one for each of its archives.
type releases struct {
	files    map[string]map[string]map[string]bool
	programs map[string]string // content of a program, to its release
}

var releasedLine = regexp.MustCompile(`^([0-9a-f]{64})  (v[0-9]+\.[0-9]+\.[0-9]+)/(.+)$`)

// plainPath reports whether path names something below the folder it is joined to.
func plainPath(path string) bool { return filepath.IsLocal(path) && filepath.Clean(path) == path }

// loadReleases reads a list. One line that is not as it should be and none of it is trusted.
func loadReleases(path string) (releases, error) {
	list := releases{files: map[string]map[string]map[string]bool{}, programs: map[string]string{}}
	content, err := os.ReadFile(path)
	if err != nil {
		return list, err
	}
	twice := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		part := releasedLine.FindStringSubmatch(line)
		if part == nil || !plainPath(part[3]) {
			return list, fmt.Errorf("%s is damaged", path)
		}
		hash, tag, file := part[1], part[2], part[3]
		if list.files[tag] == nil {
			list.files[tag] = map[string]map[string]bool{}
		}
		if list.files[tag][file] == nil {
			list.files[tag][file] = map[string]bool{}
		}
		list.files[tag][file][hash] = true
		if file == program {
			if other, ok := list.programs[hash]; ok && other != tag {
				twice[hash] = true
			}
			list.programs[hash] = tag
		}
	}
	// A program that two releases had does not say which one it is.
	for hash := range twice {
		delete(list.programs, hash)
	}
	if len(list.programs) == 0 {
		return list, errors.New(path + " lists no program")
	}
	return list, nil
}

// releaseOf is the release that the program in folder belongs to, or "".
func (r *runner) releaseOf(list releases, folder string) string {
	hash, _, err := r.hashFile(filepath.Join(folder, program))
	if err != nil {
		return ""
	}
	return list.programs[hash]
}

// paths are the files of a release, in a fixed order.
func (list releases) paths(tag string) []string {
	return slices.Sorted(maps.Keys(list.files[tag]))
}

// has reports whether release tag had this content at path.
func (list releases) has(tag, path, hash string) bool { return list.files[tag][path][hash] }

// launcherHash is the content of the launcher with its Exec line as the release had it, and the
// number of Exec lines. The script that installed it wrote that line anew.
func launcherHash(entry string) (hash string, execs []string) {
	lines := strings.Split(entry, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "Exec=") {
			execs = append(execs, line)
			lines[i] = "Exec=" + program
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(lines, "\n")))), execs
}

// execLine reports whether line is the Exec line that the script writes for command. A path with
// a space or a reserved character is quoted. The script passes it through awk -v, which takes
// backslashes away, and not the same ones on every system, so they do not count.
func execLine(line, command string) bool {
	if strings.ContainsAny(command, " \t\n\v\f\r\"'\\$") {
		command = `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`, "$", `\$`, "`", "\\`").Replace(command) + `"`
	}
	bare := strings.NewReplacer(`\`, "")
	return bare.Replace(line) == bare.Replace("Exec="+command)
}
