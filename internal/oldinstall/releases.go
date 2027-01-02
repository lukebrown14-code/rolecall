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

// eligible reports whether a release can hold a file at path in its folder. Whatever a list says,
// nothing else is ever deleted, and never settings, a database, a Workspace or a backup of one.
func eligible(path string) bool {
	parts := strings.Split(path, "/")
	mine := func(part string) bool {
		return part == "config.toml" || part == "workspace.json" || strings.Contains(part, ".sqlite") || strings.HasPrefix(part, "workspace-backup")
	}
	if !plainPath(path) || slices.ContainsFunc(parts, mine) {
		return false
	}
	if len(parts) == 1 {
		return slices.Contains([]string{program, "LICENSE", "README.md", appID + ".desktop", appID + ".svg", listName, manifestName}, path)
	}
	if parts[0] != pluginDir {
		return false
	}
	if len(parts) == len([]string{pluginDir, "file"}) {
		return slices.Contains([]string{"README.md", "gazetteer.json", "writing-rules.md"}, parts[1])
	}
	return slices.Contains([]string{".claude-plugin", "scripts", "skills", "styles", "templates"}, parts[1])
}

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
		if part == nil || !eligible(part[3]) {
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
	return keys(list.files[tag])
}

// keys are the names that held has, in order.
func keys[V any](held map[string]V) []string { return slices.Sorted(maps.Keys(held)) }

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

// execValues are what the script can write after Exec= for command. A path with a space or a
// reserved character is quoted, and passed through awk -v, which reads the escapes: mawk keeps one
// that it does not know, gawk and busybox drop its backslash.
func execValues(command string) []string {
	if !strings.ContainsAny(command, " \t\n\v\f\r\"'\\$") {
		return []string{command}
	}
	escaped := `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`, "$", `\$`, "`", "\\`").Replace(command) + `"`
	return []string{
		strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(escaped),
		strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, "$", "\\`", "`").Replace(escaped),
	}
}
