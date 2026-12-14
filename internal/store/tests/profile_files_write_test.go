package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// profileFileStore is a fixture Workspace whose profile/ holds exactly these files, so none
// of the three exists unless it is given.
func profileFileStore(t *testing.T, files map[string]string) *store.Store {
	t.Helper()
	s := fixtureProfileStore(t)
	for _, name := range store.EditableProfileFiles() {
		if err := os.Remove(filepath.Join(s.Root(), "profile", name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		path := filepath.Join(s.Root(), "profile", name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func profileFileOnDisk(t *testing.T, s *store.Store, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.Root(), "profile", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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
	// The browser's CRLF version of an LF or CRLF file is the same text: saving it must
	// not touch the file, make a copy or offer an Undo.
	for _, was := range []string{"a\nb\n", "a\r\nb\r\n"} {
		s := profileFileStore(t, map[string]string{"projects.md": was})
		path := filepath.Join(s.Root(), "profile", "projects.md")
		old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		edit, err := s.WriteProfileFile("projects.md", "a\r\nb\r\n", profileFileRevision(t, s, "projects.md"))
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if edit.Changed() || !info.ModTime().Equal(old) || profileFileOnDisk(t, s, "projects.md") != was {
			t.Errorf("a save of the same text wrote the file (%q): %+v, %v", was, edit, info.ModTime())
		}
		if _, err := os.Lstat(filepath.Join(s.Root(), "profile", ".previous", "projects.md")); err == nil {
			t.Error("a save of the same text kept a copy")
		}
	}
}

func TestWriteProfileFileRefusesALineEndingItCannotKeep(t *testing.T) {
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
	// A file already on disk that is not text is not opened for editing either.
	if err := os.WriteFile(filepath.Join(s.Root(), "profile", "projects.md"), []byte("a\xffb"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := s.ReadProfileFile("projects.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Text(); !errors.Is(err, store.ErrProfileFileText) {
		t.Errorf("Text of a non-UTF-8 file: %v", err)
	}
}

func TestWriteProfileFileRefusesAChangedFileAndKeepsIt(t *testing.T) {
	s := profileFileStore(t, map[string]string{"projects.md": "one\n"})
	rev := profileFileRevision(t, s, "projects.md")
	if err := os.WriteFile(filepath.Join(s.Root(), "profile", "projects.md"), []byte("edited by hand\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if _, err := os.Lstat(filepath.Join(s.Root(), "profile", "projects.md")); err == nil {
		t.Error("a write for a file that went made it")
	}
}

func TestWriteProfileFileRefusesALinkAndLeavesItsTarget(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(outside, []byte("not yours\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("the file is a link", func(t *testing.T) {
		s := profileFileStore(t, nil)
		if err := os.Symlink(outside, filepath.Join(s.Root(), "profile", "projects.md")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReadProfileFile("projects.md"); !errors.Is(err, store.ErrLinked) {
			t.Errorf("read err = %v, want ErrLinked", err)
		}
		_, err := s.WriteProfileFile("projects.md", "mine\n", "")
		var path *os.PathError
		if !errors.Is(err, store.ErrLinked) || !errors.As(err, &path) || !strings.HasSuffix(path.Path, "projects.md") {
			t.Errorf("write err = %v, want ErrLinked naming the file", err)
		}
		if err := s.PutProfileFileBack("projects.md", store.ProfileFileEdit{}); !errors.Is(err, store.ErrLinked) {
			t.Errorf("put back err = %v, want ErrLinked", err)
		}
	})
	t.Run("profile/ is a link", func(t *testing.T) {
		s := fixtureProfileStore(t)
		dir := filepath.Join(s.Root(), "profile")
		other := t.TempDir()
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, dir); err != nil {
			t.Fatal(err)
		}
		if _, err := s.WriteProfileFile("projects.md", "mine\n", ""); err == nil {
			t.Error("a linked profile/ was written through")
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Errorf("a file was made behind the link: %v", entries)
		}
	})
	t.Run(".previous is a link", func(t *testing.T) {
		s := profileFileStore(t, map[string]string{"projects.md": "old\n"})
		if err := os.Symlink(t.TempDir(), filepath.Join(s.Root(), "profile", ".previous")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.WriteProfileFile("projects.md", "mine\n", profileFileRevision(t, s, "projects.md")); err == nil {
			t.Error("the copy was made through a link")
		}
		if got := profileFileOnDisk(t, s, "projects.md"); got != "old\n" {
			t.Errorf("the file was replaced though its copy could not be made: %q", got)
		}
	})
	if b, _ := os.ReadFile(outside); string(b) != "not yours\n" {
		t.Errorf("a file behind a link changed: %q", b)
	}
}

func TestWriteProfileFileWritesRegularFilesOnly(t *testing.T) {
	s := profileFileStore(t, nil)
	if err := os.Mkdir(filepath.Join(s.Root(), "profile", "projects.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteProfileFile("projects.md", "mine\n", ""); err == nil {
		t.Fatal("a folder was replaced by a file")
	}
	if info, err := os.Lstat(filepath.Join(s.Root(), "profile", "projects.md")); err != nil || !info.IsDir() {
		t.Errorf("the folder is gone: %v, %v", info, err)
	}
}

func TestWriteProfileFileMakesAMissingFileOnlyInAnExistingFolder(t *testing.T) {
	s := profileFileStore(t, nil)
	edit, err := s.WriteProfileFile("phrasing-bank.md", "# Phrases\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if !edit.Created() || profileFileOnDisk(t, s, "phrasing-bank.md") != "# Phrases\n" {
		t.Errorf("the file was not made: %+v", edit)
	}
	info, err := os.Stat(filepath.Join(s.Root(), "profile", "phrasing-bank.md"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the new file is %v, %v; want private", info, err)
	}
	// No profile/ folder: refused, naming it, and not made.
	bare, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = bare.WriteProfileFile("projects.md", "x\n", "")
	var path *os.PathError
	if !errors.Is(err, store.ErrProfileFolder) || !errors.As(err, &path) || !strings.HasSuffix(path.Path, "profile") {
		t.Errorf("err = %v, want ErrProfileFolder naming profile/", err)
	}
	if _, err := os.Lstat(filepath.Join(bare.Root(), "profile")); err == nil {
		t.Error("the editor made profile/")
	}
}

func TestWriteProfileFileKeepsOneCopyOfWhatItReplaces(t *testing.T) {
	s := profileFileStore(t, map[string]string{"projects.md": "the Owner's version\n"})
	copyPath := filepath.Join(s.Root(), "profile", ".previous", "projects.md")
	rev := profileFileRevision(t, s, "projects.md")
	if _, err := s.WriteProfileFile("projects.md", "first edit\n", rev); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(copyPath); string(b) != "the Owner's version\n" {
		t.Fatalf("the copy = %q, want the Owner's version", b)
	}
	// A second edit by the same program keeps the Owner's version rather than its own draft.
	if _, err := s.WriteProfileFile("projects.md", "second edit\n", profileFileRevision(t, s, "projects.md")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(copyPath); string(b) != "the Owner's version\n" {
		t.Fatalf("the copy = %q after a second edit", b)
	}
	if info, err := os.Stat(copyPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the copy is %v, %v; want private", info, err)
	}
	// The copy is not a Profile file: the screen's reader never lists it.
	files, err := s.ProfileFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.Contains(f.Path, ".previous") {
			t.Errorf("the copy is listed as a Profile file: %v", f)
		}
	}
}

func TestPutProfileFileBackRestoresTheExactBytes(t *testing.T) {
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
	s := profileFileStore(t, nil)
	edit, err := s.WriteProfileFile("projects.md", "made\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutProfileFileBack("projects.md", edit); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(s.Root(), "profile", "projects.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file the write made is still there: %v", err)
	}
}

func TestPutProfileFileBackRefusesAFileThatChangedSince(t *testing.T) {
	s := profileFileStore(t, map[string]string{"projects.md": "one\n"})
	edit, err := s.WriteProfileFile("projects.md", "two\n", profileFileRevision(t, s, "projects.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Root(), "profile", "projects.md"), []byte("three, by hand\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if err := os.WriteFile(filepath.Join(s.Root(), "profile", "projects.md"), []byte("later\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.PutProfileFileBack("projects.md", edit); !errors.Is(err, store.ErrProfileFileChanged) {
		t.Errorf("a made file that changed: err = %v", err)
	}
	if profileFileOnDisk(t, s, "projects.md") != "later\n" {
		t.Error("Undo removed a file that changed since")
	}
}

func TestWriteProfileFileLeavesTheOtherProfileFilesAlone(t *testing.T) {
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
