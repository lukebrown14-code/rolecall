package config_test

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

func patchFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".config/rolecall/config.toml")
	if body != "" {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPatchKeepsCommentsAndOtherLines(t *testing.T) {
	p := patchFile(t, "# my config\nworkspace = \"~/work\" # where\n\n# editor of choice\neditor = 'vim' # old\nfollow_up_days = 14\n")
	if _, err := config.Patch(p, "editor", "nano"); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Patch(p, "follow_up_days", 30); err != nil {
		t.Fatal(err)
	}
	want := "# my config\nworkspace = \"~/work\" # where\n\n# editor of choice\neditor = \"nano\" # old\nfollow_up_days = 30\n"
	if got := read(t, p); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestPatchAddsMissingKeyAndCreatesFile(t *testing.T) {
	p := patchFile(t, "# c\nworkspace = \"/w\"\n[other]\nx = 1\n")
	if _, err := config.Patch(p, "editor", `claude "/{skill} {dir}"`); err != nil {
		t.Fatal(err)
	}
	want := "# c\nworkspace = \"/w\"\neditor = \"claude \\\"/{skill} {dir}\\\"\"\n[other]\nx = 1\n"
	if got := read(t, p); got != want {
		t.Fatalf("got:\n%s", got)
	}
	n := patchFile(t, "")
	if _, err := config.Patch(n, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if got := read(t, n); got != "compact_rows = true\n" {
		t.Fatalf("new file: %q", got)
	}
}

func TestCompactRowsParsedAndRoundTrips(t *testing.T) {
	home := t.TempDir()
	p := config.Path(home)
	if _, err := config.Patch(p, "workspace", "/w"); err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(home, ""); err != nil || c.CompactRows {
		t.Fatalf("default: %+v %v", c, err)
	}
	if _, err := config.Patch(p, "editor", `a "b" \ c`); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Patch(p, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(home, ""); err != nil || !c.CompactRows || c.Editor != `a "b" \ c` {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestPatchFixtureConfigKeepsEveryComment(t *testing.T) {
	orig, err := os.ReadFile("../../../fixtures/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	p := patchFile(t, string(orig))
	if _, err := config.Patch(p, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	want := string(orig) + "compact_rows = true\n"
	if got := read(t, p); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

// A crash part way through a save must leave the old file whole, so the new text goes to a
// file of its own that then takes config.toml's place: whoever has the old one open still
// reads all of it.
func TestPatchNeverWritesIntoTheFileInPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not replace a file that is open")
	}
	const old = "workspace = \"/w\" # mine\n"
	p := patchFile(t, old)
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := config.Patch(p, "compact_rows", true); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(f); err != nil || string(b) != old {
		t.Errorf("the old file now reads %q, %v; want it untouched", b, err)
	}
	if got, want := read(t, p), old+"compact_rows = true\n"; got != want {
		t.Errorf("config.toml = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil || len(entries) != 1 {
		t.Errorf("the folder holds %v, %v; want config.toml alone", entries, err)
	}
}

// A config.toml kept elsewhere, as dotfiles are, stays a link to the file that is saved.
func TestPatchSavesThroughALink(t *testing.T) {
	p := patchFile(t, "")
	target := filepath.Join(t.TempDir(), "dotfiles.toml")
	if err := os.WriteFile(target, []byte("editor = \"vim\"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Skip(err)
	}
	if _, err := config.Patch(p, "editor", "nano"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, target); got != "editor = \"nano\"\n" {
		t.Errorf("the linked file = %q", got)
	}
	if info, err := os.Lstat(p); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.toml is no longer a link: %v, %v", info, err)
	}
	if info, err := os.Stat(target); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Errorf("the linked file's mode = %v, %v; want it kept", info, err)
	}
}

// A file the Owner made read-only is not replaced.
func TestPatchRefusesAReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anything")
	}
	const old = "editor = \"vim\"\n"
	p := patchFile(t, old)
	if err := os.Chmod(p, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Patch(p, "editor", "nano"); err == nil {
		t.Error("a read-only config.toml was written")
	}
	if got := read(t, p); got != old {
		t.Errorf("config.toml = %q, want it untouched", got)
	}
}

// Any text saved must load again, on its one line.
func TestPatchEscapesWhatAStringCannotHold(t *testing.T) {
	home := t.TempDir()
	p := config.Path(home)
	const editor = "a \"b\" \\ c\n\t\x7f--wait"
	for range 2 { // the second replaces the first
		if _, err := config.Patch(p, "editor", editor); err != nil {
			t.Fatal(err)
		}
	}
	if c, err := config.Load(home, "/w"); err != nil || c.Editor != editor {
		t.Errorf("Editor = %q, %v; want %q", c.Editor, err, editor)
	}
}

func TestPatchRefusesToLeaveAFileItCannotRead(t *testing.T) {
	for old, value := range map[string]string{"editor = \"\"\"\ncode\n\"\"\"\n": "nano", "editor = \"vim\"\n": "/bin/\xff"} {
		p := patchFile(t, old)
		if _, err := config.Patch(p, "editor", value); err == nil || read(t, p) != old {
			t.Errorf("Patch = %v and left:\n%s", err, read(t, p))
		}
	}
}

func TestEditWithoutAFileChangePreservesTheFile(t *testing.T) {
	for name, changes := range map[string]map[string]any{
		"no keys":  nil,
		"same key": {"editor": "nano"},
	} {
		t.Run(name, func(t *testing.T) {
			p := patchFile(t, "editor = \"nano\" # keep\n")
			before, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := config.Edit(p, func(map[string]any) (map[string]any, error) { return changes, nil }); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || read(t, p) != "editor = \"nano\" # keep\n" {
				t.Fatal("no-op Edit changed the file identity, modification time, or contents")
			}
		})
	}
}

// patch works by line, so a line inside a longer string can look like the key.
func TestEditLeavesALongerStringAlone(t *testing.T) {
	const note = "note = \"\"\"\neditor = \"vim\"\n\"\"\"\n"
	for name, c := range map[string]struct {
		old   string
		value any
	}{
		"set to what it is": {note + "editor = \"nano\"\n", "nano"},
		"taken out":         {note, nil},
	} {
		p := patchFile(t, c.old)
		_, err := config.Edit(p, func(map[string]any) (map[string]any, error) { return map[string]any{"editor": c.value}, nil })
		if err == nil || read(t, p) != c.old {
			t.Errorf("%s: Edit = %v and left:\n%s", name, err, read(t, p))
		}
	}
}

// nan never equals itself, but a save beside it leaves it as it was.
func TestPatchSavesBesideNaN(t *testing.T) {
	for _, other := range []string{"score = nan\n", "limits = { low = 1, high = nan }\n"} {
		p := patchFile(t, other+"editor = \"vim\"\n")
		if _, err := config.Patch(p, "editor", "nano"); err != nil {
			t.Errorf("beside %q: %v", other, err)
		}
		if got, want := read(t, p), other+"editor = \"nano\"\n"; got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	}
}

func TestEditTakesAKeyOutAndKeepsItsComment(t *testing.T) {
	p := patchFile(t, "theme = \"dark\" # evenings\neditor = \"vim\"\n")
	if _, err := config.Edit(p, func(map[string]any) (map[string]any, error) {
		return map[string]any{"theme": nil, "editor": nil, "plugin": nil}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, p); got != "# evenings\n" {
		t.Errorf("got:\n%s", got)
	}
}

func TestPatchPreservesSpecialCharactersInWorkspacePath(t *testing.T) {
	p := patchFile(t, "workspace = \"old\" # keep\n")
	want := filepath.Join(t.TempDir(), "a café \"quoted\"\n")
	if _, err := config.Patch(p, "workspace", want); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(filepath.Dir(p)))
	got, err := config.Load(t.TempDir(), "")
	if err != nil || got.Workspace != want {
		t.Fatalf("read back Workspace = %q, %v, want %q", got.Workspace, err, want)
	}
}
