package tracker_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func TestWindowsEditorLaunchPassesDocumentAsOneArgument(t *testing.T) {
	tools := testenv.FakeWindowsBuildTools(t)
	t.Setenv("PATHEXT", ".CMD;.BAT")
	editor := tools.ToolPath("pandoc")
	file := filepath.Join(t.TempDir(), "Résumé 履歴書 & notes.md")
	actionWrite(t, file, "A fictional document.")
	if err := tracker.EditFile(`"`+editor+`" --profile "Work profile"`, file, 0).Cmd().Run(); err != nil {
		t.Fatal(err)
	}
	if got := tools.Args("pandoc"); !slices.Equal(got, []string{"--profile", "Work profile", file}) {
		t.Fatalf("editor received %q", got)
	}
}
