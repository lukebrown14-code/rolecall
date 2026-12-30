package documents

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// notedLock records what the Build had reported each time it gave the lock back.
type notedLock struct {
	r     *run
	notes []int
}

func (*notedLock) Lock()     {}
func (l *notedLock) Unlock() { l.notes = append(l.notes, len(l.r.result.Notes)) }

// The gates read all of the text, so they run after the lock the other writers wait on is
// given back. Each gate that passes leaves a note, and there is none yet when it is.
func TestTheGatesRunOffTheWritersLock(t *testing.T) {
	testenv.FakeBuildTools(t)
	root := t.TempDir()
	resume := "## Key Skills\n\nPython, Docker, SQL, Git, REST, Testing, Linux, Bash\n\n## Skills\n\n" +
		"Python, Docker, SQL, Git, REST, Testing, Linux, Bash\n"
	folder := filepath.Join(root, "jobs", "SWE", "acme")
	for path, text := range map[string]string{
		filepath.Join(root, "workspace.json"): `{"tracks":["SWE"]}`,
		filepath.Join(root, "profile", "master-profile.md"): "## Contact\n\n| Name | Alex Quinn |\n| Email | alex.quinn@example.test |\n\n" +
			"## Headlines\n\n| General | Software Engineer |\n",
		filepath.Join(root, "cv", "general.md"): resume,
		filepath.Join(folder, "resume.md"):      resume,
		filepath.Join(folder, "jd.md"):          "Acme needs a developer.\n",
		filepath.Join(folder, "meta.yml"): "schema: 1\ntitle: Developer\ncompany: Acme\ntrack: SWE\nresume_only: true\n" +
			"status_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	plugin, err := filepath.Abs("../../plugin")
	if err != nil {
		t.Fatal(err)
	}
	for name, build := range map[string]func(r *run) error{
		"an Application": func(r *run) error { return r.application(t.Context(), folder, Options{}) },
		"a CV":           func(r *run) error { return r.cv(t.Context(), "general", nil) },
	} {
		lock := &notedLock{}
		r, err := Builder{Store: s, Plugin: plugin, Writers: lock}.start(Options{})
		if err != nil {
			t.Fatal(err)
		}
		lock.r, r.turn = r, &turn{lock: lock}
		r.turn.take()
		if err := build(r); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r.turn.yield()
		if len(lock.notes) != 2 || lock.notes[0] != 0 || len(r.result.Notes) == 0 {
			t.Errorf("%s: notes at each release = %v of %d, want none at the first", name, lock.notes, len(r.result.Notes))
		}
	}
}
