package mcp_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const owners = "The Owner's own words.\n"

// replacing is each tool that replaces a file, on SWE/docs-written or cv/general.md.
var replacing = []struct {
	tool, file string
	args       func(text string) map[string]any
}{
	{"write_document", "jobs/SWE/docs-written/resume.md", func(text string) map[string]any {
		return map[string]any{"id": "SWE/docs-written", "kind": "resume", "markdown": text}
	}},
	{"update_jd", "jobs/SWE/docs-written/jd.md", func(text string) map[string]any {
		return map[string]any{"id": "SWE/docs-written", "jd_markdown": text, "jd_completeness": "full"}
	}},
	{"set_fit", "jobs/SWE/docs-written/fit.md", func(text string) map[string]any {
		return map[string]any{"id": "SWE/docs-written", "fit": "Good", "reasoning_markdown": text}
	}},
	{"write_cv", "cv/general.md", func(text string) map[string]any {
		return map[string]any{"name": "general", "markdown": text, "replace": true}
	}},
}

// replacingCopy is workspaceCopy where each of replacing works: set_fit needs an ad to judge.
func replacingCopy(t *testing.T) (*sdk.ClientSession, string) {
	t.Helper()
	session, root := workspaceCopy(t)
	put(t, inJobs(root, "SWE/docs-written/jd.md"), "# The ad\n")
	return session, root
}

// keptAt is where the version of file that was replaced is, relative to the Workspace.
func keptAt(file string) string {
	folder, name := filepath.Split(filepath.FromSlash(file))
	return filepath.ToSlash(filepath.Join(folder, ".previous", name))
}

func TestWhatAToolReplacesIsKeptOnce(t *testing.T) {
	t.Parallel()
	for _, c := range replacing {
		t.Run(c.tool, func(t *testing.T) {
			session, root := replacingCopy(t)
			file, kept := filepath.Join(root, c.file), filepath.Join(root, keptAt(c.file))
			put(t, file, owners)
			if err := os.Chmod(file, 0o644); err != nil {
				t.Fatal(err)
			}
			// call is the tool, and then what the copy holds and whether the reply says where it is.
			call := func(session *sdk.ClientSession, text, want string, said bool) {
				t.Helper()
				out := decode[struct{ Previous string }](t, callTool(t, session, c.tool, c.args(text)))
				if said != (out.Previous == keptAt(c.file)) || !said && out.Previous != "" {
					t.Errorf("after %q the reply says %q, want %v", text, out.Previous, said)
				}
				if got := read(t, kept); got != want {
					t.Errorf("after %q the copy = %q, want %q", text, got, want)
				}
			}
			call(session, "Draft one.\n", owners, true)
			testenv.PrivateFiles(t, func(t *testing.T) {
				if got, dir := mode(t, kept), mode(t, filepath.Dir(kept)); got != 0o600 || dir != 0o700 {
					t.Errorf("modes = %o in %o, want 600 in 700", got, dir)
				}
			})
			// The server's own drafts do not push the Owner's version out.
			call(session, "Draft two.\n", owners, true)
			call(session, "Draft two.\n", owners, false)
			call(session, "Draft three.\n", owners, true)
			// The Owner changes it, so that version is the one to keep now.
			put(t, file, "The Owner's edit.\n")
			call(session, "Draft four.\n", "The Owner's edit.\n", true)
			// The Owner undoes back to a draft from before: not what the server last wrote.
			put(t, file, "Draft three.\n")
			call(session, "Draft five.\n", "Draft three.\n", true)
			// Another server did not write what is there.
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			testenv.AllowGuardrails(t, s)
			call(newSession(t, s, ""), "Draft six.\n", "Draft five.\n", true)
			entries, err := os.ReadDir(filepath.Dir(kept))
			if err != nil || len(entries) != 1 {
				t.Errorf(".previous holds %v, %v, want one file", entries, err)
			}
		})
	}
}

// A first version, or one over a blank file, has nothing to keep.
func TestANewFileLeavesNoCopy(t *testing.T) {
	t.Parallel()
	for _, c := range replacing {
		t.Run(c.tool, func(t *testing.T) {
			session, root := replacingCopy(t)
			file := filepath.Join(root, c.file)
			put(t, file, " \n")
			out := decode[struct{ Previous string }](t, callTool(t, session, c.tool, c.args("New.\n")))
			if _, err := os.Lstat(filepath.Join(root, filepath.Dir(c.file), ".previous")); out.Previous != "" || !os.IsNotExist(err) {
				t.Errorf("previous = %q, folder %v", out.Previous, err)
			}
		})
	}
}

// The copy comes before the write, so one that cannot be made safely refuses it.
func TestNothingIsReplacedWhenItCannotBeKept(t *testing.T) {
	t.Parallel()
	for _, c := range replacing {
		for name, plant := range map[string]func(dir, name, outside string) error{
			"a linked folder": func(dir, _, outside string) error { return os.Symlink(outside, dir) },
			"a linked copy": func(dir, name, outside string) error {
				if err := os.Mkdir(dir, 0o700); err != nil {
					return err
				}
				return os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, name))
			},
			"a file for a folder":   func(dir, _, _ string) error { return os.WriteFile(dir, []byte("x"), 0o600) },
			"a folder for the copy": func(dir, name, _ string) error { return os.MkdirAll(filepath.Join(dir, name), 0o700) },
		} {
			t.Run(c.tool+"/"+name, func(t *testing.T) {
				session, root := replacingCopy(t)
				file, outside := filepath.Join(root, c.file), t.TempDir()
				put(t, file, owners)
				put(t, filepath.Join(outside, "secret.md"), secret)
				if err := plant(filepath.Join(filepath.Dir(file), ".previous"), filepath.Base(file), outside); err != nil {
					t.Fatal(err)
				}
				before, away := tree(t, root), tree(t, outside)
				got := failureOf(t, callTool(t, session, c.tool, c.args("New.\n")))
				if !strings.Contains(got.Message, ".previous") || strings.Contains(got.Message, "Owner's own") {
					t.Errorf("refusal = %+v, want it to name .previous and no text", got)
				}
				if !maps.Equal(before, tree(t, root)) || !maps.Equal(away, tree(t, outside)) {
					t.Error("a refused write changed a file")
				}
			})
		}
	}
}

// .previous/ is in an Application folder and in cv/, and no reader takes it for part of either.
func TestNoToolReadsOrFreezesAKeptCopy(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	before := fmtTools(t, session)
	for _, c := range replacing {
		put(t, filepath.Join(root, keptAt(c.file)), "KEPT COPY\n")
	}
	put(t, filepath.Join(root, "jobs/SWE/docs-written/.previous/cover-letter.md"), "KEPT COPY\n")
	if after := fmtTools(t, session); after != before {
		t.Errorf("a kept copy changed what the tools say\nbefore %s\nafter %s", before, after)
	}
	for _, file := range []string{".previous/resume", "../.previous/resume.md", ".previous"} {
		refuses(t, session, root, "read_application_file", map[string]any{"id": "SWE/docs-written", "file": file}, mcp.Invalid)
	}
	for _, id := range []string{"SWE/docs-written/.previous", "SWE/.previous"} {
		result := callTool(t, session, "get_application", map[string]any{"id": id})
		if !result.IsError {
			t.Errorf("get_application %s = %v", id, result.StructuredContent)
		}
	}
	for _, name := range []string{".previous/general", "cv/.previous/general.md", ".previous"} {
		refuses(t, session, root, "read_cv", map[string]any{"name": name}, mcp.Invalid)
	}

	callOK(t, session, "move_application", map[string]any{"id": "SWE/docs-written", "status": "Applied", "force": true})
	for path, text := range tree(t, inJobs(root, "SWE/docs-written/sent")) {
		if strings.Contains(path, ".previous") || strings.Contains(text, "KEPT COPY") {
			t.Errorf("sent/ holds %s", path)
		}
	}
}

// fmtTools is what the tools that look through the Workspace say of it.
func fmtTools(t *testing.T, session *sdk.ClientSession) string {
	t.Helper()
	var out strings.Builder
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"list_applications", map[string]any{}}, {"check_workspace", map[string]any{}},
		{"get_application", map[string]any{"id": "SWE/docs-written"}},
		{"find_duplicates", map[string]any{"title": "Engineer", "company": "Acme"}},
	} {
		out.WriteString(toJSON(t, callTool(t, session, call.tool, call.args).StructuredContent) + "\n")
	}
	return out.String()
}

func TestReadCV(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	put(t, inCV(root, "general.md"), "# Alex Quinn\n\x1b[31m")
	type cvText struct{ Name, Path, Text string }
	for _, name := range []string{"general", "cv/general.md", " general.md "} {
		if got := decode[cvText](t, callTool(t, session, "read_cv", map[string]any{"name": name})); got != (cvText{"general", "cv/general.md", "# Alex Quinn\n[31m"}) {
			t.Errorf("read_cv %q = %+v", name, got)
		}
	}
	for _, name := range []string{"", "..", "../x", "a/b", "cv/../x", "/etc/passwd", `a\b`, ".hidden", "x.txt", "out/general/x"} {
		refuses(t, session, root, "read_cv", map[string]any{"name": name}, mcp.Invalid)
	}
	refuses(t, session, root, "read_cv", map[string]any{"name": "absent"}, mcp.NotFound)

	put(t, inCV(root, "most.md"), strings.Repeat("a", 1<<20))
	callOK(t, session, "read_cv", map[string]any{"name": "most"})
	put(t, inCV(root, "long.md"), strings.Repeat("a", 1<<20+1))
	if got := refuses(t, session, root, "read_cv", map[string]any{"name": "long"}, mcp.Refused); !strings.Contains(got.Message, "1 MiB") {
		t.Errorf("refusal = %q", got.Message)
	}
	outside := filepath.Join(t.TempDir(), "secret.md")
	put(t, outside, secret)
	if err := os.Symlink(outside, inCV(root, "out.md")); err != nil {
		t.Fatal(err)
	}
	if got := refuses(t, session, root, "read_cv", map[string]any{"name": "out"}, mcp.Invalid); strings.Contains(got.Message, secret) {
		t.Errorf("refusal = %q", got.Message)
	}
	// A refused write_cv sends the client there.
	if got := refuses(t, session, root, "write_cv", map[string]any{"name": "general", "markdown": "x"}, mcp.Refused); !strings.Contains(got.Message, "read_cv") {
		t.Errorf("refusal = %q", got.Message)
	}
}

func toJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
