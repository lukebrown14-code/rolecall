package tracker

import (
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

// EditorExecutable returns the name to look up for an Editor preference.
func EditorExecutable(editor string) string { return config.CommandName(editor) }

func editorBase(editor string) string {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(editor)), ".exe")
	if name == "vscodium" {
		return "codium"
	}
	return name
}

func editFile(editor, path string, line int) Command {
	args := config.EditorArgs(editor)
	if len(args) == 0 {
		return Command{}
	}
	before, after := editorLineArgs(args[0], line)
	args = append(args, strings.Fields(before)...)
	args = append(args, path+after)
	return Command{Name: args[0], Args: args[1:]}
}
