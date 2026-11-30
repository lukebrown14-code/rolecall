package doctor

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakePlugin is a Plugin folder holding the two scripts doctor asks.
func fakePlugin(t *testing.T) string {
	t.Helper()
	plugin := t.TempDir()
	if err := os.Mkdir(filepath.Join(plugin, "scripts"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sweep.py", "check-jobs.py"} {
		if err := os.WriteFile(filepath.Join(plugin, "scripts", name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return plugin
}

type reply struct {
	stdout, stderr string
	status         int
	err            error
}

func answering(sweep, jobs reply) RunProgram {
	return func(_ string, args ...string) (string, string, int, error) {
		r := jobs
		if strings.HasSuffix(args[1], "sweep.py") {
			r = sweep
		}
		return r.stdout, r.stderr, r.status, r.err
	}
}

func TestCheckPluginReportsWhatTheScriptsSay(t *testing.T) {
	got := CheckPlugin(fakePlugin(t), "/ws", answering(
		reply{stdout: "workspace.json blockers[0]: want a text\n", status: 1},
		reply{stdout: `[]`},
	))
	if !reflect.DeepEqual(got, ScriptsReport{Problems: []string{"workspace.json blockers[0]: want a text"}}) {
		t.Fatalf("report = %+v", got)
	}

	var found []string
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		found = append(found, `{"folder": "jobs/SWE/`+name+`", "problem": "jd.md is empty"}`)
	}
	got = CheckPlugin(fakePlugin(t), "/ws", answering(
		reply{stderr: "  ! workspace.json sources: unknown field(s) ignored\n"},
		reply{stdout: "[" + strings.Join(found, ",") + "]", status: 1},
	))
	if len(got.Problems) != 0 || len(got.Warnings) != 2 || got.Warnings[0] != "workspace.json sources: unknown field(s) ignored" {
		t.Fatalf("report = %+v", got)
	}
	for _, want := range []string{"needing attention: 7", "jobs/SWE/e: jd.md is empty", "and 2 more", "check-jobs.py"} {
		if !strings.Contains(got.Warnings[1], want) {
			t.Errorf("folder warning lacks %q:\n%s", want, got.Warnings[1])
		}
	}
	if strings.Contains(got.Warnings[1], "jobs/SWE/f") {
		t.Errorf("folder warning names more than five:\n%s", got.Warnings[1])
	}
}

// A script that fails to run is a warning, never silence or a false OK; no Python or no
// Plugin says nothing, as the setup checks do.
func TestCheckPluginWhenTheScriptsCannotAnswer(t *testing.T) {
	broken := reply{stderr: "Traceback\nboom\n", status: 2}
	got := CheckPlugin(fakePlugin(t), "/ws", answering(broken, broken))
	if len(got.Problems) != 0 || len(got.Warnings) != 2 || !strings.HasSuffix(got.Warnings[0], "boom") {
		t.Fatalf("report = %+v", got)
	}
	noPython := reply{err: errors.New("not found")}
	for name, got := range map[string]ScriptsReport{
		"no Python":  CheckPlugin(fakePlugin(t), "/ws", answering(noPython, noPython)),
		"no scripts": CheckPlugin(t.TempDir(), "/ws", answering(broken, broken)),
		"no Plugin":  CheckPlugin("", "/ws", answering(broken, broken)),
	} {
		if !reflect.DeepEqual(got, ScriptsReport{}) {
			t.Errorf("%s: report = %+v", name, got)
		}
	}
}
