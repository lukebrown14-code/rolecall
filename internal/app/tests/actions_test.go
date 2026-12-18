package app_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestActionCommandBecomesAnUnstartedProcess(t *testing.T) {
	c := app.Command{Name: "/bin/sh", Args: []string{"-c", "true"}, Dir: "/somewhere"}.Cmd()
	if !reflect.DeepEqual(c.Args, []string{"/bin/sh", "-c", "true"}) || c.Dir != "/somewhere" || c.Process != nil {
		t.Fatalf("args %q, dir %q, process %v", c.Args, c.Dir, c.Process)
	}
}

func TestActionEditFileCommand(t *testing.T) {
	const path = "/w/jobs/a b/jd.md"
	for _, tc := range []struct {
		editor string
		line   int
		script string
	}{
		{"vi", 0, `exec vi "$1"`},
		{"/usr/bin/nvim -u NONE", 3, `exec /usr/bin/nvim -u NONE +3 "$1"`},
		{"code --wait", 3, `exec code --wait -g "$1":3`},
		{"zed", 3, `exec zed "$1":3`},
		{`"/opt/My Editor/subl" -w`, 3, `exec "/opt/My Editor/subl" -w "$1":3`},
		{"unknown-editor", 3, `exec unknown-editor "$1"`},
	} {
		want := app.Command{Name: "/bin/sh", Args: []string{"-c", tc.script, "rolecall-editor", path}}
		if got := app.EditFile(tc.editor, path, tc.line); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", tc.editor, got, want)
		}
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "from-env")
	if got := app.EditFile("", path, 0).Args[1]; got != `exec from-env "$1"` {
		t.Errorf("unset Editor ran %q", got)
	}
}

func TestActionEditorGetsTheHostilePathAsOneArgument(t *testing.T) {
	path := filepath.Join(actionHostileDirs(t)[0], "jd.md")
	out, err := app.EditFile(`printf '%s\0'`, path, 0).Cmd().Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != path+"\x00" {
		t.Fatalf("the Editor got %q, want %q", got, path)
	}
}

func TestActionWebLink(t *testing.T) {
	for raw, want := range map[string]string{
		"https://boards.example.test/acme/backend": "https://boards.example.test/acme/backend",
		"  http://example.test/a?b=1&c=2 \n":       "http://example.test/a?b=1&c=2",
		"HTTPS://example.test/a":                   "HTTPS://example.test/a",
	} {
		if got, ok := app.WebLink(store.Application{URL: raw}); !ok || got != want {
			t.Errorf("WebLink(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	for name, links := range map[string][]string{
		"file":       {"file:///etc/passwd", "file://example.test/share"},
		"javascript": {"javascript:alert(1)", "javascript://example.test/%0aalert(1)", "JavaScript:alert(1)"},
		"another":    {"data:text/html,x", "mailto:alex@example.test", "ftp://example.test/a"},
		"no scheme":  {"", "boards.example.test/acme", "//example.test/a", "/etc/passwd"},
		"no host":    {"http://", "https:///acme/backend", "https:example.test", "https://alex@"},
		"not a URL":  {"http://exa mple.test", "http://[::1"},
	} {
		for _, raw := range links {
			if got, ok := app.WebLink(store.Application{URL: raw}); ok || got != "" {
				t.Errorf("%s: WebLink(%q) = %q, %v; want it refused", name, raw, got, ok)
			}
		}
	}
}

// actionWorkspace opens a copy of the fixture Workspace and returns one of its Applications.
func actionWorkspace(t *testing.T, files ...string) (*store.Store, store.Application) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs", "SWE", "docs-ready")
	for _, name := range files {
		actionWrite(t, filepath.Join(folder, name), "new "+filepath.Base(name))
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(apps, func(a store.Application) bool { return a.Folder == folder })
	if i < 0 {
		t.Fatalf("no Application at %s", folder)
	}
	return s, apps[i]
}

func actionWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestActionEditNotesAndConfigCreateTheFileFirst(t *testing.T) {
	s, a := actionWorkspace(t)
	notes := filepath.Join(a.Folder, "notes.md")
	got, err := app.EditNotes(s, "vi", a.Folder)
	if err != nil || !reflect.DeepEqual(got, app.EditFile("vi", notes, 0)) {
		t.Fatalf("notes: %+v, %v", got, err)
	}
	config := filepath.Join(t.TempDir(), "rolecall", "config.toml")
	got, err = app.EditConfig("vi", config)
	if err != nil || !reflect.DeepEqual(got, app.EditFile("vi", config, 0)) {
		t.Fatalf("config: %+v, %v", got, err)
	}
	for _, path := range []string{notes, config} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("not created: %v", err)
		}
	}
	if _, err := app.EditNotes(s, "vi", t.TempDir()); err == nil {
		t.Error("a folder that is not an Application was accepted")
	}
}

func TestActionCommandOnPath(t *testing.T) {
	for command, want := range map[string]string{
		"vim -u NONE":            "vim",
		`  "/a b/ed" --wait`:     "/a b/ed",
		`'/it''s here/ed' x`:     "/its here/ed",
		`/a\ b/ed`:               "/a b/ed",
		`"say \"hi\"" now`:       `say "hi"`,
		"":                       "",
		"''":                     "",
		"\t":                     "",
		"claude '/rolecall:x y'": "claude",
	} {
		if got := app.FirstShellWord(command); got != want {
			t.Errorf("FirstShellWord(%q) = %q, want %q", command, got, want)
		}
	}
	if !app.CommandOnPath("'/bin/sh' -c x") || app.CommandOnPath("rolecall-no-such-program") || app.CommandOnPath("") {
		t.Error("CommandOnPath disagrees with PATH")
	}
}

func TestActionDesktopCommands(t *testing.T) {
	const path = "/tmp/Owner Resume.pdf"
	for _, tc := range []struct {
		name string
		got  app.Command
		want app.Command
	}{
		{"mac reveal", app.DesktopCommand("darwin", path, true), app.Command{Name: "open", Args: []string{"-R", path}}},
		{"linux", app.DesktopCommand("linux", path, true), app.Command{Name: "xdg-open", Args: []string{path}}},
		{"windows", app.DesktopCommand("windows", path, false),
			app.Command{Name: "rundll32.exe", Args: []string{"url.dll,FileProtocolHandler", path}}},
		{"WSL with wslview", app.WSLDesktopCommand(path, true, true), app.Command{Name: "wslview", Args: []string{path}}},
		{"WSL file without either", app.WSLDesktopCommand(path, false, false),
			app.Command{Name: "/bin/sh", Args: []string{"-c", `explorer.exe "$(wslpath -w "$1")"; [ $? -le 1 ]`, "rolecall-open", path}}},
	} {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, tc.got, tc.want)
		}
	}
	if runtime.GOOS == "linux" && !process.IsWSL() {
		if got := app.Open(path, false); !reflect.DeepEqual(got, app.DesktopCommand("linux", path, false)) {
			t.Errorf("Open = %+v", got)
		}
	}
}

// actionHostileDirs makes real folders whose names would run commands, expand or break
// quoting if they were spliced into a shell script.
func actionHostileDirs(t *testing.T) []string {
	t.Helper()
	var dirs []string
	for _, name := range []string{
		"a b $(>pwned) `>pwned` \"dq 'sq\nline two",
		"{skill} {dir} ${1} $2 $HOME ~ * ? ;>pwned; & | < \\",
		"--help",
	} {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// Every front end imports internal/app, so none of its files may import a terminal library.
func TestActionPackageImportsNoTerminalLibrary(t *testing.T) {
	files, err := filepath.Glob("../*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("files = %q, %v", files, err)
	}
	terminal := regexp.MustCompile(`charm\.land|charmbracelet|/internal/ui|golang\.org/x/term`)
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if terminal.MatchString(imp.Path.Value) {
				t.Errorf("%s imports %s", file, imp.Path.Value)
			}
		}
	}
}
