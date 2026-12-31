package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// EditorPrompt quotes the whole command, including escapes, bidi marks and line breaks.
func EditorPrompt(editor string) string { return strconv.QuoteToASCII(editor) }

// Keep one fingerprint beside config.toml, outside the settings that pages,
// Undo and MCP can write. Never include command arguments in the file.
func editorApproval(path, editor string) (string, string) {
	return filepath.Join(filepath.Dir(path), ".editor-approval"), fmt.Sprintf("%x\n", sha256.Sum256([]byte(editor)))
}

func EditorApproved(path, editor string) bool {
	name, want := editorApproval(path, editor)
	data, err := os.ReadFile(name)
	return err == nil && string(data) == want
}

// ApproveEditor replaces the previous approval only after a complete private write.
func ApproveEditor(path, editor string) error {
	name, digest := editorApproval(path, editor)
	dir := filepath.Dir(name)
	if err := makeDir(dir); err != nil {
		return err
	}
	f, exposed, err := private.CreateTemp(dir, ".editor-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(digest)
	if err = errors.Join(exposed, err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}
