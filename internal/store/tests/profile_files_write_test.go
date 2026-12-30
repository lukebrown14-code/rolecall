package store_test

import (
	"errors"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// profileFileRoot is the fixture Workspace, not yet imported, whose profile/ holds exactly
// these files, so none of the three exists unless it is given.
func profileFileRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	for _, name := range store.EditableProfileFiles() {
		if err := os.Remove(filepath.Join(root, "profile", name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, "profile", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// profileFileStore is the imported Workspace of profileFileRoot.
func profileFileStore(t *testing.T, files map[string]string) *store.Store {
	t.Helper()
	return openWorkspace(t, profileFileRoot(t, files))
}

// profileFileOnDisk is the text of the Profile file name as the store holds it; the file
// must exist.
func profileFileOnDisk(t *testing.T, s *store.Store, name string) string {
	t.Helper()
	d, err := s.ReadProfileFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Exists() {
		t.Fatalf("%s does not exist", name)
	}
	return string(d.Bytes())
}

func profileFileRevision(t *testing.T, s *store.Store, name string) string {
	t.Helper()
	d, err := s.ReadProfileFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return d.Revision()
}

func TestEditableProfileFilesAreTheThreeAndNotTheMasterProfile(t *testing.T) {
	t.Parallel()
	got := store.EditableProfileFiles()
	want := []string{"projects.md", "writing-preferences.md", "phrasing-bank.md"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("EditableProfileFiles = %v, want %v", got, want)
	}
	got[0] = "changed"
	if store.EditableProfileFiles()[0] != "projects.md" {
		t.Fatal("the list can be changed by a caller")
	}
}

func TestWriteProfileFileRefusesAnyNameButTheThree(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, nil)
	outside := filepath.Join(filepath.Dir(s.Root()), "escaped.md")
	for _, name := range []string{
		"master-profile.md", "form-answers.yml", "../cv/general.md", "../../escaped.md", outside,
		"/etc/passwd", "projects.md/", "./projects.md", "sub/projects.md", `..\projects.md`, "PROJECTS.md",
		"projects.md ", "projects.md\x00", "projects.md\n", "", ".", "..", "projects.MD", ".previous/projects.md",
	} {
		_, err := s.WriteProfileFile(name, "x\n", "")
		if !errors.Is(err, store.ErrProfileFileName) {
			t.Errorf("WriteProfileFile(%q) err = %v, want ErrProfileFileName", name, err)
		}
		if _, err := s.ReadProfileFile(name); !errors.Is(err, store.ErrProfileFileName) {
			t.Errorf("ReadProfileFile(%q) err = %v, want ErrProfileFileName", name, err)
		}
		if err := s.PutProfileFileBack(name, store.ProfileFileEdit{}); !errors.Is(err, store.ErrProfileFileName) {
			t.Errorf("PutProfileFileBack(%q) err = %v, want ErrProfileFileName", name, err)
		}
	}
	if _, err := os.Lstat(outside); err == nil {
		t.Error("a file was written outside profile/")
	}
	if got := readMasterProfile(t, s); strings.Contains(got, "x\n") && !strings.Contains(got, "Contact") {
		t.Errorf("master-profile.md was written: %q", got)
	}
}

func TestWriteProfileFileKeepsTheTextExactly(t *testing.T) {
	t.Parallel()
	// Every byte a text box can hold comes back as typed: no trimming, no added newline,
	// blank lines, trailing spaces, tabs, Unicode, and Markdown that looks like markup.
	for name, text := range map[string]string{
		"no trailing newline":   "# Projects\n\n- one",
		"two trailing newlines": "# Projects\n\n\n",
		"leading newline":       "\n\n# Projects\n",
		"trailing spaces":       "a  \n\tb\t\n",
		"unicode":               "Café — 日本語 🚀\n",
		"markup":                "<script>alert(1)</script>\n## not a heading in a section\n```\n",
		"empty":                 "",
	} {
		t.Run(name, func(t *testing.T) {
			s := profileFileStore(t, map[string]string{"projects.md": "old\n"})
			rev := profileFileRevision(t, s, "projects.md")
			edit, err := s.WriteProfileFile("projects.md", text, rev)
			if err != nil {
				t.Fatal(err)
			}
			if got := profileFileOnDisk(t, s, "projects.md"); got != text {
				t.Fatalf("projects.md = %q, want %q", got, text)
			}
			if !edit.Changed() || edit.Revision() != profileFileRevision(t, s, "projects.md") {
				t.Errorf("edit = %+v does not name what was written", edit)
			}
		})
	}
}

func TestWriteProfileFileKeepsTheFilesLineEnding(t *testing.T) {
	t.Parallel()
	// A browser hands every line break back as CRLF; the file keeps its own.
	for _, tc := range []struct{ name, was, typed, want string }{
		{"LF file", "a\nb\n", "a\r\nb\r\nc\r\n", "a\nb\nc\n"},
		{"CRLF file", "a\r\nb\r\n", "a\r\nb\r\nc\r\n", "a\r\nb\r\nc\r\n"},
		{"CRLF file, LF typed", "a\r\nb\r\n", "a\nb\nc\n", "a\r\nb\r\nc\r\n"},
		{"no break yet", "a", "a\r\nb", "a\nb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := profileFileStore(t, map[string]string{"projects.md": tc.was})
			if _, err := s.WriteProfileFile("projects.md", tc.typed, profileFileRevision(t, s, "projects.md")); err != nil {
				t.Fatal(err)
			}
			if got := profileFileOnDisk(t, s, "projects.md"); got != tc.want {
				t.Fatalf("projects.md = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWriteProfileFileWritesNothingWhenTheTextIsTheFiles(t *testing.T) {
	t.Parallel()
	// The browser's CRLF version of an LF or CRLF file is the same text: saving it must
	// not touch the file or offer an Undo.
	for _, was := range []string{"a\nb\n", "a\r\nb\r\n"} {
		s := profileFileStore(t, map[string]string{"projects.md": was})
		edit, err := s.WriteProfileFile("projects.md", "a\r\nb\r\n", profileFileRevision(t, s, "projects.md"))
		if err != nil {
			t.Fatal(err)
		}
		if edit.Changed() || profileFileOnDisk(t, s, "projects.md") != was {
			t.Errorf("a save of the same text wrote the file (%q): %+v", was, edit)
		}
	}
}

func TestWriteProfileFileRefusesALineEndingItCannotKeep(t *testing.T) {
	t.Parallel()
	for name, was := range map[string]string{"mixed": "a\r\nb\nc\n", "bare CR": "a\rb\r"} {
		s := profileFileStore(t, map[string]string{"projects.md": was})
		d, err := s.ReadProfileFile("projects.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Text(); !errors.Is(err, store.ErrProfileFileEnding) {
			t.Errorf("%s: Text err = %v, want ErrProfileFileEnding", name, err)
		}
		if _, err := s.WriteProfileFile("projects.md", "x\n", d.Revision()); !errors.Is(err, store.ErrProfileFileEnding) {
			t.Errorf("%s: write err = %v, want ErrProfileFileEnding", name, err)
		}
		if got := profileFileOnDisk(t, s, "projects.md"); got != was {
			t.Errorf("%s: the file was changed: %q", name, got)
		}
	}
}

func TestWriteProfileFileRefusesTextItCannotKeepExactly(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, map[string]string{"projects.md": "old\n"})
	rev := profileFileRevision(t, s, "projects.md")
	for name, text := range map[string]string{
		"NUL": "a\x00b\n", "not UTF-8": "a\xffb\n", "too large": strings.Repeat("x", 300<<10),
	} {
		if _, err := s.WriteProfileFile("projects.md", text, rev); !errors.Is(err, store.ErrProfileFileText) {
			t.Errorf("%s: err = %v, want ErrProfileFileText", name, err)
		}
	}
	if got := profileFileOnDisk(t, s, "projects.md"); got != "old\n" {
		t.Errorf("the file was changed: %q", got)
	}
	// A file that is not text is not imported, so it is never opened for editing.
	if s, err := store.OpenWorkspace(profileFileRoot(t, map[string]string{"projects.md": "a\xffb"})); err == nil {
		_ = s.Close()
		t.Error("imported a Profile file that is not UTF-8")
	}
}

func TestWriteProfileFileRefusesAChangedFileAndKeepsIt(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, map[string]string{"projects.md": "one\n"})
	rev := profileFileRevision(t, s, "projects.md")
	// Another writer (the MCP server, another window) saves the file first.
	setProfileFile(t, openWorkspace(t, s.Root()), "projects.md", "edited by hand\n")
	_, err := s.WriteProfileFile("projects.md", "mine\n", rev)
	var path *os.PathError
	if !errors.Is(err, store.ErrProfileFileChanged) || !errors.As(err, &path) || !strings.HasSuffix(path.Path, filepath.Join("profile", "projects.md")) {
		t.Fatalf("err = %v, want ErrProfileFileChanged naming the file", err)
	}
	if got := profileFileOnDisk(t, s, "projects.md"); got != "edited by hand\n" {
		t.Fatalf("projects.md = %q: the changed file was overwritten", got)
	}
	// A file that appeared since the editor read "no file" is just as much a change; a file
	// that went since it was read is too.
	s = profileFileStore(t, map[string]string{"writing-preferences.md": "new\n"})
	if _, err := s.WriteProfileFile("writing-preferences.md", "mine\n", ""); !errors.Is(err, store.ErrProfileFileChanged) {
		t.Errorf("a file that appeared: err = %v", err)
	}
	if _, err := s.WriteProfileFile("projects.md", "mine\n", "0123"); !errors.Is(err, store.ErrProfileFileChanged) {
		t.Errorf("a file that went: err = %v", err)
	}
	if d, err := s.ReadProfileFile("projects.md"); err != nil || d.Exists() {
		t.Errorf("a write for a file that went made it: %v, %v", d.Exists(), err)
	}
}

// The import refuses a Profile file that is a link, a folder, or in a profile/ that is a
// link, and never writes through one.
func TestImportRefusesAProfileFileThatIsNotARegularFile(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(outside, []byte("not yours\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func(root string) error{
		"the file is a link": func(root string) error {
			return os.Symlink(outside, filepath.Join(root, "profile", "projects.md"))
		},
		"the file is a folder": func(root string) error {
			return os.Mkdir(filepath.Join(root, "profile", "projects.md"), 0o700)
		},
		"profile/ is a link": func(root string) error {
			dir := filepath.Join(root, "profile")
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			return os.Symlink(t.TempDir(), dir)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := profileFileRoot(t, nil)
			if err := make(root); err != nil {
				t.Fatal(err)
			}
			if s, err := store.OpenWorkspace(root); err == nil {
				_ = s.Close()
				t.Error("imported it")
			}
		})
	}
	if b, _ := os.ReadFile(outside); string(b) != "not yours\n" {
		t.Errorf("a file behind a link changed: %q", b)
	}
}

func TestWriteProfileFileMakesAMissingFile(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, nil)
	edit, err := s.WriteProfileFile("phrasing-bank.md", "# Phrases\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if !edit.Created() || profileFileOnDisk(t, s, "phrasing-bank.md") != "# Phrases\n" {
		t.Errorf("the file was not made: %+v", edit)
	}
}

func TestPutProfileFileBackRestoresTheExactBytes(t *testing.T) {
	t.Parallel()
	for _, was := range []string{"one\n", "crlf\r\nfile\r\n", "no newline", "", "  spaced \n\n\n"} {
		s := profileFileStore(t, map[string]string{"projects.md": was})
		edit, err := s.WriteProfileFile("projects.md", "changed entirely\n", profileFileRevision(t, s, "projects.md"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.PutProfileFileBack("projects.md", edit); err != nil {
			t.Fatal(err)
		}
		if got := profileFileOnDisk(t, s, "projects.md"); got != was {
			t.Errorf("after Undo projects.md = %q, want %q", got, was)
		}
	}
}

func TestPutProfileFileBackRemovesAFileTheWriteMade(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, nil)
	edit, err := s.WriteProfileFile("projects.md", "made\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutProfileFileBack("projects.md", edit); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ReadProfileFile("projects.md"); err != nil || d.Exists() {
		t.Errorf("the file the write made is still there: %v, %v", d.Exists(), err)
	}
}

func TestPutProfileFileBackRefusesAFileThatChangedSince(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, map[string]string{"projects.md": "one\n"})
	edit, err := s.WriteProfileFile("projects.md", "two\n", profileFileRevision(t, s, "projects.md"))
	if err != nil {
		t.Fatal(err)
	}
	setProfileFile(t, openWorkspace(t, s.Root()), "projects.md", "three, by hand\n")
	if err := s.PutProfileFileBack("projects.md", edit); !errors.Is(err, store.ErrProfileFileChanged) {
		t.Fatalf("err = %v, want ErrProfileFileChanged", err)
	}
	if got := profileFileOnDisk(t, s, "projects.md"); got != "three, by hand\n" {
		t.Errorf("Undo overwrote a later change: %q", got)
	}
	// The same for a file the write made, and for one that has gone.
	s = profileFileStore(t, nil)
	edit, err = s.WriteProfileFile("projects.md", "made\n", "")
	if err != nil {
		t.Fatal(err)
	}
	setProfileFile(t, openWorkspace(t, s.Root()), "projects.md", "later\n")
	if err := s.PutProfileFileBack("projects.md", edit); !errors.Is(err, store.ErrProfileFileChanged) {
		t.Errorf("a made file that changed: err = %v", err)
	}
	if profileFileOnDisk(t, s, "projects.md") != "later\n" {
		t.Error("Undo removed a file that changed since")
	}
}

func TestWriteProfileFileLeavesTheOtherProfileFilesAlone(t *testing.T) {
	t.Parallel()
	s := profileFileStore(t, map[string]string{"projects.md": "p\n", "writing-preferences.md": "w\n"})
	master := readMasterProfile(t, s)
	if _, err := s.WriteProfileFile("projects.md", "changed\n", profileFileRevision(t, s, "projects.md")); err != nil {
		t.Fatal(err)
	}
	if got := profileFileOnDisk(t, s, "writing-preferences.md"); got != "w\n" {
		t.Errorf("another Profile file changed: %q", got)
	}
	if got := readMasterProfile(t, s); got != master {
		t.Errorf("master-profile.md changed: %q", got)
	}
}
