package mcp_test

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type cvOut struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Replaced bool   `json:"replaced"`
}

func inCV(root string, parts ...string) string {
	return filepath.Join(append([]string{root, "cv"}, parts...)...)
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestWriteCVCreatesAPrivateCV(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	if err := os.RemoveAll(inCV(root)); err != nil {
		t.Fatal(err)
	}
	got := decode[cvOut](t, callTool(t, session, "write_cv", map[string]any{"name": "general", "markdown": "# Alex Quinn\n\n\n"}))
	if got != (cvOut{Name: "general", Path: "cv/general.md"}) {
		t.Errorf("write_cv = %+v", got)
	}
	if text := read(t, inCV(root, "general.md")); text != "# Alex Quinn\n" {
		t.Errorf("cv/general.md = %q", text)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if file, dir := mode(t, inCV(root, "general.md")), mode(t, inCV(root)); file != 0o600 || dir != 0o700 {
			t.Errorf("modes = %o in %o, want 600 in 700", file, dir)
		}
	})
	// The names build_cv takes (store.CVName), each the same file's.
	for name, stem := range map[string]string{"long-1": "long-1", "cv/long_2.md": "long_2", " long3.md ": "long3"} {
		got := decode[cvOut](t, callTool(t, session, "write_cv", map[string]any{"name": name, "markdown": "x"}))
		if got.Name != stem || got.Path != "cv/"+stem+".md" || read(t, inCV(root, stem+".md")) != "x\n" {
			t.Errorf("write_cv %q = %+v", name, got)
		}
	}
}

// cv/ holds what the Owner wrote or imported, so only a call that says so replaces a CV,
// and no other file there changes.
func TestWriteCVReplacesOnlyWhenTold(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	writeFile(t, inCV(root, "general.md"), "The Owner's own.\n")
	writeFile(t, inCV(root, "imported-resume.pdf"), "PDF")
	writeFile(t, inCV(root, "long.md"), "Long.\n")
	writeFile(t, inCV(root, "out", "general", "Alex Quinn Resume.pdf"), "PDF")
	if err := os.Chmod(inCV(root, "general.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{
		{"name": "general", "markdown": "New."},
		{"name": "cv/general.md", "markdown": "New.", "replace": false},
	} {
		got := refuses(t, session, root, "write_cv", args, mcp.Refused)
		if !strings.Contains(got.Message, "cv/general.md") || !strings.Contains(got.Message, "replace") {
			t.Errorf("refusal = %q, want the file and replace", got.Message)
		}
	}
	// In other capitals it is the same file where the disk ignores case.
	got := refuses(t, session, root, "write_cv", map[string]any{"name": "General", "markdown": "New.", "replace": true}, mcp.Refused)
	if !strings.Contains(got.Message, "use the name general") {
		t.Errorf("refusal = %q", got.Message)
	}

	want := tree(t, inCV(root))
	out := decode[cvOut](t, callTool(t, session, "write_cv", map[string]any{"name": "general", "markdown": "New.", "replace": true}))
	want[inCV(root, "general.md")] = "New.\n"
	want[inCV(root, ".previous")] = fs.ModeDir.String()
	want[inCV(root, ".previous", "general.md")] = "The Owner's own.\n"
	if !out.Replaced || !maps.Equal(tree(t, inCV(root)), want) {
		t.Errorf("replace = %+v, cv/ = %v", out, tree(t, inCV(root)))
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if got := mode(t, inCV(root, "general.md")); got != 0o600 {
			t.Errorf("mode = %o, want 600", got)
		}
	})
}

func TestWriteCVChecksNameAndText(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	for _, name := range []string{"", "cv/", ".md", "..", "../x", "a/b", "cv/../x", "/tmp/x", `a\b`, ".hidden", "-x", "a b", "x.txt", "out/general/x"} {
		refuses(t, session, root, "write_cv", map[string]any{"name": name, "markdown": "x", "replace": true}, mcp.Invalid)
	}
	for _, text := range []string{"", " \n\t", strings.Repeat("a", 1<<20+1)} {
		refuses(t, session, root, "write_cv", map[string]any{"name": "new", "markdown": text}, mcp.Invalid)
	}
	callOK(t, session, "write_cv", map[string]any{"name": "new", "markdown": strings.Repeat("a", 1<<20)})
}

func TestWriteCVNeverFollowsASymlink(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.md"), secret)
	if err := os.MkdirAll(inCV(root), 0o700); err != nil {
		t.Fatal(err)
	}
	link := func(to, at string) {
		t.Helper()
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	link(filepath.Join(outside, "secret.md"), inCV(root, "out-file.md"))
	link(filepath.Join(root, "profile", "projects.md"), inCV(root, "in-file.md"))
	link(filepath.Join(outside, "missing.md"), inCV(root, "dangling.md"))
	if err := os.Mkdir(inCV(root, "folder.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	before := tree(t, outside)
	for name, code := range map[string]mcp.Code{"out-file": mcp.Invalid, "in-file": mcp.Refused, "dangling": mcp.Refused, "folder": mcp.Refused} {
		for _, replace := range []bool{false, true} {
			refuses(t, session, root, "write_cv", map[string]any{"name": name, "markdown": "x", "replace": replace}, code)
		}
	}

	// cv/ itself, leading out of the Workspace or to another of its folders.
	for to, code := range map[string]mcp.Code{outside: mcp.Invalid, filepath.Join(root, "profile"): mcp.Refused} {
		if err := os.RemoveAll(inCV(root)); err != nil {
			t.Fatal(err)
		}
		link(to, inCV(root))
		refuses(t, session, root, "write_cv", map[string]any{"name": "projects", "markdown": "x", "replace": true}, code)
	}
	if !maps.Equal(before, tree(t, outside)) {
		t.Error("something outside the Workspace changed")
	}
}

// gateFS holds the first publication until release, closing held when it is there.
type gateFS struct {
	store.FileSystem
	once          sync.Once
	held, release chan struct{}
}

func (g *gateFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	g.once.Do(func() {
		close(g.held)
		<-g.release
	})
	return os.CreateTemp(dir, pattern)
}
func (*gateFS) Rename(a, b string) error                  { return os.Rename(a, b) }
func (*gateFS) Remove(p string) error                     { return os.Remove(p) }
func (*gateFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (*gateFS) SyncDir(string) error                      { return nil }

// write_cv takes its turn on the lock every other writer does.
func TestWriteCVTakesItsTurn(t *testing.T) {
	gate := &gateFS{held: make(chan struct{}), release: make(chan struct{})}
	session, root, _ := buildSessionOn(t, gate)
	release := sync.OnceFunc(func() { close(gate.release) })
	first := start(t, session, release, "write_cv", map[string]any{"name": "long", "markdown": "x"})
	select {
	case <-gate.held:
	case <-first.done:
		t.Fatal("write_cv did not reach the store")
	}
	second := start(t, session, release, "write_document", map[string]any{"id": "SWE/acme", "kind": "gaps", "markdown": "x"})
	second.isWaiting(t, "write_document did not wait for write_cv")
	release()
	first.succeeds(t)
	second.succeeds(t)
	if read(t, inCV(root, "long.md")) != "x\n" {
		t.Error("write_cv wrote nothing")
	}
}

// A CV written while it builds does not wait, and the build publishes nothing made from
// what it replaced.
func TestBuildCVPublishesNothingAfterWriteCV(t *testing.T) {
	session, root, _ := buildSession(t)
	typst := holdTypst(t)
	build := start(t, session, typst.release, "build_cv", map[string]any{"name": "general"})
	typst.reached()
	callOK(t, session, "write_cv", map[string]any{"name": "general", "markdown": newResume, "replace": true})
	typst.release()
	got := failureOf(t, build.wait(t))
	if got.Code != mcp.Refused || !strings.Contains(got.Message, "cv/general.md changed") {
		t.Errorf("build_cv = %+v", got)
	}
	nothingIn(t, root, "cv/out")
}

// Where the disk ignores case, "general" would open General.md, which is another name.
func TestReadCVNeedsItsOwnSpelling(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	if err := os.RemoveAll(inCV(root)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, inCV(root, "General.md"), "The Owner's own.\n")
	got := refuses(t, session, root, "read_cv", map[string]any{"name": "general"}, mcp.Refused)
	if !strings.Contains(got.Message, "use the name General") {
		t.Errorf("refusal = %q", got.Message)
	}
}
