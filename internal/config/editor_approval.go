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

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// EditorPrompt quotes the whole command, including escapes, bidi marks and line breaks.
func EditorPrompt(editor string) string {
	quoted := strconv.QuoteToASCII(editor)
	if strings.Contains(quoted, "  ") {
		return strings.ReplaceAll(quoted, " ", `\x20`)
	}
	return quoted
}

// Keep one fingerprint beside config.toml, outside the settings that pages,
// Undo and MCP can write. Never include command arguments in the file.
func editorApproval(path, editor string) (string, string) {
	return filepath.Join(filepath.Dir(path), ".editor-approval"), fmt.Sprintf("%x\n", sha256.Sum256([]byte(editor)))
}

func EditorApproved(path, editor string) bool {
	name, want := editorApproval(path, editor)
	return readApproval(name, want) == nil
}

var errApprovalRead = errors.New("could not read back the approval")

func readApproval(name, want string) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("%w: %w", errApprovalRead, err)
	}
	if string(data) != want {
		return errors.New("the approval read back did not match")
	}
	return nil
}

// ApproveEditor replaces the previous approval only after a complete write.
// exposed reports a privacy warning separately from a failed save.
func ApproveEditor(path, editor string) (exposed, err error) {
	name, digest := editorApproval(path, editor)
	exposed, err = saveApproval(name, digest)
	if err != nil {
		return nil, fmt.Errorf("Could not save the Editor approval in %s (%w).%s", name, err, approvalRepair(name, err))
	}
	return exposed, nil
}

func saveApproval(name, digest string) (exposed, err error) {
	dir := filepath.Dir(name)
	if err := makeDir(dir); err != nil {
		return nil, err
	}
	f, exposed, err := private.CreateTemp(dir, ".editor-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(digest)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return nil, err
	}
	// Rename replaces the old permissions too. Check the new file before giving
	// up the last readable approval, then check what the next launch will see.
	if err := readApproval(f.Name(), digest); err != nil {
		return nil, err
	}
	if err := os.Rename(f.Name(), name); err != nil {
		return nil, err
	}
	return exposed, readApproval(name, digest)
}

func approvalRepair(name string, err error) string {
	if info, statErr := os.Lstat(name); statErr == nil && info.IsDir() {
		return " A folder is in the way. Rename that folder and try again."
	}
	if !errors.Is(err, fs.ErrPermission) {
		return ""
	}
	if runtime.GOOS == "windows" {
		return " Give your account full access to that file and its folder, then try again."
	}
	if errors.Is(err, errApprovalRead) {
		return " Give your account permission to read new files in that folder, then try again."
	}
	// Replacing a file needs access to its folder. If that folder could not
	// be created, name the nearest one that exists.
	folder := filepath.Dir(name)
	for filepath.Dir(folder) != folder {
		if _, err := os.Stat(folder); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		folder = filepath.Dir(folder)
	}
	return " In a terminal run chmod u+rwX " + quoteForShell(folder) + " and try again. If that is refused, another account owns it."
}

// quoteForShell is s as one word of a POSIX shell.
func quoteForShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
