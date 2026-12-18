package doctor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakePlugin is a Plugin folder; doctor only needs it to be set.
func fakePlugin(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// brokenWorkspace is a Workspace whose named folders each hold an Application with no ad.
func brokenWorkspace(t *testing.T, names ...string) string {
	t.Helper()
	workspace := t.TempDir()
	for _, name := range names {
		writeFile(t, filepath.Join(workspace, "jobs", "SWE", name, "meta.yml"),
			"schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\nstatus_log: []\n")
	}
	return workspace
}

// The Sweep's own reader judges workspace.json: a value it cannot use is a Problem naming
// the file and the key.
func TestCheckPluginReportsWhatTheSweepRefuses(t *testing.T) {
	workspace := t.TempDir()
	writeFile(t, filepath.Join(workspace, "workspace.json"), `{"blockers":[42]}`)
	got := CheckPlugin(fakePlugin(t), workspace)
	if len(got.Problems) != 1 || !strings.Contains(got.Problems[0], "workspace.json") ||
		!strings.Contains(got.Problems[0], "blockers") {
		t.Fatalf("report = %+v", got)
	}
}

func TestCheckPluginNamesTheFoldersThatNeedAttention(t *testing.T) {
	workspace := brokenWorkspace(t, "a", "b", "c", "d", "e", "f", "g")
	writeFile(t, filepath.Join(workspace, "workspace.json"),
		`{"sources":[{"name":"Jobs","type":"browser","acess":"403"}]}`)
	got := CheckPlugin(fakePlugin(t), workspace)
	if len(got.Problems) != 0 || len(got.Warnings) != 2 ||
		!strings.Contains(got.Warnings[0], "unknown field(s) ignored: acess (Jobs)") {
		t.Fatalf("report = %+v", got)
	}
	want := "Application folders needing attention: 7" +
		"\n  jobs/SWE/a: jd.md is empty\n  jobs/SWE/b: jd.md is empty\n  jobs/SWE/c: jd.md is empty" +
		"\n  jobs/SWE/d: jd.md is empty\n  jobs/SWE/e: jd.md is empty\n  and 2 more" +
		"\n  list them all: ask your Harness to call the check_workspace tool"
	if got.Warnings[1] != want {
		t.Errorf("folder warning =\n%s\nwant\n%s", got.Warnings[1], want)
	}
}

// A clean Workspace has nothing to report; no Plugin or no Workspace says nothing, as the
// setup checks do.
func TestCheckPluginWhenThereIsNothingToSay(t *testing.T) {
	clean := t.TempDir()
	writeFile(t, filepath.Join(clean, "workspace.json"), `{"tracks":["SWE"]}`)
	for name, got := range map[string]ScriptsReport{
		"clean Workspace": CheckPlugin(fakePlugin(t), clean),
		"no Plugin":       CheckPlugin("", brokenWorkspace(t, "a")),
		"no Workspace":    CheckPlugin(fakePlugin(t), filepath.Join(t.TempDir(), "gone")),
	} {
		if !reflect.DeepEqual(got, ScriptsReport{}) {
			t.Errorf("%s: report = %+v", name, got)
		}
	}
}
