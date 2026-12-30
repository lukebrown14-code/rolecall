package doctor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsDoctorReportsTheEXEsTheBuildWillUse(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Tool executables")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("PATHEXT", ".CMD;.BAT")
	for _, name := range []string{"typst.exe", "pandoc.exe", "editor.exe", "pandoc.cmd"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	editor := filepath.Join(dir, "editor.exe")
	report := CheckSetup(Setup{Editor: `"` + editor + `" --wait`}, nil)
	for _, check := range report.Checks {
		switch check.Name {
		case "pandoc", "typst":
			if want := filepath.Join(dir, check.Name+".exe"); !check.Found || check.Detail != want {
				t.Errorf("%s = %+v, want %s", check.Name, check, want)
			}
		case "Editor":
			if !check.Found || check.Detail != editor {
				t.Errorf("Editor = %+v, want %s", check, editor)
			}
		}
	}
}
