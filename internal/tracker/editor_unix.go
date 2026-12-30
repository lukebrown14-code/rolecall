//go:build !windows

package tracker

import "path/filepath"

// EditorExecutable returns the name to look up for an Editor preference.
func EditorExecutable(editor string) string { return FirstShellWord(editor) }

func editorBase(editor string) string { return filepath.Base(editor) }

func editFile(editor, path string, line int) Command {
	before, after := editorLineArgs(EditorExecutable(editor), line)
	return Command{Name: actionShell, Args: []string{"-c", "exec " + editor + before + " \"$1\"" + after, "rolecall-editor", path}}
}
