package tracker_test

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

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func TestActionCommandBecomesAnUnstartedProcess(t *testing.T) {
	t.Parallel()
	c := tracker.Command{Name: "/bin/sh", Args: []string{"-c", "true"}}.Cmd()
	if !reflect.DeepEqual(c.Args, []string{"/bin/sh", "-c", "true"}) || c.Process != nil {
		t.Fatalf("args %q, dir %q, process %v", c.Args, c.Dir, c.Process)
	}
}

func TestActionEditFileCommand(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows editor arguments are covered by TestWindowsEditorKeepsBackslashesAndQuotedArguments")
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
		want := tracker.Command{Name: "/bin/sh", Args: []string{"-c", tc.script, "rolecall-editor", path}}
		if got := tracker.EditFile(tc.editor, path, tc.line); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", tc.editor, got, want)
		}
	}
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "from-env")
	if got := tracker.EditFile("", path, 0).Args[1]; got != `exec from-env "$1"` {
		t.Errorf("unset Editor ran %q", got)
	}
}

func TestActionEditorGetsTheHostilePathAsOneArgument(t *testing.T) {
	t.Parallel()
	testenv.SkipOnWindows(t, "Windows allows no file name holding a quote or angle bracket")
	path := filepath.Join(actionHostileDirs(t)[0], "jd.md")
	out, err := tracker.EditFile(`printf '%s\0'`, path, 0).Cmd().Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != path+"\x00" {
		t.Fatalf("the Editor got %q, want %q", got, path)
	}
}

// actionWorkspace opens a copy of the fixture Workspace and returns one of its Applications.
func actionWorkspace(t *testing.T, files ...string) (*store.Store, store.Application) {
	t.Helper()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs", "SWE", "docs-ready")
	for _, name := range files {
		actionWrite(t, filepath.Join(folder, name), "new "+filepath.Base(name))
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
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
	t.Parallel()
	s, a := actionWorkspace(t)
	notes := filepath.Join(a.Folder, "notes.md")
	got, err := tracker.EditNotes(s, "vi", a.Folder)
	if err != nil || !reflect.DeepEqual(got, tracker.EditFile("vi", notes, 0)) {
		t.Fatalf("notes: %+v, %v", got, err)
	}
	config := filepath.Join(t.TempDir(), "rolecall", "config.toml")
	got, err = tracker.EditConfig("vi", config)
	if err != nil || !reflect.DeepEqual(got, tracker.EditFile("vi", config, 0)) {
		t.Fatalf("config: %+v, %v", got, err)
	}
	for _, path := range []string{notes, config} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("not created: %v", err)
		}
	}
	if _, err := tracker.EditNotes(s, "vi", t.TempDir()); err == nil {
		t.Error("a folder that is not an Application was accepted")
	}
}

func TestFirstShellWord(t *testing.T) {
	t.Parallel()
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
		if got := tracker.FirstShellWord(command); got != want {
			t.Errorf("FirstShellWord(%q) = %q, want %q", command, got, want)
		}
	}
}

func TestActionDesktopCommands(t *testing.T) {
	t.Parallel()
	const path = "/tmp/Owner Resume.pdf"
	for _, tc := range []struct {
		name string
		got  tracker.Command
		want tracker.Command
	}{
		{"mac reveal", tracker.DesktopCommand("darwin", path, true), tracker.Command{Name: "open", Args: []string{"-R", path}}},
		{"linux", tracker.DesktopCommand("linux", path, true), tracker.Command{Name: "xdg-open", Args: []string{path}}},
		{"windows", tracker.DesktopCommand("windows", path, false),
			tracker.Command{Name: "rundll32.exe", Args: []string{"url.dll,FileProtocolHandler", path}}},
		{"WSL with wslview", tracker.WSLDesktopCommand(path, true, true), tracker.Command{Name: "wslview", Args: []string{path}}},
		{"WSL file without either", tracker.WSLDesktopCommand(path, false, false),
			tracker.Command{Name: "/bin/sh", Args: []string{"-c", `explorer.exe "$(wslpath -w "$1")"; [ $? -le 1 ]`, "rolecall-open", path}}},
	} {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, tc.got, tc.want)
		}
	}
	if runtime.GOOS == "linux" && !process.IsWSL() {
		if got := tracker.Open(path, false); !reflect.DeepEqual(got, tracker.DesktopCommand("linux", path, false)) {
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

// Every front end imports internal/tracker, so none of its files may import a terminal library.
func TestActionPackageImportsNoTerminalLibrary(t *testing.T) {
	t.Parallel()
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
