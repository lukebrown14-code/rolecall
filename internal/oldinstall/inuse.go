//go:build linux

// What of the Owner's leads into the old program folder: settings, skill links, AI clients and
// running programs.

package oldinstall

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

// leadsInto reports whether the path value, as a setting or a link writes it, is folder or is in
// it: as written, or once links are followed. A value that is not a full path may be meant from
// the home folder or from here, so both count.
func (r *runner) leadsInto(value, folder string) bool {
	if value == "" {
		return false
	}
	value = config.ExpandHome(r.home, value)
	from := []string{value}
	if !filepath.IsAbs(value) {
		from = []string{r.home + "/" + value}
		if here, err := os.Getwd(); err == nil {
			from = append(from, here+"/"+value)
		}
	}
	real := resolve(folder)
	return slices.ContainsFunc(from, func(path string) bool {
		return within(filepath.Clean(path), folder) || within(resolve(path), real)
	})
}

// settings are the values of Rolecall's settings files. Keys are read in any case, as Rolecall
// reads them. unsure names each file that could not be read for certain.
type settings struct {
	workspaces, downloads, plugins map[string][]string // value to the files that set it
	unsure                         []string
}

func (r *runner) readSettings() settings {
	found := settings{workspaces: map[string][]string{}, downloads: map[string][]string{}, plugins: map[string][]string{}}
	var files []string
	if dir := r.env.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		files = append(files, filepath.Join(dir, program, "config.toml"))
	}
	files = append(files, filepath.Join(r.home, ".config", program, "config.toml"))
	for _, file := range slices.Compact(files) {
		if !exists(file) {
			continue
		}
		var held map[string]any
		content, err := readPlain(file)
		if err == nil {
			err = toml.Unmarshal(content, &held)
		}
		if err != nil {
			found.unsure = append(found.unsure, file)
			continue
		}
		for key, value := range held {
			var into map[string][]string
			switch strings.ToLower(key) {
			case "workspace":
				into = found.workspaces
			case "downloads":
				into = found.downloads
			case "plugin":
				into = found.plugins
			default:
				continue
			}
			text, ok := value.(string)
			if !ok {
				found.unsure = append(found.unsure, file)
				continue
			}
			into[text] = append(into[text], file)
		}
	}
	return found
}

// skillDepth is how far into a skill folder a link is looked for.
const skillDepth = 3

// pluginUsers names what leads into the Plugin of the program folder: a variable, a setting, a
// skill link or an AI client, or a file that could not be read for certain.
func (r *runner) pluginUsers(found settings, folder string) []string {
	plugin := filepath.Join(folder, "plugin")
	if !exists(plugin) {
		return nil
	}
	uses := func(value string) bool {
		// A setting of the whole program folder finds the Plugin in it too.
		return r.leadsInto(value, plugin) || value != "" && filepath.Clean(config.ExpandHome(r.home, value)) == folder
	}
	var users []string
	if uses(r.env.Getenv("ROLECALL_PLUGIN")) {
		users = append(users, "ROLECALL_PLUGIN")
	}
	for value, files := range found.plugins {
		if uses(value) {
			users = append(users, files...)
		}
	}
	for _, file := range found.unsure {
		users = append(users, file+" (it could not be read for certain)")
	}
	slices.Sort(users)
	users = slices.Compact(users)

	claude := []string{filepath.Join(r.home, ".claude")}
	codex := []string{filepath.Join(r.home, ".codex")}
	if dir := r.env.Getenv("CLAUDE_CONFIG_DIR"); filepath.IsAbs(dir) {
		claude = append(claude, dir)
	}
	if dir := r.env.Getenv("CODEX_HOME"); filepath.IsAbs(dir) {
		codex = append(codex, dir)
	}
	opencode := []string{filepath.Join(r.home, ".config", "opencode")}
	if dir := r.env.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		opencode = append(opencode, filepath.Join(dir, "opencode"))
	}

	skills := []string{filepath.Join(r.home, ".agents", "skills"), filepath.Join(r.home, ".gemini", "skills")}
	for _, dir := range slices.Concat(claude, codex, opencode) {
		skills = append(skills, filepath.Join(dir, "skills"))
	}
	for _, dir := range skills {
		users = append(users, r.linksInto(dir, plugin, skillDepth)...)
	}

	files := []string{filepath.Join(r.home, ".claude.json"), filepath.Join(r.home, ".gemini", "settings.json")}
	for _, dir := range claude {
		for _, name := range []string{".claude.json", "settings.json", "settings.local.json", "plugins/known_marketplaces.json", "plugins/installed_plugins.json"} {
			files = append(files, filepath.Join(dir, name))
		}
	}
	for _, dir := range codex {
		files = append(files, filepath.Join(dir, "config.toml"))
	}
	for _, dir := range opencode {
		files = append(files, filepath.Join(dir, "opencode.json"), filepath.Join(dir, "opencode.jsonc"), filepath.Join(dir, "config.json"))
	}
	slices.Sort(files)
	for _, file := range slices.Compact(files) {
		if !exists(file) {
			continue
		}
		used, err := r.mentions(file, plugin)
		switch {
		case err != nil:
			users = append(users, file+" (it could not be read for certain)")
		case used:
			users = append(users, file)
		}
	}
	return users
}

// linksInto names path, and what is in it, if it is a link that leads into plugin. Only the
// skills folder itself is followed elsewhere; below it, only plain folders are looked in.
func (r *runner) linksInto(path, plugin string, depth int) []string {
	unsure := []string{path + " (it could not be read for certain)"}
	info, err := os.Lstat(path)
	if err != nil {
		if exists(path) {
			return unsure
		}
		return nil
	}
	linked := info.Mode()&fs.ModeSymlink != 0
	if linked && within(resolve(path), resolve(plugin)) {
		return []string{path}
	}
	if linked && depth == skillDepth {
		if info, err = os.Stat(path); err != nil {
			return nil // it leads nowhere
		}
	}
	if !info.IsDir() || depth == 0 {
		return nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return unsure
	}
	var users []string
	for _, entry := range entries {
		users = append(users, r.linksInto(filepath.Join(path, entry.Name()), plugin, depth-1)...)
	}
	return users
}

// mentions reports whether the settings file of an AI client names a path that leads into
// plugin, however it is written there.
func (r *runner) mentions(file, plugin string) (bool, error) {
	content, err := readPlain(file)
	if err != nil {
		return false, err
	}
	// The path in full, and as written from the home folder, such as ~/.local/...
	needles := []string{plugin, resolve(plugin)}
	if rest, ok := strings.CutPrefix(plugin, r.home+"/"); ok {
		needles = append(needles, "/"+rest)
	}
	named := func(text string) bool {
		if slices.ContainsFunc(needles, func(needle string) bool { return strings.Contains(text, needle) }) {
			return true
		}
		pathLike := strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~/")
		return pathLike && len(text) < maxPathText && r.leadsInto(text, plugin)
	}
	if named(strings.ReplaceAll(string(content), `\/`, "/")) {
		return true, nil
	}
	if len(strings.TrimSpace(string(content))) == 0 {
		return false, nil
	}
	var held any
	if strings.HasSuffix(file, ".toml") {
		var table map[string]any
		err = toml.Unmarshal(content, &table)
		held = table
	} else {
		err = json.Unmarshal(plainJSON(content), &held)
	}
	if err != nil {
		return false, err
	}
	return anyText(held, named), nil
}

// maxPathText is longer than any path, so longer text is not looked up on disk.
const maxPathText = 4096

// anyText reports whether match accepts any key or string in a decoded settings file.
func anyText(held any, match func(string) bool) bool {
	switch held := held.(type) {
	case string:
		return match(held)
	case []any:
		return slices.ContainsFunc(held, func(value any) bool { return anyText(value, match) })
	case map[string]any:
		for key, value := range held {
			if match(key) || anyText(value, match) {
				return true
			}
		}
	}
	return false
}

var (
	// A string, or a comment, whichever starts first.
	jsonComment = regexp.MustCompile(`"(?:\\.|[^"\\])*"|//[^\n]*|/\*(?s:.*?)\*/`)
	// A string, or a comma before a closing bracket.
	jsonTrailingComma = regexp.MustCompile(`"(?:\\.|[^"\\])*"|,\s*[}\]]`)
)

// plainJSON drops the comments and trailing commas that .jsonc files may have.
func plainJSON(content []byte) []byte {
	content = jsonComment.ReplaceAllFunc(content, func(found []byte) []byte {
		if found[0] == '"' {
			return found
		}
		return []byte(" ")
	})
	return jsonTrailingComma.ReplaceAllFunc(content, func(found []byte) []byte {
		if found[0] == '"' {
			return found
		}
		return found[1:]
	})
}

// running reports whether a program in one of folders is running. The system names the program
// of each process of this user.
func running(folders []string) (bool, error) {
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return false, err
	}
	for _, process := range processes {
		target, err := os.Readlink(filepath.Join("/proc", process.Name(), "exe"))
		if err != nil {
			continue // not a process, or not one of this user
		}
		target = strings.TrimSuffix(target, " (deleted)")
		if slices.ContainsFunc(folders, func(folder string) bool { return within(target, resolve(folder)) }) {
			return true, nil
		}
	}
	return false, nil
}
