//go:build linux

// What of the Owner's leads into the old program folder: settings, skill links, AI clients and
// running programs.

package oldinstall

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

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

// settings are the values of Rolecall's settings files, as Rolecall reads them. unsure names each
// file that it cannot read without an error.
type settings struct {
	workspaces, downloads, plugins map[string][]string // value to the files that set it
	unsure                         []string
}

// readSettings reads the settings file that Rolecall would, and the one it would without
// XDG_CONFIG_HOME, which an AI client may leave out.
func (r *runner) readSettings() settings {
	found := settings{workspaces: map[string][]string{}, downloads: map[string][]string{}, plugins: map[string][]string{}}
	files := []string{filepath.Join(r.home, ".config", program, "config.toml")}
	if dir := r.env.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		files = append(files, filepath.Join(dir, program, "config.toml"))
	}
	for _, file := range slices.Compact(files) {
		if !exists(file) {
			continue
		}
		// A pipe would keep the reader waiting for ever.
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			found.unsure = append(found.unsure, file)
			continue
		}
		held, err := config.LoadFile(file, r.home, "")
		if err != nil && !errors.Is(err, config.ErrNoWorkspace) {
			found.unsure = append(found.unsure, file)
			continue
		}
		for _, value := range []struct {
			into         map[string][]string
			text, source string
		}{
			{found.workspaces, held.Workspace, held.WorkspaceSource},
			{found.downloads, held.Downloads, held.DownloadsSource},
			{found.plugins, held.Plugin, held.PluginSource},
		} {
			if value.source == config.SourceConfig {
				value.into[value.text] = append(value.into[value.text], file)
			}
		}
	}
	return found
}

// clients are the files and skill folders in which AI clients name what they use: the Owner's own,
// and those of the project in each Workspace. Other projects are not searched.
func (r *runner) clients(found settings) (files, skills []string) {
	add := func(into *[]string, dir string, names ...string) {
		for _, name := range names {
			*into = append(*into, filepath.Join(dir, name))
		}
	}
	// moved are the usual folder and the one a variable names.
	moved := func(usual, variable, below string) []string {
		dirs := []string{filepath.Join(r.home, usual)}
		if dir := r.env.Getenv(variable); filepath.IsAbs(dir) {
			dirs = append(dirs, filepath.Join(dir, below))
		}
		return dirs
	}
	add(&files, r.home, ".claude.json", ".gemini/settings.json")
	add(&skills, r.home, ".agents/skills", ".gemini/skills")
	for _, dir := range moved(".claude", "CLAUDE_CONFIG_DIR", "") {
		add(&files, dir, ".claude.json", "settings.json", "settings.local.json", "plugins/known_marketplaces.json", "plugins/installed_plugins.json")
		add(&skills, dir, "skills")
	}
	for _, dir := range moved(".codex", "CODEX_HOME", "") {
		add(&files, dir, "config.toml")
		add(&skills, dir, "skills")
	}
	for _, dir := range moved(".config/opencode", "XDG_CONFIG_HOME", "opencode") {
		add(&files, dir, "opencode.json", "opencode.jsonc", "config.json")
		add(&skills, dir, "skills")
	}
	workspaces := []string{config.DefaultWorkspace(r.home)}
	for value := range found.workspaces {
		workspaces = append(workspaces, r.fromHome(value))
	}
	for _, dir := range workspaces {
		add(&files, dir, ".mcp.json", ".claude/settings.json", ".claude/settings.local.json", ".codex/config.toml",
			".gemini/settings.json", "opencode.json", "opencode.jsonc", ".opencode/opencode.json", ".opencode/opencode.jsonc")
		add(&skills, dir, ".claude/skills", ".agents/skills", ".codex/skills", ".gemini/skills", ".opencode/skills")
	}
	slices.Sort(files)
	slices.Sort(skills)
	return slices.Compact(files), slices.Compact(skills)
}

// users are what leads into a Plugin, and what may: it could not be read for certain.
type users struct{ used, unsure []string }

// pluginUsers names what leads into the Plugin of the program folder, and what may: a variable, a
// setting, a skill link or an AI client.
func (r *runner) pluginUsers(found settings, folder string) users {
	plugin := filepath.Join(folder, pluginDir)
	uses := func(value string) bool {
		// A setting of the whole program folder finds the Plugin in it too.
		return r.leadsInto(value, plugin) || value != "" && filepath.Clean(config.ExpandHome(r.home, value)) == folder
	}
	held := users{unsure: slices.Clone(found.unsure)}
	if uses(r.env.Getenv("ROLECALL_PLUGIN")) {
		held.used = append(held.used, "ROLECALL_PLUGIN")
	}
	for value, files := range found.plugins {
		if uses(value) {
			held.used = append(held.used, files...)
		}
	}
	files, skills := r.clients(found)
	look := search{runner: r, held: &held, plugin: resolve(plugin), seen: map[[2]uint64]bool{}, left: skillEntries}
	if info, err := os.Stat(plugin); err == nil {
		look.folder = info
	}
	for _, dir := range skills {
		look.in(dir, skillDepth)
	}
	for _, file := range files {
		if !exists(file) {
			continue
		}
		switch named, err := r.mentions(file, plugin); {
		case err != nil:
			held.unsure = append(held.unsure, file)
		case named:
			held.used = append(held.used, file)
		}
	}
	slices.Sort(held.used)
	slices.Sort(held.unsure)
	return users{slices.Compact(held.used), slices.Compact(held.unsure)}
}

// A skill folder is small. One that is deeper than skillDepth, or all of them together when they hold
// more than skillEntries, is not searched to its end, and then it is not known what it uses.
const (
	skillDepth   = 12
	skillEntries = 50_000
)

// nowhere reports whether err says that there is nothing at a path, and not that it is closed.
func nowhere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// search looks through skill folders, and through every link in them, for what leads into a Plugin.
type search struct {
	*runner
	held   *users
	plugin string      // the Plugin with its links followed
	folder os.FileInfo // the same as a folder, however it is reached
	seen   map[[2]uint64]bool
	left   int // how many more things are looked at
}

// in adds path, or what is below it, if it leads into the Plugin, and if that cannot be told.
func (s *search) in(path string, depth int) {
	if s.left--; s.left < 0 {
		if s.left == -1 {
			s.held.unsure = append(s.held.unsure, path)
		}
		return
	}
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if within(resolve(path), s.plugin) {
			s.held.used = append(s.held.used, path)
			return
		}
		info, err = os.Stat(path)
	}
	switch {
	case nowhere(err):
		return
	case err != nil:
		s.held.unsure = append(s.held.unsure, path)
		return
	case !info.IsDir():
		return
	case s.folder != nil && os.SameFile(info, s.folder):
		s.held.used = append(s.held.used, path)
		return
	}
	// Links can lead round in a circle, or to one folder twice.
	if at, ok := info.Sys().(*syscall.Stat_t); ok {
		id := [2]uint64{at.Dev, at.Ino}
		if s.seen[id] {
			return
		}
		s.seen[id] = true
	}
	entries, err := os.ReadDir(path)
	if err != nil || depth == 0 && len(entries) != 0 {
		s.held.unsure = append(s.held.unsure, path)
		return
	}
	for _, entry := range entries {
		s.in(filepath.Join(path, entry.Name()), depth-1)
	}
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

// running reports whether a program in one of folders is running, by its path or, started through
// another name, by the file itself. The system names the program of each process of this user.
func running(folders []string) (bool, error) {
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return false, err
	}
	var programs []os.FileInfo
	for _, folder := range folders {
		if info, err := os.Lstat(filepath.Join(folder, program)); err == nil {
			programs = append(programs, info)
		}
	}
	for _, process := range processes {
		exe := filepath.Join("/proc", process.Name(), "exe")
		target, err := os.Readlink(exe)
		if err != nil {
			continue // not a process, or not one of this user
		}
		target = strings.TrimSuffix(target, " (deleted)")
		if slices.ContainsFunc(folders, func(folder string) bool { return within(target, resolve(folder)) }) {
			return true, nil
		}
		file, err := os.Stat(exe)
		if err == nil && slices.ContainsFunc(programs, func(info os.FileInfo) bool { return os.SameFile(info, file) }) {
			return true, nil
		}
	}
	return false, nil
}
