package tracker_test

import (
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func TestWindowsEditorKeepsBackslashesAndQuotedArguments(t *testing.T) {
	t.Parallel()
	const editor = `C:\Program Files\Editor\Code.exe`
	const file = `D:\Résumé 履歴書 & notes\fit.md`
	got := tracker.EditFile(`"`+editor+`" --profile "Work profile"`, file, 7)
	if got.Name != editor || !slices.Equal(got.Args, []string{"--profile", "Work profile", "-g", file + ":7"}) {
		t.Fatalf("editor command = %+v", got)
	}
	if got := tracker.EditFile(`cmd.exe /c editor.cmd`, file, 0); got.Name != "" {
		t.Fatalf("command interpreter accepted as an editor: %+v", got)
	}
	if !tracker.TerminalEditor(`"C:\Program Files\Vim\VIM.EXE" --clean`) {
		t.Fatal("Vim was treated as a graphical editor")
	}
}
