package mcp_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// regularFiles is what each file under root holds.
func regularFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && bookkeeping(d.Name()) {
			return fs.SkipDir
		}
		if err != nil || !d.Type().IsRegular() || bookkeeping(d.Name()) {
			return err
		}
		files[path] = read(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// aside is where linkTo moves things: a folder no build writes to.
const aside = "jobs/SWE/aside"

// linkTo moves from aside, and leaves a symlink to it in its place. What is not there yet links to an empty folder.
func linkTo(t *testing.T, root, from string) {
	t.Helper()
	path, moved := filepath.Join(root, filepath.FromSlash(from)), filepath.Join(root, filepath.FromSlash(aside))
	if err := os.Rename(path, moved); os.IsNotExist(err) {
		err = os.Mkdir(moved, 0o700)
		if err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, path); err != nil {
		t.Fatal(err)
	}
}

// The builds write only where the other write tools do (SCHEMA.md → Who may change what).
func TestBuildsWriteOnlyTheWorkspacesOwnFolders(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		setup      func(t *testing.T, root string)
		want       string
		// before is for a refusal that must come before any program runs.
		before bool
	}{
		{"the archive", "build_documents", map[string]any{"id": "_archive/acme"}, func(t *testing.T, root string) {
			if err := os.Rename(filepath.Join(root, "jobs", "SWE"), filepath.Join(root, "jobs", "_archive")); err != nil {
				t.Fatal(err)
			}
			sqlExec(t, root, "UPDATE applications SET folder='jobs/_archive/acme'")
		}, "is in the read-only archive", true},
		{"a linked Application", "build_documents", map[string]any{"id": "SWE/acme"}, func(t *testing.T, root string) {
			linkTo(t, root, "jobs/SWE/acme")
		}, "is a symlink", true},
		{"a linked out/", "build_documents", map[string]any{"id": "SWE/acme"}, func(t *testing.T, root string) {
			linkTo(t, root, "jobs/SWE/acme/out")
		}, "is a symlink", true},
		{"a linked meta.yml", "build_documents", map[string]any{"id": "SWE/acme"}, func(t *testing.T, root string) {
			linkTo(t, root, "jobs/SWE/acme/meta.yml")
		}, "is a symlink", true},
		{"a linked cv/out", "build_cv", map[string]any{"name": "general"}, func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "cv", "out", "general", "Sent.pdf"), "kept")
			linkTo(t, root, "cv/out")
		}, "is a symlink", false},
		{"a linked cv/out/<name>", "build_cv", map[string]any{"name": "general"}, func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "cv", "out", "general", "Sent.pdf"), "kept")
			linkTo(t, root, "cv/out/general")
		}, "is a symlink", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, root, tools := buildSession(t)
			tc.setup(t, root)
			before := regularFiles(t, root)
			got := failureOf(t, callTool(t, session, tc.tool, tc.args))
			if got.Code != mcp.Refused || !strings.Contains(got.Message, tc.want) {
				t.Errorf("failure = %+v, want %s %q", got, mcp.Refused, tc.want)
			}
			if tc.before && tools.Args("pandoc") != nil {
				t.Error("the build ran before it was refused")
			}
			if after := regularFiles(t, root); !maps.Equal(before, after) {
				t.Errorf("the Workspace changed: %q, was %q", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}

// A folder can become a symlink while pandoc and typst run.
func TestBuildDocumentsLooksForASymlinkAgainWhenItPublishes(t *testing.T) {
	session, root, _ := buildSession(t)
	typst := holdTypst(t)
	build := start(t, session, typst.release, "build_documents", map[string]any{"id": "SWE/acme"})
	typst.reached()
	linkTo(t, root, "jobs/SWE/acme/out")
	typst.release()
	if got := failureOf(t, build.wait(t)); got.Code != mcp.Refused || !strings.Contains(got.Message, "is a symlink") {
		t.Errorf("build_documents = %+v", got)
	}
	if entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(aside))); err != nil || len(entries) != 0 {
		t.Errorf("wrote through the symlink: %v %v", entries, err)
	}
	if status := currentStatus(t, session, "SWE/acme"); status != "Lead" {
		t.Errorf("Status = %s, want Lead", status)
	}
}

// build_documents checks links unless told not to. The Profile's link is this machine's, so
// the check leaves its mark without a request leaving the test.
func TestBuildDocumentsChecksTheProfilesLinks(t *testing.T) {
	const own, made = "http://127.0.0.1:9/me", "http://127.0.0.1:9/me?name=Alex"
	for _, skip := range []bool{false, true} {
		session, root, _ := buildSessionWith(t, nil, map[string]string{"profile/projects.md": own + "\n"})
		writeFile(t, filepath.Join(root, "jobs", "SWE", "acme", "resume.md"), buildResume+"\n## Skills\n\n"+own+" "+made+"\n")
		args := map[string]any{"id": "SWE/acme"}
		if skip {
			args["skip_url_check"] = true
		}
		got := decode[built](t, callTool(t, session, "build_documents", args))
		for _, line := range []string{
			"WARNING: " + own + " could not be verified (local network address, not fetched).",
			"WARNING: " + made + " not checked: not in the Profile.",
		} {
			if slices.Contains(got.GateResults, line) == skip {
				t.Errorf("skip_url_check %v: gate_results = %q, line %q", skip, got.GateResults, line)
			}
		}
	}
}

// Each build starts programs, so a third waits for one of two to finish.
func TestAThirdBuildWaits(t *testing.T) {
	session, root, _ := buildSession(t)
	stubs, dir := os.Getenv("PATH"), t.TempDir()
	script := "#!/bin/sh\n: > '" + dir + "'/run.$$\n" +
		"while [ ! -e '" + dir + "/release' ]; do /bin/sleep 0.01; done\nexec '" + stubs + "/typst' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "typst"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+stubs)
	release := func() { writeFile(t, filepath.Join(dir, "release"), "") }
	running := func() int {
		runs, err := filepath.Glob(filepath.Join(dir, "run.*"))
		if err != nil {
			t.Fatal(err)
		}
		return len(runs)
	}

	var builds []*call
	for _, name := range []string{"one", "two", "three"} {
		writeFile(t, filepath.Join(root, "cv", name+".md"), buildResume)
		builds = append(builds, start(t, session, release, "build_cv", map[string]any{"name": name}))
	}
	for deadline := time.Now().Add(patience); running() < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("two builds never ran at once")
		}
	}
	// build_documents shares the limit. It would reach typst well inside this wait.
	builds = append(builds, start(t, session, release, "build_documents", map[string]any{"id": "SWE/acme"}))
	time.Sleep(blocked)
	if n := running(); n != 2 {
		t.Errorf("%d builds run at once, want 2", n)
	}
	release()
	for _, build := range builds {
		build.succeeds(t)
	}
}

// A client reads what the builds reach from here, and asks the Owner by it.
func TestBuildToolsSayWhatTheyReach(t *testing.T) {
	session, _, _ := buildSession(t)
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := map[string]*sdk.Tool{}
	for _, tool := range list.Tools {
		tools[tool.Name] = tool
	}
	for name, want := range map[string]string{
		"build_documents": "Fetches the links in the Documents that are also in the Owner's Profile, and no others",
		"build_cv":        "Links in a CV are not checked",
	} {
		tool := tools[name]
		if tool == nil || !strings.Contains(tool.Description, want) {
			t.Fatalf("%s = %+v, want a description with %q", name, tool, want)
		}
		if a := tool.Annotations; a.OpenWorldHint == nil || !*a.OpenWorldHint || a.ReadOnlyHint || a.IdempotentHint != (name == "build_cv") {
			t.Errorf("%s annotations = %+v", name, a)
		}
	}
	schema, ok := tools["build_cv"].InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("build_cv's input schema is a %T", tools["build_cv"].InputSchema)
	}
	headline := schema["properties"].(map[string]any)["headline"].(map[string]any)["description"].(string)
	if !strings.Contains(headline, "only in the Owner's own words") {
		t.Errorf("headline: %q", headline)
	}
}

// A Cover letter requirement changed while pandoc and typst run is refused, and leaves
// nothing published and the Application a Lead.
func TestBuildDocumentsRefusesWhenTheLetterRequirementChanges(t *testing.T) {
	session, root, _ := buildSession(t)
	typst := holdTypst(t)
	build := start(t, session, typst.release, "build_documents", map[string]any{"id": "SWE/acme"})
	typst.reached()
	callOK(t, session, "update_application", map[string]any{"id": "SWE/acme", "fields": map[string]any{"resume_only": false}})
	typst.release()
	if got := failureOf(t, build.wait(t)); got.Code != mcp.Refused || !strings.Contains(got.Message, "changed while this was being built") {
		t.Errorf("build_documents = %+v, want the change reported", got)
	}
	if _, err := os.Stat(filepath.Join(root, "jobs", "SWE", "acme", "out")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a PDF was published: %v", err)
	}
	if status := currentStatus(t, session, "SWE/acme"); status != "Lead" {
		t.Errorf("Status = %s, want Lead", status)
	}
}
