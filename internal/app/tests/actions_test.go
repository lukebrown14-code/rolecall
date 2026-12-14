package app_test

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestActionPluginCommands(t *testing.T) {
	const plugin, workspace = "/plugin", "/work space"
	script := func(name string) string { return filepath.Join(plugin, "scripts", name) }
	for _, tc := range []struct {
		name string
		got  app.Command
		args []string
	}{
		{"fetch an ad", app.FetchAd(plugin, workspace, "https://example.test/a?b=1&c=$(x)"),
			[]string{script("new-job.py"), "--fetch-only", "--url", "https://example.test/a?b=1&c=$(x)", "--data", workspace}},
		{"check a Source", app.CheckSource(plugin, workspace, "greenhouse"),
			[]string{script("sweep.py"), "--data", workspace, "--test-source", "greenhouse"}},
	} {
		if want := (app.Command{Name: "python3", Args: tc.args}); !reflect.DeepEqual(tc.got, want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, tc.got, want)
		}
	}
}

func TestActionCommandBecomesAnUnstartedProcess(t *testing.T) {
	c := app.Command{Name: "/bin/sh", Args: []string{"-c", "true"}, Dir: "/somewhere"}.Cmd()
	if !reflect.DeepEqual(c.Args, []string{"/bin/sh", "-c", "true"}) || c.Dir != "/somewhere" || c.Process != nil {
		t.Fatalf("args %q, dir %q, process %v", c.Args, c.Dir, c.Process)
	}
}

func TestActionBuildable(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    store.Application
		want bool
	}{
		{"written Lead", store.Application{Status: store.StatusLead, Documents: store.DocsWritten}, true},
		{"ready Draft", store.Application{Status: store.StatusDraft, Documents: store.DocsReady}, true},
		{"nothing written", store.Application{Status: store.StatusDraft}, false},
		{"already sent", store.Application{Status: store.StatusApplied, Documents: store.DocsReady}, false},
		{"malformed", store.Application{Status: store.StatusDraft, Documents: store.DocsReady, Malformed: errors.New("bad meta.yml")}, false},
	} {
		if got := app.Buildable(tc.a); got != tc.want {
			t.Errorf("%s: Buildable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A Build runs in process, not build.py: with stand-ins for pandoc and typst and no
// python3 on PATH it publishes a PDF, and a failure keeps the notes before the reason.
func TestActionBuildRunsThePipeline(t *testing.T) {
	testenv.FakeBuildTools(t)
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "jobs", "SWE", "fern")
	if err := os.MkdirAll(filepath.Join(root, "cv"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(folder, "resume.md"), filepath.Join(root, "cv", "general.md")} {
		if err := os.WriteFile(path, []byte("Too short.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plugin, err := filepath.Abs("../../../plugin")
	if err != nil {
		t.Fatal(err)
	}

	got := app.BuildApplication(t.Context(), s, plugin, folder)
	if got.Err == nil || !strings.HasPrefix(got.Output, "Gate: cover-letter.md is empty.") {
		t.Fatalf("Application build = %+v, want the letter gate", got)
	}
	// The fixture Profile has no General headline, which only the CV build needs.
	cv := app.BuildCV(t.Context(), s, plugin, "general")
	if cv.Err == nil || !strings.HasPrefix(cv.Output, "headline: profile/master-profile.md has no General row") {
		t.Fatalf("CV build = %+v, want the headline gate", cv)
	}
}

func TestActionParseFetch(t *testing.T) {
	const link = "https://example.test/a"
	ok := app.ParseFetch(link, process.CapturedResult{Stdout: `{"jd":"An ad","signals":[["Visa ","visa"],[""],[]],"meta":{"role":"SRE","company":"Fern","closes":"2030-01-02"}}`})
	want := app.FetchResult{URL: link, JD: "An ad", Signals: []string{"Visa"},
		Meta: app.FetchMeta{Role: "SRE", Company: "Fern", Closes: "2030-01-02"}}
	if !reflect.DeepEqual(ok, want) {
		t.Fatalf("success = %+v, want %+v", ok, want)
	}
	for _, tc := range []struct {
		name string
		r    process.CapturedResult
		want string
	}{
		{"a known kind", process.CapturedResult{Stderr: "  WARNING\n  text\n" + `{"error":"403","kind":"blocked"}`, Err: errors.New("x")},
			"The site refused the request, as many job sites do. Paste the job description instead"},
		{"an unknown kind", process.CapturedResult{Stderr: `{"error":"New failure.","kind":"later"}`, Err: errors.New("x")}, "New failure."},
		{"no JSON line", process.CapturedResult{Stderr: "  WARNING\n  Needs a login.\n", Err: errors.New("x")}, "Needs a login."},
		{"no output", process.CapturedResult{Err: errors.New("x")}, app.FetchGenericReason},
		{"unparsable success", process.CapturedResult{Stdout: "<html>"}, app.FetchGenericReason},
		{"an empty ad", process.CapturedResult{Stdout: `{"jd":"  "}`}, app.FetchGenericReason},
	} {
		if got := app.ParseFetch(link, tc.r); !reflect.DeepEqual(got, app.FetchResult{URL: link, Failed: tc.want}) {
			t.Errorf("%s: got %+v, want Failed %q", tc.name, got, tc.want)
		}
	}
}

func TestActionParseSourceCheck(t *testing.T) {
	got, err := app.ParseSourceCheck("greenhouse", process.CapturedResult{
		Stdout: "noise\n" + `{"name":"other","ok":true,"count":41,"access":"works","note":"n"}` + "\n"})
	want := app.SourceCheck{Name: "greenhouse", OK: true, Count: 41, Access: "works", Note: "n"}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
	for _, tc := range []struct {
		r    process.CapturedResult
		want string
	}{
		{process.CapturedResult{Stderr: "\n boom \nmore", Err: errors.New("exit status 1")}, "checking greenhouse failed: boom"},
		{process.CapturedResult{Err: errors.New("python3 not found")}, "checking greenhouse failed: python3 not found"},
		{process.CapturedResult{}, "checking greenhouse failed: no output"},
	} {
		if _, err := app.ParseSourceCheck("greenhouse", tc.r); err == nil || err.Error() != tc.want {
			t.Errorf("err = %v, want %q", err, tc.want)
		}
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

func TestActionCopyLink(t *testing.T) {
	const link = "https://example.test/a"
	var copied string
	if err := app.CopyLink(link, func(s string) error { copied = s; return nil }); err != nil || copied != link {
		t.Fatalf("copied %q, %v", copied, err)
	}
	failed := errors.New("pbcopy failed")
	if err := app.CopyLink(link, func(string) error { return failed }); err != failed {
		t.Errorf("err = %v, want the writer's", err)
	}
	// With no writer the system's clipboard program is used; an empty PATH has none.
	t.Setenv("PATH", t.TempDir())
	if err := app.CopyLink(link, nil); !errors.Is(err, app.ErrNoClipboard) {
		t.Errorf("err = %v, want ErrNoClipboard", err)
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

func actionRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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

func TestActionDownloadAsksBeforeReplacing(t *testing.T) {
	s, a := actionWorkspace(t, "out/a.pdf", "out/b.pdf", "out/c.pdf")
	all := a.PDFs
	if len(all) < 3 {
		t.Fatalf("fixture PDFs = %q", all)
	}
	// taken puts an older file in the downloads folder under each of the first two names.
	taken := func() string {
		dir := t.TempDir()
		actionWrite(t, filepath.Join(dir, all[0]), "old")
		actionWrite(t, filepath.Join(dir, all[1]), "old")
		return dir
	}
	copyTo := func(d *app.Download, wantClash bool, file int) {
		t.Helper()
		clash, err := d.Copy()
		if err != nil || clash != wantClash {
			t.Fatalf("Copy = %v, %v; want clash %v", clash, err, wantClash)
		}
		if !clash {
			return
		}
		if at, total := d.Position(); at != file || total != len(all) || d.Clash() != all[file-1] {
			t.Fatalf("stopped at %d of %d (%s), want file %d", at, total, d.Clash(), file)
		}
	}

	dir := taken()
	d := app.ApplicationDownload(s, a, dir)
	if d.Folder() != a.Folder {
		t.Fatalf("Folder = %q", d.Folder())
	}
	copyTo(&d, true, 1)
	d.Skip()
	copyTo(&d, true, 2)
	if err := d.Overwrite(); err != nil {
		t.Fatal(err)
	}
	copyTo(&d, false, 0)
	if d.Copied() != len(all)-1 || actionRead(t, filepath.Join(dir, all[0])) != "old" || actionRead(t, filepath.Join(dir, all[1])) == "old" {
		t.Fatalf("copied %d; skip and overwrite not honoured", d.Copied())
	}

	dir = taken()
	d = app.ApplicationDownload(s, a, dir)
	copyTo(&d, true, 1)
	if err := d.OverwriteRest(); err != nil {
		t.Fatal(err)
	}
	copyTo(&d, false, 0)
	if d.Copied() != len(all) || actionRead(t, filepath.Join(dir, all[0])) == "old" || actionRead(t, filepath.Join(dir, all[1])) == "old" {
		t.Fatalf("copied %d; overwrite all not honoured", d.Copied())
	}
}

func TestActionCVDownload(t *testing.T) {
	s, _ := actionWorkspace(t)
	actionWrite(t, filepath.Join(s.Root(), "cv", "general.md"), "# CV")
	actionWrite(t, filepath.Join(s.Root(), "cv", "out", "general", "CV.pdf"), "pdf")
	cvs, err := s.CVs()
	if err != nil || len(cvs) != 1 {
		t.Fatalf("CVs = %+v, %v", cvs, err)
	}
	dir := t.TempDir()
	d := app.CVDownload(s, cvs[0], dir)
	clash, err := d.Copy()
	if err != nil || clash || d.Copied() != 1 || d.Folder() != s.Root() || actionRead(t, filepath.Join(dir, "CV.pdf")) != "pdf" {
		t.Fatalf("clash %v, err %v, copied %d, from %q", clash, err, d.Copied(), d.Folder())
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

// actionRunHarness runs a Harness command through the real /bin/sh with only fake Harness
// programs on PATH, each of which reports its start folder and arguments.
func actionRunHarness(t *testing.T, template, skill, dir string) (pwd string, args []string) {
	t.Helper()
	bin, workspace := t.TempDir(), t.TempDir()
	for _, name := range []string{"harness", "claude", "codex", "gemini", "opencode"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nprintf '%s\\0' \"$(pwd -P)\" \"$@\"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	c := app.Harness(template, skill, dir, workspace).Cmd()
	c.Env = []string{"PATH=" + bin}
	out, err := c.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Log(string(exit.Stderr))
		}
		t.Fatalf("%s: %v", template, err)
	}
	for _, where := range []string{workspace, dir, filepath.Dir(dir)} {
		if _, err := os.Stat(filepath.Join(where, "pwned")); err == nil {
			t.Fatalf("%s: the folder name executed a command", template)
		}
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	pwd = got[0]
	// Name the two folders the Harness may start in, however the system spells them.
	for name, path := range map[string]string{"the Workspace": workspace, "the Application": dir} {
		if real, err := filepath.EvalSymlinks(path); err == nil && real == pwd {
			pwd = name
		}
	}
	return pwd, got[1:]
}

// Every command docs/harnesses.md tells the Owner to set hands the folder over literally.
func TestActionHarnessRunsTheDocumentedCommands(t *testing.T) {
	var documented []string
	for _, m := range regexp.MustCompile(`(?m)^harness = '(.*)'$`).FindAllStringSubmatch(actionRead(t, "../../../docs/harnesses.md"), -1) {
		documented = append(documented, m[1])
	}
	if len(documented) != 4 {
		t.Fatalf("docs/harnesses.md harness lines = %q; update this test with them", documented)
	}
	const skill = "assess-fit"
	const prompt = "Use the " + skill + " skill for this rolecall Application."
	for _, dir := range actionHostileDirs(t) {
		want := map[string]struct {
			pwd  string
			args []string
		}{
			"claude":   {"the Workspace", []string{"/rolecall:" + skill + " " + dir}},
			"codex":    {"the Workspace", []string{"exec", "--cd", dir, prompt}},
			"gemini":   {"the Application", []string{"-p", prompt}},
			"opencode": {"the Application", []string{"run", prompt}},
		}
		for _, template := range documented {
			program := app.FirstShellWord(template)
			if program == "cd" {
				program = app.FirstShellWord(template[strings.Index(template, "&& ")+3:])
			}
			expect, ok := want[program]
			if !ok {
				t.Fatalf("no expectation for %q", template)
			}
			pwd, args := actionRunHarness(t, template, skill, dir)
			if pwd != expect.pwd || !reflect.DeepEqual(args, expect.args) {
				t.Errorf("%s in %q: started in %s with %q, want %s with %q", program, dir, pwd, args, expect.pwd, expect.args)
			}
		}
	}
}

// docs/harnesses.md: {dir} may be bare or inside either kind of quotes.
func TestActionHarnessQuotesThePlaceholdersWhereTheySit(t *testing.T) {
	const skill = "draft-follow-up"
	for _, dir := range actionHostileDirs(t) {
		for _, tc := range []struct {
			template string
			want     []string
		}{
			{`harness {dir} {skill}`, []string{dir, skill}},
			{`harness --dir={dir}/x`, []string{"--dir=" + dir + "/x"}},
			{`harness "{skill}: {dir}"`, []string{skill + ": " + dir}},
			{`harness '{dir}' 'run {skill} in {dir} now'`, []string{dir, "run " + skill + " in " + dir + " now"}},
			{`harness "say \"{dir}\"" \'{dir}`, []string{`say "` + dir + `"`, "'" + dir}},
			{`harness "it's {dir}" 'a "{dir}" b'`, []string{"it's " + dir, `a "` + dir + `" b`}},
		} {
			if _, args := actionRunHarness(t, tc.template, skill, dir); !reflect.DeepEqual(args, tc.want) {
				t.Errorf("%s: got %q, want %q", tc.template, args, tc.want)
			}
		}
	}
}

func TestActionHarnessCommandKeepsTheFolderOutOfTheScript(t *testing.T) {
	dir := actionHostileDirs(t)[0]
	got := app.Harness(`claude "/rolecall:{skill} {dir}" '{dir}' {dir}`, "assess-fit", dir, "/workspace")
	want := app.Command{Name: "/bin/sh", Dir: "/workspace", Args: []string{"-c",
		`claude "/rolecall:${2} ${1}" ''"${1}"'' "${1}"`, "rolecall-harness", dir, "assess-fit"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	abs, err := filepath.Abs("jobs/a")
	if err != nil {
		t.Fatal(err)
	}
	if got := app.Harness("x {dir}", "s", "jobs/a", "").Args[3]; got != abs {
		t.Fatalf("a relative folder reached the Harness as %q, want %q", got, abs)
	}
}

func TestActionHarnessError(t *testing.T) {
	const status = 7
	_, err := app.Command{Name: "/bin/sh", Args: []string{"-c", "exit " + strconv.Itoa(status)}}.Cmd().Output()
	if got := app.HarnessError(err); got == nil || got.Error() != "Harness exited with status 7" {
		t.Errorf("exit = %v", got)
	}
	other := errors.New("no shell")
	if app.HarnessError(other) != other || app.HarnessError(nil) != nil {
		t.Error("other errors must pass through")
	}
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
