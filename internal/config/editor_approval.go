package config

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// EditorPrompt quotes the whole command, including escapes, bidi marks and line breaks.
func EditorPrompt(editor string) string {
	quoted := strconv.QuoteToASCII(editor)
	if strings.Contains(quoted, "  ") {
		return strings.ReplaceAll(quoted, " ", `\x20`)
	}
	return quoted
}

// editorApproval is the approval file for the config.toml at path, and what it holds once
// editor is approved. It is one fingerprint kept beside config.toml, outside the settings that
// pages, Undo and MCP can write. It never holds command arguments.
func editorApproval(path, editor string) (name, digest string) {
	return filepath.Join(filepath.Dir(path), ".editor-approval"), fmt.Sprintf("%x\n", sha256.Sum256([]byte(editor)))
}

// EditorApproved reports whether the Owner approved exactly this Editor command. An approval
// that cannot be read is no approval.
func EditorApproved(path, editor string) bool {
	name, want := editorApproval(path, editor)
	data, err := os.ReadFile(name)
	return err == nil && string(data) == want
}

// ApproveEditor remembers editor in place of the previous approval, only after a complete write.
func ApproveEditor(path, editor string) error {
	name, digest := editorApproval(path, editor)
	return write(name, digest)
}
