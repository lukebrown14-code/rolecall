package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/pelletier/go-toml/v2"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

const (
	dirMode  = 0o700
	fileMode = 0o600
)

var patchMu sync.Mutex

// Patch sets one top-level key in the config file at path. Comments, other lines and the
// key's trailing comment are kept; a missing key is added before the first table, and a
// missing file is created. value is a string, int or bool. exposed is Saved's.
func Patch(path, key string, value any) (exposed, err error) {
	saved, err := Edit(path, func(map[string]any) (map[string]any, error) { return map[string]any{key: value}, nil })
	return saved.Exposed, err
}

// Saved is what an Edit did.
type Saved struct {
	// Was and Left are what the file held before and after.
	Was, Left map[string]any
	// Exposed is why others may read the settings, or nil. It is a private.Moment for one that is
	// over. They are saved all the same.
	Exposed error
}

// Edit is Patch for a change that depends on what the file holds. edit is given that and
// returns the keys to set, nil to take one away. No other write through this package in this
// process can come in between; another process or a hand editor writing in that instant can
// still be overwritten.
func Edit(path string, edit func(held map[string]any) (map[string]any, error)) (Saved, error) {
	var was, left map[string]any
	patchMu.Lock()
	defer patchMu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Saved{}, err
	}
	if err := toml.Unmarshal(b, &was); err != nil {
		return Saved{}, fileError(path, err)
	}
	changes, err := edit(was)
	if err != nil {
		return Saved{}, err
	}
	text := string(b)
	for _, key := range slices.Sorted(maps.Keys(changes)) {
		if text, err = patch(text, key, changes[key]); err != nil {
			return Saved{}, err
		}
	}
	// patch follows a value on one line only, and can take a line inside a longer string for a
	// key. A string that is not UTF-8 has no TOML form.
	err = toml.Unmarshal([]byte(text), &left)
	others := func(values map[string]any) map[string]any {
		out := map[string]any{}
		maps.Copy(out, values)
		maps.DeleteFunc(out, func(key string, _ any) bool { _, changed := changes[key]; return changed })
		return out
	}
	// Compared as text, since nan is a TOML value that never equals itself.
	kept := fmt.Sprintf("%#v", others(was)) == fmt.Sprintf("%#v", others(left))
	for key, value := range changes {
		if err != nil || !kept || fmt.Sprint(left[key]) != fmt.Sprint(value) {
			return Saved{}, fmt.Errorf("%s cannot be changed safely in %s, so nothing was saved; change it there by hand", key, filepath.Base(path))
		}
	}
	if text == string(b) {
		return Saved{Was: was, Left: left}, nil
	}
	exposed, err := write(path, text)
	return Saved{Was: was, Left: left, Exposed: exposed}, err
}

// quoted is v as a TOML string on one line.
func quoted(v string) string {
	var out strings.Builder
	for _, r := range v {
		switch {
		case r == '"' || r == '\\':
			out.WriteString(`\` + string(r))
		case r == '\n':
			out.WriteString(`\n`)
		case unicode.IsControl(r):
			fmt.Fprintf(&out, `\u%04X`, r)
		default:
			out.WriteRune(r)
		}
	}
	return `"` + out.String() + `"`
}

// patch is text with key set to value, or without key for nil.
func patch(text, key string, value any) (string, error) {
	var lit string
	switch v := value.(type) {
	case nil:
	case string:
		lit = quoted(v)
	case int:
		lit = strconv.Itoa(v)
	case int64:
		lit = strconv.FormatInt(v, 10)
	case bool:
		lit = strconv.FormatBool(v)
	default:
		return "", fmt.Errorf("config: cannot write %T", value)
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	keyLine := regexp.MustCompile(`^(\s*` + regexp.QuoteMeta(key) + `\s*=\s*)`)
	insertAt := len(lines)
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "[") {
			insertAt = i
			break
		}
		if m := keyLine.FindStringSubmatch(l); m != nil {
			tail := valueTail(l[len(m[1]):])
			if lines[i] = m[1] + lit + tail; value == nil {
				// A comment beside the value is somebody's, so it stays.
				if lines[i] = strings.TrimLeft(tail, " \t"); strings.TrimSpace(tail) == "" {
					lines[i] = ""
				}
			}
			return strings.Join(lines, ""), nil
		}
	}
	if value == nil {
		return text, nil
	}
	if insertAt > 0 && !strings.HasSuffix(lines[insertAt-1], "\n") {
		lines[insertAt-1] += "\n"
	}
	lines = append(lines[:insertAt], append([]string{key + " = " + lit + "\n"}, lines[insertAt:]...)...)
	return strings.Join(lines, ""), nil
}

// valueTail is what follows a value on its line: the spacing, trailing comment and newline.
func valueTail(rest string) string {
	i := 0
	if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
		q := rest[0]
		for i = 1; i < len(rest) && rest[i] != q; i++ {
			if q == '"' && rest[i] == '\\' {
				i++
			}
		}
		i++
	} else {
		for i < len(rest) && rest[i] != '#' && rest[i] != '\n' {
			i++
		}
		for i > 0 && rest[i-1] == ' ' {
			i--
		}
	}
	return rest[min(i, len(rest)):]
}

// write saves the file whole: the text goes to a temporary file beside it, which then takes
// its place, so a crash leaves either the old file or the new one. A link is followed and
// kept, and so is the file's mode. exposed is Saved's.
func write(path, text string) (exposed, err error) {
	if err := makeDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	before := KeepPrivate(path)
	settings := path
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	mode, err := writableMode(path)
	if err != nil {
		return nil, err
	}
	// Private from the start, as a link may lead to a folder that others can read.
	f, during, err := private.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone already once renamed
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return nil, err
	}
	// Best effort: the file is whole already; this makes the rename itself survive a power cut.
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	if after := KeepPrivate(settings); after != nil {
		return after, nil
	}
	if passed := errors.Join(before, during); passed != nil {
		return private.Moment{Err: passed}, nil
	}
	return nil, nil
}

// writableMode is the mode to save path with: its own, or fileMode for a new file. A file
// that may not be written is an error, as a rename would replace it regardless.
func writableMode(path string) (os.FileMode, error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return fileMode, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}
