package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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
// Its error names the approval file and how to repair it.
func ApproveEditor(path, editor string) error {
	name, digest := editorApproval(path, editor)
	// Read first: write keeps the file's mode, and an approval nobody can read is no use.
	_, err := os.ReadFile(name)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		err = write(name, digest)
	}
	if err == nil {
		return nil
	}
	return fmt.Errorf("Could not save the Editor approval in %s (%w).%s", name, err, approvalRepair(name, err))
}

// approvalRepair is what the Owner can do about a permission that stops the approval file at
// name from being saved, or "" for any other error.
func approvalRepair(name string, err error) string {
	if !errors.Is(err, fs.ErrPermission) {
		return ""
	}
	if runtime.GOOS == "windows" {
		return " Give your account full access to that file and its folder, then try again."
	}
	// The nearest folder there is, since a missing one could not be made in it.
	folder := filepath.Dir(name)
	for filepath.Dir(folder) != folder {
		if _, err := os.Stat(folder); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		folder = filepath.Dir(folder)
	}
	repair := "chmod u+rwX " + quoteForShell(folder)
	// The folder comes first, as it may hide the file. X leaves the file not executable.
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		repair += " " + quoteForShell(name)
	}
	return " In a terminal run " + repair + " and try again. If that is refused, another account owns them."
}

// quoteForShell is s as one word of a POSIX shell.
func quoteForShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
