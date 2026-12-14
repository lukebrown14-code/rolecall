package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakePlugin is a Plugin folder holding the script doctor asks.
func fakePlugin(t *testing.T) string {
	t.Helper()
	plugin := t.TempDir()
	writeFile(t, filepath.Join(plugin, "scripts", "sweep.py"), "")
	return plugin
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

type reply struct {
	stdout, stderr string
	status         int
	err            error
}

func answering(sweep reply) RunProgram {
	return func(string, ...string) (string, string, int, error) {
		return sweep.stdout, sweep.stderr, sweep.status, sweep.err
	}
}

func TestCheckPluginReportsWhatTheScriptSays(t *testing.T) {
	got := CheckPlugin(fakePlugin(t), brokenWorkspace(t), answering(
		reply{stdout: "workspace.json blockers[0]: want a text\n", status: 1},
	))
	if !reflect.DeepEqual(got, ScriptsReport{Problems: []string{"workspace.json blockers[0]: want a text"}}) {
		t.Fatalf("report = %+v", got)
	}
}

func TestCheckPluginNamesTheFoldersThatNeedAttention(t *testing.T) {
	workspace := brokenWorkspace(t, "a", "b", "c", "d", "e", "f", "g")
	got := CheckPlugin(fakePlugin(t), workspace, answering(
		reply{stderr: "  ! workspace.json sources: unknown field(s) ignored\n"},
	))
	if len(got.Problems) != 0 || len(got.Warnings) != 2 || got.Warnings[0] != "workspace.json sources: unknown field(s) ignored" {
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

// A script that fails to run is a warning, never silence or a false OK; no Python says
// nothing about workspace.json but the folders are still checked; no Plugin says nothing,
// as the setup checks do.
func TestCheckPluginWhenTheScriptCannotAnswer(t *testing.T) {
	broken := answering(reply{stderr: "Traceback\nboom\n", status: 2})
	got := CheckPlugin(fakePlugin(t), brokenWorkspace(t), broken)
	if len(got.Problems) != 0 || len(got.Warnings) != 1 || !strings.HasSuffix(got.Warnings[0], "boom") {
		t.Fatalf("report = %+v", got)
	}
	got = CheckPlugin(fakePlugin(t), brokenWorkspace(t, "a"), answering(reply{err: errors.New("not found")}))
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "jobs/SWE/a") {
		t.Fatalf("no Python: report = %+v", got)
	}
	for name, got := range map[string]ScriptsReport{
		"clean Workspace, no script": CheckPlugin(t.TempDir(), brokenWorkspace(t), broken),
		"no Plugin":                  CheckPlugin("", brokenWorkspace(t, "a"), broken),
		"no Workspace":               CheckPlugin(fakePlugin(t), filepath.Join(t.TempDir(), "gone"), answering(reply{})),
	} {
		if !reflect.DeepEqual(got, ScriptsReport{}) {
			t.Errorf("%s: report = %+v", name, got)
		}
	}
}
