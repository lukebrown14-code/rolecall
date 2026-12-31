package mcp_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// newResume passes the gates and is not the text buildSession starts with.
const newResume = `## Key Skills

Linux, Testing, CI/CD, REST, Git, SQL, Docker, Python
`

const (
	// patience is how long a step that must happen is waited for.
	patience = 10 * time.Second
	// blocked is how long a call that must be waiting is watched not to finish.
	blocked = 200 * time.Millisecond
)

// heldTypst stops the first typst run until release, so a test can act in the middle of a
// build. Later runs pass straight through.
type heldTypst struct {
	t   *testing.T
	dir string
}

// holdTypst wraps the stand-in typst, which must be on PATH already.
func holdTypst(t *testing.T) heldTypst {
	t.Helper()
	stubs, dir := os.Getenv("PATH"), t.TempDir()
	script := "#!/bin/sh\nif /bin/mkdir '" + dir + "/held' 2>/dev/null; then\n" +
		"  while [ ! -e '" + dir + "/release' ]; do /bin/sleep 0.01; done\nfi\n" +
		"exec '" + stubs + "/typst' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "typst"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+stubs)
	return heldTypst{t, dir}
}

func (h heldTypst) reached() {
	h.t.Helper()
	for deadline := time.Now().Add(patience); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(filepath.Join(h.dir, "held")); err == nil {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatal("typst never ran")
		}
	}
}

func (h heldTypst) release() { writeFile(h.t, filepath.Join(h.dir, "release"), "") }

// call is a tool call under way on its own goroutine.
type call struct {
	done   chan struct{}
	result *sdk.CallToolResult
}

// start makes a call without waiting for it. The test does not end before it does, and
// unstick is what lets it, should the test fail while the call is held.
func start(t *testing.T, session *sdk.ClientSession, unstick func(), name string, args map[string]any) *call {
	t.Helper()
	c := &call{done: make(chan struct{})}
	ctx := t.Context()
	go func() {
		defer close(c.done)
		result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil && ctx.Err() == nil {
			t.Errorf("%s: protocol error: %v", name, err)
		}
		c.result = result
	}()
	t.Cleanup(func() {
		unstick()
		<-c.done
	})
	return c
}

func (c *call) wait(t *testing.T) *sdk.CallToolResult {
	t.Helper()
	select {
	case <-c.done:
		return c.result
	case <-time.After(patience):
		t.Fatal("the call did not finish")
		return nil
	}
}

func (c *call) succeeds(t *testing.T) {
	t.Helper()
	if result := c.wait(t); result.IsError {
		t.Fatal(errorText(t, result))
	}
}

func (c *call) isWaiting(t *testing.T, why string) {
	t.Helper()
	select {
	case <-c.done:
		t.Fatal(why)
	case <-time.After(blocked):
	}
}

func nothingIn(t *testing.T, root, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); !os.IsNotExist(err) {
		t.Errorf("%s was published to: %v", dir, err)
	}
}

// A write lands while pandoc and typst run: it does not wait for the build, and the build
// then publishes nothing made from what the write replaced.
func TestBuildDocumentsPublishesNothingAfterAWriteMadeWhileItRan(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		changed    string
		status     string
	}{
		{"write_document", "write_document", map[string]any{"kind": "resume", "markdown": newResume}, "jobs/SWE/acme/resume.md", "Lead"},
		{"update_jd", "update_jd", map[string]any{"jd_markdown": "Acme needs two developers.", "jd_completeness": "full"}, "jobs/SWE/acme/jd.md", "Lead"},
		{"move to Shortlisted", "move_application", map[string]any{"status": "Shortlisted"}, "jobs/SWE/acme/meta.yml", "Shortlisted"},
		{"move to Applied", "move_application", map[string]any{"status": "Applied", "force": true}, "jobs/SWE/acme/meta.yml", "Applied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, root, _ := buildSession(t)
			typst := holdTypst(t)
			build := start(t, session, typst.release, "build_documents", map[string]any{"id": "SWE/acme"})
			typst.reached()
			tc.args["id"] = "SWE/acme"
			start(t, session, typst.release, tc.tool, tc.args).succeeds(t)
			typst.release()

			got := failureOf(t, build.wait(t))
			if got.Code != mcp.Refused || !strings.Contains(got.Message, tc.changed+" changed") || !strings.Contains(got.Message, "build again") {
				t.Errorf("build_documents = %+v", got)
			}
			nothingIn(t, root, "jobs/SWE/acme/out")
			if status := currentStatus(t, session, "SWE/acme"); status != tc.status {
				t.Errorf("Status = %s, want %s", status, tc.status)
			}
		})
	}
}

// Another build of the same Application finishes first, from a newer Resume. The older one
// must not put its PDF over the newer one.
func TestBuildDocumentsDoesNotOverwriteABuildOfNewerText(t *testing.T) {
	session, root, _ := buildSession(t)
	typst := holdTypst(t)
	args := map[string]any{"id": "SWE/acme"}
	older := start(t, session, typst.release, "build_documents", args)
	typst.reached()
	callOK(t, session, "write_document", map[string]any{"id": "SWE/acme", "kind": "resume", "markdown": newResume})
	newer := decode[built](t, start(t, session, typst.release, "build_documents", args).wait(t))
	pdf := filepath.Join(root, filepath.FromSlash(newer.PDFs[0]))
	want := read(t, pdf)
	typst.release()

	if got := failureOf(t, older.wait(t)); got.Code != mcp.Refused {
		t.Errorf("the older build = %+v", got)
	}
	if got := read(t, pdf); got != want {
		t.Errorf("the PDF is no longer the newer build's:\n%s", got)
	}
}

// Builds of one unchanged Draft at once all succeed: there is nothing to refuse.
func TestBuildDocumentsAtOnce(t *testing.T) {
	session, root, _ := buildSession(t)
	callOK(t, session, "move_application", map[string]any{"id": "SWE/acme", "status": "Draft"})
	var wg sync.WaitGroup
	results := make([]*sdk.CallToolResult, 4)
	for i := range results {
		wg.Go(func() {
			results[i], _ = session.CallTool(t.Context(), &sdk.CallToolParams{Name: "build_documents", Arguments: map[string]any{"id": "SWE/acme"}})
		})
	}
	wg.Wait()
	for _, result := range results {
		if got := decode[built](t, result); len(got.PDFs) != 1 {
			t.Errorf("build_documents = %+v", got)
		}
	}
	if pdfs, err := os.ReadDir(filepath.Join(root, "jobs", "SWE", "acme", "out")); err != nil || len(pdfs) != 1 {
		t.Errorf("out/ = %v, %v", pdfs, err)
	}
}

func TestBuildDocumentsAllowsAWriteElsewhere(t *testing.T) {
	session, _, _ := buildSession(t)
	typst := holdTypst(t)
	build := start(t, session, typst.release, "build_documents", map[string]any{"id": "SWE/acme"})
	typst.reached()
	start(t, session, typst.release, "capture_lead", newLead(nil)).succeeds(t)
	typst.release()
	build.succeeds(t)
}

func TestBuildCVPublishesNothingAfterItsTextChanged(t *testing.T) {
	session, root, _ := buildSession(t)
	typst := holdTypst(t)
	build := start(t, session, typst.release, "build_cv", map[string]any{"name": "general"})
	typst.reached()
	writeFile(t, filepath.Join(root, "cv", "general.md"), newResume) // the Owner's Editor
	typst.release()

	if got := failureOf(t, build.wait(t)); got.Code != mcp.Refused || !strings.Contains(got.Message, "cv/general.md changed") {
		t.Errorf("build_cv = %+v", got)
	}
	nothingIn(t, root, "cv/out")
}

// heldRename is the OS's files, except that the first rename onto a path ending in suffix
// waits for release: a write, or a publish, held half done.
type heldRename struct {
	suffix   string
	once     sync.Once
	reached  chan struct{}
	released chan struct{}
	release  func()
}

func holdRename(suffix string) *heldRename {
	h := &heldRename{suffix: suffix, reached: make(chan struct{}), released: make(chan struct{})}
	h.release = sync.OnceFunc(func() { close(h.released) })
	return h
}

func (h *heldRename) wait(t *testing.T) {
	t.Helper()
	select {
	case <-h.reached:
	case <-time.After(patience):
		t.Fatalf("nothing was renamed onto %s", h.suffix)
	}
}

func (h *heldRename) Rename(from, to string) error {
	if strings.Contains(to, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(from, to)
	}
	return h.place(from, to, os.Rename)
}

func (h *heldRename) RenameNew(from, to string) error {
	return h.place(from, to, store.OSFiles{}.RenameNew)
}

func (h *heldRename) Swap(from, to string) error { return h.place(from, to, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (h *heldRename) place(from, to string, rename func(string, string) error) error {
	if strings.HasSuffix(to, h.suffix) {
		h.once.Do(func() {
			close(h.reached)
			<-h.released
		})
	}
	return rename(from, to)
}

func (*heldRename) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (*heldRename) Remove(path string) error                     { return os.Remove(path) }
func (*heldRename) MkdirAll(path string, mode os.FileMode) error { return os.MkdirAll(path, mode) }
func (*heldRename) Mkdir(path string, mode os.FileMode) error    { return os.Mkdir(path, mode) }
func (*heldRename) RemoveAll(path string) error                  { return os.RemoveAll(path) }
func (*heldRename) SyncDir(string) error                         { return nil }

// A write cannot land between a build's last look at its inputs and its PDFs.
func TestWritesWaitWhileABuildPublishes(t *testing.T) {
	files := holdRename(".pdf")
	session, _, _ := buildSessionOn(t, files)
	build := start(t, session, files.release, "build_documents", map[string]any{"id": "SWE/acme"})
	files.wait(t)
	write := start(t, session, files.release, "write_document", map[string]any{"id": "SWE/acme", "kind": "resume", "markdown": newResume})
	write.isWaiting(t, "write_document did not wait for the build to publish")
	files.release()
	build.succeeds(t)
	write.succeeds(t)
}

// A build reads its inputs after a write under way, never half of it.
func TestABuildWaitsForAWriteUnderWay(t *testing.T) {
	files := holdRename("resume.md")
	session, root, tools := buildSessionOn(t, files)
	write := start(t, session, files.release, "write_document", map[string]any{"id": "SWE/acme", "kind": "resume", "markdown": newResume})
	files.wait(t)
	build := start(t, session, files.release, "build_documents", map[string]any{"id": "SWE/acme"})
	build.isWaiting(t, "build_documents did not wait for the write")
	if ran := tools.Args("typst"); ran != nil {
		t.Errorf("typst ran during the write: %q", ran)
	}
	files.release()
	write.succeeds(t)
	got := decode[built](t, build.wait(t))
	if pdf := read(t, filepath.Join(root, filepath.FromSlash(got.PDFs[0]))); !strings.Contains(pdf, "Linux") || strings.Index(pdf, "Linux") > strings.Index(pdf, "Python") {
		t.Errorf("the PDF is not of the new Resume:\n%s", pdf)
	}
}
