package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

const (
	dirMode  = 0o700
	fileMode = 0o600
)

var patchMu sync.Mutex

// Patch sets one top-level key in the config file at path. Comments, other lines and the
// key's trailing comment are kept; a missing key is added before the first table, and a
// missing file is created. value is a string, int or bool.
func Patch(path, key string, value any) error {
	patchMu.Lock()
	defer patchMu.Unlock()
	var lit string
	switch v := value.(type) {
	case string:
		// JSON strings use the same escapes as TOML basic strings. TOML
		// also requires DEL to be escaped.
		quoted, _ := json.Marshal(v)
		lit = strings.ReplaceAll(string(quoted), "\x7f", `\u007f`)
	case int:
		lit = strconv.Itoa(v)
	case bool:
		lit = strconv.FormatBool(v)
	default:
		return fmt.Errorf("config: cannot write %T", value)
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := strings.SplitAfter(string(b), "\n")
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
			lines[i] = m[1] + lit + valueTail(l[len(m[1]):])
			return write(path, lines)
		}
	}
	if insertAt > 0 && !strings.HasSuffix(lines[insertAt-1], "\n") {
		lines[insertAt-1] += "\n"
	}
	lines = append(lines[:insertAt], append([]string{key + " = " + lit + "\n"}, lines[insertAt:]...)...)
	return write(path, lines)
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
// kept, and so is the file's mode.
func write(path string, lines []string) error {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	// Before the file has anything in it. Rolecall looks again as it starts, and tells the Owner of a
	// failure: that is no reason not to save.
	_ = KeepPrivate(path)
	settings := filepath.Dir(path)
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	mode, err := writableMode(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone already once renamed
	if private.Windows != nil && filepath.Dir(path) != settings {
		_ = private.Windows.File(f.Name()) // the file linked to is in a folder that may be open to others
	}
	_, err = f.WriteString(strings.Join(lines, ""))
	if err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	// Best effort: the file is whole already; this makes the rename itself survive a power cut.
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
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
