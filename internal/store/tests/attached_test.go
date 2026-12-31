package store_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func slotOf(t *testing.T, folder, document string) store.Slot {
	t.Helper()
	slot, err := store.ApplicationSlot(folder, document)
	if err != nil {
		t.Fatal(err)
	}
	return slot
}

func upload(t *testing.T, name, text string) store.Upload {
	t.Helper()
	u, err := store.ReadUpload(name, strings.NewReader(text))
	if err != nil {
		t.Fatalf("ReadUpload(%q): %v", name, err)
	}
	return u
}

// attached is the file in slot, nil for none.
func attached(t *testing.T, s *store.Store, slot store.Slot) *store.Attached {
	t.Helper()
	a, err := s.Attached(slot)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// attach puts a file in slot in place of whatever is there.
func attach(t *testing.T, s *store.Store, slot store.Slot, name, text string) *store.Attached {
	t.Helper()
	_, now, err := s.Attach(slot, upload(t, name, text), attached(t, s, slot).Version())
	if err != nil {
		t.Fatalf("Attach %q: %v", name, err)
	}
	return now
}

// holds fails unless slot reads as the one file name with text.
func holds(t *testing.T, s *store.Store, slot store.Slot, name, text string) {
	t.Helper()
	f, a, err := s.OpenAttached(slot)
	if err != nil {
		t.Fatalf("OpenAttached: %v", err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != text || a.Name != name || a.Size != int64(len(text)) {
		t.Fatalf("slot holds %q (%d bytes) %q, %v; want %q %q", a.Name, a.Size, b, err, name, text)
	}
}

// names lists dir, hidden files included.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	got := []string{}
	for _, e := range entries {
		got = append(got, e.Name())
	}
	return got
}

func TestAttachReplaceAndRemove(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"sent/attached/resume/First.pdf": "sent"})
	s := openWorkspace(t, root)
	original := filepath.Join(t.TempDir(), "First.pdf")
	if err := os.WriteFile(original, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		slot store.Slot
		dir  string
	}{
		{slotOf(t, folder, store.AttachedResume), filepath.Join(folder, "attached", "resume")},
		{slotOf(t, folder, store.AttachedCoverLetter), filepath.Join(folder, "attached", "cover-letter")},
		{store.CVSlot(), filepath.Join(root, "cv", "attached")},
	} {
		if a := attached(t, s, tc.slot); a != nil || a.Version() != "" {
			t.Fatalf("%s: holds %v before anything is attached", tc.dir, a)
		}
		if _, _, err := s.OpenAttached(tc.slot); !os.IsNotExist(err) {
			t.Fatalf("%s: OpenAttached = %v, want not exist", tc.dir, err)
		}
		if _, err := s.RemoveAttached(tc.slot, ""); !os.IsNotExist(err) {
			t.Fatalf("%s: RemoveAttached = %v, want not exist", tc.dir, err)
		}
		f, err := os.Open(original)
		if err != nil {
			t.Fatal(err)
		}
		u, err := store.ReadUpload("First.pdf", f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		before, first, err := s.Attach(tc.slot, u, "")
		if err != nil || before != nil {
			t.Fatalf("%s: Attach = %v, %v", tc.dir, before, err)
		}
		holds(t, s, tc.slot, "First.pdf", "one")
		if a := attached(t, s, tc.slot); a.Version() != first.Version() {
			t.Errorf("%s: Attach gave version %s, a look gives %s", tc.dir, first.Version(), a.Version())
		}
		testenv.PrivateFiles(t, func(t *testing.T) {
			for path, mode := range map[string]os.FileMode{filepath.Join(tc.dir, "First.pdf"): 0o600, tc.dir: 0o700, filepath.Dir(tc.dir): 0o700} {
				if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
					t.Errorf("%s: mode %v, %v; want %v", path, info.Mode().Perm(), err, mode)
				}
			}
		})
		second := attach(t, s, tc.slot, "Second.docx", "two!")
		// The general CV has no history, so its copies are in .previous/.
		visible := func() []string {
			return slices.DeleteFunc(names(t, tc.dir), func(name string) bool { return name == ".previous" })
		}
		if got := visible(); !slices.Equal(got, []string{"Second.docx"}) {
			t.Errorf("%s after a replacement: %v", tc.dir, got)
		}
		holds(t, s, tc.slot, "Second.docx", "two!")
		removed, err := s.RemoveAttached(tc.slot, second.Version())
		if err != nil || len(visible()) != 0 || attached(t, s, tc.slot) != nil {
			t.Fatalf("%s after a removal: %v, %v", tc.dir, names(t, tc.dir), err)
		}
		// What was removed goes back as it was, the same version included.
		if _, again, err := s.Attach(tc.slot, *removed, ""); err != nil || again.Version() != second.Version() {
			t.Errorf("%s: put back as %v, %v", tc.dir, again, err)
		}
		holds(t, s, tc.slot, "Second.docx", "two!")
	}
	if b, err := os.ReadFile(original); err != nil || string(b) != "one" {
		t.Errorf("the Owner's original = %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "sent", "attached", "resume", "First.pdf")); err != nil || string(b) != "sent" {
		t.Errorf("sent/ = %q, %v", b, err)
	}
}

// A name is kept exactly or refused, and a refused file leaves nothing behind.
func TestAttachedFileNames(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{})
	s := openWorkspace(t, root)
	slot := slotOf(t, folder, store.AttachedResume)
	for _, name := range []string{
		"Resume.pdf", "RESUME.PDF", "Alex Quinn - Resume (final) v2.1.docx", "Résumé 履歴書 🎉.odt", "a.markdown", "b.rtf", "c.txt", "d.doc",
		"Screenshot 3.04\u202fPM.pdf", "ن\u200cم.pdf", "-rf.pdf", "$(x) 'y' & z;.md", "console.pdf", "a..b.pdf",
		strings.Repeat("a", 251) + ".pdf",
	} {
		attach(t, s, slot, name, "x")
		if got := names(t, filepath.Join(folder, "attached", "resume")); len(got) != 1 || !strings.EqualFold(got[0], name) {
			t.Errorf("%q is kept as %q", name, got)
		}
	}
	if _, err := s.RemoveAttached(slot, attached(t, s, slot).Version()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"", ".", "..", "/", "../x.pdf", "a/b.pdf", `a\b.pdf`, `..\x.pdf`, "/etc/x.pdf", "C:x.pdf", "x.pdf\x00.exe", "a\x00.pdf", "a\n.pdf", "a\x1b[2J.pdf",
		"\u0085.pdf", ".pdf", ".hidden.pdf", ".meta-1.pdf", " x.pdf", "x.pdf ", "\u00a0x.pdf", "bad\xff.pdf", "a\u202efdp.pdf", "a\u200b.pdf", "a\u2028.pdf", "\ufeffa.pdf",
		"con.pdf", "NUL.txt", "Com1.pdf", "lpt9.a.pdf", "aux .pdf", `"x".pdf`, "what?.pdf", "a*.pdf", "<a>.pdf", "a|b.pdf",
		strings.Repeat("a", 252) + ".pdf", strings.Repeat("履", 90) + ".pdf",
	} {
		if _, err := store.ReadUpload(name, strings.NewReader("x")); !errors.Is(err, store.ErrAttachedName) {
			t.Errorf("ReadUpload(%q) = %v, want ErrAttachedName", name, err)
		}
	}
	for _, name := range []string{"Resume", "Resume.pages", "Resume.pdf.exe", "Resume.pdf.", "Resume.html", "meta.yml", "Resume.png"} {
		if _, err := store.ReadUpload(name, strings.NewReader("x")); !errors.Is(err, store.ErrAttachedType) {
			t.Errorf("ReadUpload(%q) = %v, want ErrAttachedType", name, err)
		}
	}
	if _, _, err := s.Attach(slot, store.Upload{}, ""); err == nil {
		t.Error("an Upload ReadUpload did not make was attached")
	}
	if got := names(t, filepath.Join(folder, "attached", "resume")); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}
}

// countingReader never ends, and says how much of it was read.
type countingReader struct{ n int }

func (r *countingReader) Read(p []byte) (int, error) { r.n += len(p); return len(p), nil }

func TestAttachedFileSizes(t *testing.T) {
	t.Parallel()
	if _, err := store.ReadUpload("a.pdf", strings.NewReader("")); !errors.Is(err, store.ErrAttachedEmpty) {
		t.Errorf("empty: %v", err)
	}
	u, err := store.ReadUpload("a.pdf", bytes.NewReader(make([]byte, store.MaxAttachedSize)))
	if err != nil || u.Size() != store.MaxAttachedSize {
		t.Errorf("exactly the limit: %d, %v", u.Size(), err)
	}
	endless := &countingReader{}
	if _, err := store.ReadUpload("a.pdf", endless); !errors.Is(err, store.ErrAttachedTooLarge) {
		t.Errorf("endless: %v", err)
	}
	if endless.n > store.MaxAttachedSize+1 {
		t.Errorf("read %d bytes of an endless upload", endless.n)
	}
	broken := errors.New("the browser went away")
	if _, err := store.ReadUpload("a.pdf", io.MultiReader(strings.NewReader("half"), iotest.ErrReader(broken))); !errors.Is(err, broken) {
		t.Errorf("broken off: %v", err)
	}
}

// Only what the caller last read is replaced or removed.
func TestAttachRefusesAFileThatChanged(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{})
	s := openWorkspace(t, root)
	slot := slotOf(t, folder, store.AttachedResume)
	first := attach(t, s, slot, "Same.pdf", "aaa")
	second := attach(t, s, slot, "Same.pdf", "bbb") // the same name and size, at once
	if first.Version() == second.Version() {
		t.Fatal("two files have one version")
	}
	for _, was := range []string{"", first.Version(), "x"} {
		if _, _, err := s.Attach(slot, upload(t, "New.pdf", "ccc"), was); !errors.Is(err, store.ErrAttachedChanged) {
			t.Errorf("Attach over %q = %v, want ErrAttachedChanged", was, err)
		}
		if _, err := s.RemoveAttached(slot, was); !errors.Is(err, store.ErrAttachedChanged) {
			t.Errorf("RemoveAttached of %q = %v, want ErrAttachedChanged", was, err)
		}
	}
	holds(t, s, slot, "Same.pdf", "bbb")
}

// attachFS fails one step of a write.
type attachFS struct {
	sentFS
	step       string
	beforeMove func() // run as the new file is about to be published
}

var errInjected = errors.New("injected disk full")

type brokenFile struct {
	*os.File
	step string
}

func (f brokenFile) Write(b []byte) (int, error) {
	if f.step == "write" {
		n, _ := f.File.Write(b[:len(b)/2])
		return n, errInjected
	}
	return f.File.Write(b)
}
func (f brokenFile) Sync() error {
	if f.step == "sync" {
		return errInjected
	}
	return f.File.Sync()
}

func (f attachFS) CreateTemp(d, p string) (store.AtomicFile, error) {
	if f.step == "create" {
		return nil, errInjected
	}
	file, err := os.CreateTemp(d, p)
	if f.beforeMove != nil {
		f.beforeMove()
	}
	return brokenFile{file, f.step}, err
}
func (f attachFS) Rename(a, b string) error {
	if strings.Contains(b, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(a, b)
	}
	return f.place(a, b, os.Rename)
}

func (f attachFS) RenameNew(a, b string) error { return f.place(a, b, store.OSFiles{}.RenameNew) }

func (f attachFS) Swap(a, b string) error { return f.place(a, b, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (f attachFS) place(a, b string, rename func(string, string) error) error {
	if f.step == "rename" {
		return errInjected
	}
	return rename(a, b)
}
func (f attachFS) Remove(p string) error {
	if f.step == "remove" && filepath.Base(p) == "Old.pdf" {
		return errInjected
	}
	return os.Remove(p)
}

// Whatever step fails, the file that was there stays, alone.
func TestAttachThatFailsKeepsTheOldFile(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"create", "write", "sync", "rename", "remove"} {
		root, folder := sentWorkspace(t, map[string]string{"attached/resume/Old.pdf": "old"})
		s, err := openFS(t, root, attachFS{step: step})
		if err != nil {
			t.Fatal(err)
		}
		slot := slotOf(t, folder, store.AttachedResume)
		if _, _, err := s.Attach(slot, upload(t, "New.pdf", "new"), attached(t, s, slot).Version()); !errors.Is(err, errInjected) {
			t.Errorf("%s: err = %v", step, err)
		}
		holds(t, s, slot, "Old.pdf", "old")
		if got := names(t, filepath.Join(folder, "attached", "resume")); !slices.Equal(got, []string{"Old.pdf"}) {
			t.Errorf("%s left %v", step, got)
		}
	}
}

// Another process attaching while the copy is made is not overwritten.
func TestAttachKeepsAFileThatAppearedMeanwhile(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{})
	theirs := filepath.Join(folder, "attached", "resume", "Theirs.pdf")
	s, err := openFS(t, root, attachFS{beforeMove: func() { _ = os.WriteFile(theirs, []byte("theirs"), 0o600) }})
	if err != nil {
		t.Fatal(err)
	}
	slot := slotOf(t, folder, store.AttachedResume)
	if _, _, err := s.Attach(slot, upload(t, "Ours.pdf", "ours"), ""); !errors.Is(err, store.ErrAttachedChanged) {
		t.Errorf("err = %v, want ErrAttachedChanged", err)
	}
	holds(t, s, slot, "Theirs.pdf", "theirs")
	if got := names(t, filepath.Dir(theirs)); !slices.Equal(got, []string{"Theirs.pdf"}) {
		t.Errorf("left %v", got)
	}
}

// What a crash can leave reads as one whole file, and the next change tidies up. Files
// Rolecall would not have put there are neither read nor deleted.
func TestAttachedReadsPastWhatACrashLeft(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{
		"attached/resume/.meta-123":      "half a fi",
		"attached/resume/.DS_Store":      "x",
		"attached/resume/Empty.pdf":      "",
		"attached/resume/tool.exe":       "x",
		"attached/resume/Old.pdf":        "old",
		"attached/resume/New.pdf":        "new",
		"attached/resume/sub.pdf/in.pdf": "x",
	})
	dir := filepath.Join(folder, "attached", "resume")
	for name, age := range map[string]time.Duration{"Old.pdf": 2 * time.Hour, "New.pdf": time.Hour} {
		at := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	s := openWorkspace(t, root)
	slot := slotOf(t, folder, store.AttachedResume)
	holds(t, s, slot, "New.pdf", "new")
	if err := s.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(folder, "sent", "attached", "resume")); !slices.Equal(got, []string{"New.pdf"}) {
		t.Errorf("sent/ has %v", got)
	}
	attach(t, s, slot, "Last.pdf", "last")
	if got, want := names(t, dir), []string{".DS_Store", ".meta-123", "Empty.pdf", "Last.pdf", "sub.pdf", "tool.exe"}; !slices.Equal(got, want) {
		t.Errorf("left %v, want %v", got, want)
	}
}

// A clock that went back does not make the old file count.
func TestAttachAfterTheClockWentBack(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"attached/resume/Old.pdf": "old"})
	later := time.Now().Add(48 * time.Hour)
	if err := os.Chtimes(filepath.Join(folder, "attached", "resume", "Old.pdf"), later, later); err != nil {
		t.Fatal(err)
	}
	s := openWorkspace(t, root)
	slot := slotOf(t, folder, store.AttachedResume)
	if now := attach(t, s, slot, "New.pdf", "new"); !now.At.After(later) {
		t.Errorf("the new file is dated %v, not after the old one's %v", now.At, later)
	}
	holds(t, s, slot, "New.pdf", "new")
}

// A new name that differs only in capitals replaces the file, where the disk ignores case
// as where it does not.
func TestAttachANameThatDiffersOnlyInCase(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{})
	s := openWorkspace(t, root)
	slot := slotOf(t, folder, store.AttachedResume)
	attach(t, s, slot, "Resume.pdf", "old")
	now := attach(t, s, slot, "RESUME.pdf", "newer")
	if !strings.EqualFold(now.Name, "RESUME.pdf") {
		t.Errorf("name = %q", now.Name)
	}
	holds(t, s, slot, now.Name, "newer")
	if got := names(t, filepath.Join(folder, "attached", "resume")); len(got) != 1 {
		t.Errorf("left %v", got)
	}
}

// Nothing is read or written through a link, at any level.
func TestAttachedFollowsNoLink(t *testing.T) {
	t.Parallel()
	for _, level := range []string{"jobs", "jobs/SWE", "jobs/SWE/role", "jobs/SWE/role/attached", "jobs/SWE/role/attached/resume", "cv", "cv/attached"} {
		for _, where := range []string{"outside", "inside"} {
			root, folder := sentWorkspace(t, map[string]string{"attached/resume/Here.pdf": "here"})
			if err := os.MkdirAll(filepath.Join(root, "cv", "attached"), 0o700); err != nil {
				t.Fatal(err)
			}
			// Import first: the link is made in a Workspace that already holds its records.
			s := openWorkspace(t, root)
			target := filepath.Join(t.TempDir(), "target")
			if where == "inside" {
				target = filepath.Join(root, "target")
			}
			link := filepath.Join(root, filepath.FromSlash(level))
			if err := os.Rename(link, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			slot := store.CVSlot()
			if strings.HasPrefix(level, "jobs") {
				slot = slotOf(t, folder, store.AttachedResume)
			}
			list := func() (all []string) {
				_ = filepath.WalkDir(target, func(p string, _ os.DirEntry, _ error) error { all = append(all, p); return nil })
				return all
			}
			before := list()
			if a, err := s.Attached(slot); err == nil || a != nil {
				t.Errorf("%s linked %s: Attached = %v, %v", level, where, a, err)
			}
			if _, _, err := s.OpenAttached(slot); err == nil {
				t.Errorf("%s linked %s: opened", level, where)
			}
			if _, _, err := s.Attach(slot, upload(t, "New.pdf", "new"), ""); err == nil {
				t.Errorf("%s linked %s: attached", level, where)
			}
			if after := list(); !slices.Equal(before, after) {
				t.Errorf("%s linked %s: %v became %v", level, where, before, after)
			}
		}
	}
}

// A link in place of the file is not an attached file: it is not read or frozen, and
// attaching under its name is refused, as Rolecall has no copy of it.
func TestAttachedLinkIsNoFile(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"attached/cover-letter/Letter.txt": "letter"})
	secret := filepath.Join(t.TempDir(), "secret.pdf")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openWorkspace(t, root)
	dir := filepath.Join(folder, "attached", "resume")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "Resume.pdf")); err != nil {
		t.Fatal(err)
	}
	slot := slotOf(t, folder, store.AttachedResume)
	if a := attached(t, s, slot); a != nil {
		t.Errorf("the link reads as %v", a)
	}
	if a, err := s.ScanFolder(folder); err != nil || a.Malformed != nil || a.AttachedResume != nil || a.AttachedCoverLetter == nil {
		t.Errorf("scan = %+v %v", a, err)
	}
	if err := s.RecordSent(folder); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Join(folder, "sent", "attached")); !slices.Equal(got, []string{"cover-letter"}) {
		t.Errorf("sent/attached has %v", got)
	}
	if _, _, err := s.Attach(slot, upload(t, "Resume.pdf", "mine"), ""); !errors.Is(err, store.ErrAttachedName) {
		t.Errorf("attaching under the link's name = %v, want ErrAttachedName", err)
	}
	if info, err := os.Lstat(filepath.Join(dir, "Resume.pdf")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v", err)
	}
	attach(t, s, slot, "Mine.pdf", "mine")
	holds(t, s, slot, "Mine.pdf", "mine")
	if b, _ := os.ReadFile(secret); string(b) != "secret" {
		t.Errorf("written through the link: %q", b)
	}
}

func TestAttachNeedsARealApplication(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{})
	s := openWorkspace(t, root)
	for _, document := range []string{"", "cv", "Resume", "..", "../../x", "sent"} {
		if _, err := store.ApplicationSlot(folder, document); !errors.Is(err, store.ErrNoSlot) {
			t.Errorf("ApplicationSlot(%q) = %v, want ErrNoSlot", document, err)
		}
	}
	if _, _, err := s.Attach(store.Slot{}, upload(t, "a.pdf", "x"), ""); !errors.Is(err, store.ErrNoSlot) {
		t.Errorf("the zero Slot: %v", err)
	}
	_, other := sentWorkspace(t, map[string]string{})
	empty := filepath.Join(root, "jobs", "SWE", "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{other, empty, filepath.Join(root, "jobs", "SWE", "gone"), filepath.Join(folder, "..", "..", "..", "..")} {
		if _, _, err := s.Attach(slotOf(t, dir, store.AttachedResume), upload(t, "a.pdf", "x"), ""); err == nil {
			t.Errorf("attached to %s", dir)
		}
		if _, err := os.Lstat(filepath.Join(dir, "attached")); err == nil {
			t.Errorf("made attached/ in %s", dir)
		}
	}
	if err := setColumn(t, s, folder, "fit", "nonsense"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Attach(slotOf(t, folder, store.AttachedResume), upload(t, "a.pdf", "x"), ""); err == nil {
		t.Error("attached to a malformed Application")
	}
}

// A Workspace reached through a link, as every macOS temporary folder is, works.
func TestAttachInALinkedWorkspace(t *testing.T) {
	t.Parallel()
	root, _ := sentWorkspace(t, map[string]string{})
	link := filepath.Join(t.TempDir(), "ws")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	s := openWorkspace(t, link)
	slot := slotOf(t, filepath.Join(link, "jobs", "SWE", "role"), store.AttachedResume)
	attach(t, s, slot, "a.pdf", "x")
	holds(t, s, slot, "a.pdf", "x")
}

// Two requests made from one read: one is carried out, the other is told.
func TestTwoAttachesFromOneReadAttachOnce(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"attached/resume/Old.pdf": "old"})
	s := openWorkspace(t, root)
	slot := slotOf(t, folder, store.AttachedResume)
	was := attached(t, s, slot).Version()
	const requests = 8
	errs := make([]error, requests)
	var wg sync.WaitGroup
	for i := range requests {
		u := upload(t, fmt.Sprintf("New %d.pdf", i%3), strings.Repeat(fmt.Sprint(i), 5000))
		wg.Go(func() { _, _, errs[i] = s.Attach(slot, u, was) })
	}
	wg.Wait()
	won := -1
	for i, err := range errs {
		switch {
		case err == nil && won < 0:
			won = i
		case !errors.Is(err, store.ErrAttachedChanged):
			t.Errorf("request %d: %v", i, err)
		}
	}
	if won < 0 {
		t.Fatal("no request was carried out")
	}
	name := fmt.Sprintf("New %d.pdf", won%3)
	holds(t, s, slot, name, strings.Repeat(fmt.Sprint(won), 5000))
	if got := names(t, filepath.Join(folder, "attached", "resume")); !slices.Equal(got, []string{name}) {
		t.Errorf("left %v", got)
	}
}

// Two processes replacing one file over and over: a scan always finds a file, each file read
// is whole, and one is left.
func TestAttachFromTwoProcesses(t *testing.T) {
	// Not parallel: two writers take turns by the lock many times over.
	root, folder := sentWorkspace(t, map[string]string{"attached/resume/Start.pdf": "start"})
	slot := slotOf(t, folder, store.AttachedResume)
	done := make(chan struct{})
	var writers, reader sync.WaitGroup
	for p := range 2 {
		s, err := store.OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		writers.Go(func() {
			for i := range 20 {
				u, err := store.ReadUpload(fmt.Sprintf("File %d.pdf", i%2), strings.NewReader(strings.Repeat(fmt.Sprint(p), 3000)))
				if err != nil {
					t.Error(err)
					return
				}
				a, err := s.Attached(slot)
				if err == nil {
					_, _, err = s.Attach(slot, u, a.Version())
				}
				if err != nil && !errors.Is(err, store.ErrAttachedChanged) {
					t.Error(err)
				}
			}
		})
	}
	reader.Go(func() {
		s := openWorkspace(t, root)
		for {
			select {
			case <-done:
				return
			default:
			}
			if a, err := s.ScanFolder(folder); err != nil || a.Malformed != nil || a.AttachedResume == nil {
				t.Errorf("a scan found %v, %v", a, err)
				return
			}
		}
	})
	writers.Wait()
	close(done)
	reader.Wait()
	s := openWorkspace(t, root)
	f, _, err := s.OpenAttached(slot)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close() // before it is replaced: Windows removes no open file
	if text := string(b); text != strings.Repeat("0", 3000) && text != strings.Repeat("1", 3000) {
		t.Errorf("a file of %d bytes mixes two", len(b))
	}
	attach(t, s, slot, "End.pdf", "end")
	if got := names(t, filepath.Join(folder, "attached", "resume")); !slices.Equal(got, []string{"End.pdf"}) {
		t.Errorf("left %v", got)
	}
}

// sent/ freezes the attached files, and the manifest lists them.
func TestMoveToAppliedFreezesAttachedFiles(t *testing.T) {
	t.Parallel()
	files := copyMap(readyFiles)
	files["attached/resume/Résumé \U0001f389.docx"] = "attached resume"
	files["attached/cover-letter/Letter.txt"] = "attached letter"
	root, folder := sentWorkspace(t, files)
	if err := os.Chmod(filepath.Join(folder, "attached", "cover-letter", "Letter.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := openWorkspace(t, root)
	if _, err := s.Move(folder, store.StatusApplied, appliedAt); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"resume.md": "resume", "cover-letter.md": "letter", "jd.md": "jd", "out/": "",
		"out/Owner Resume Role.pdf": "%PDF resume", "out/Owner Role Cover Letter.pdf": "%PDF letter",
		"attached/": "", "attached/resume/": "", "attached/cover-letter/": "",
		"attached/resume/Résumé \U0001f389.docx": "attached resume", "attached/cover-letter/Letter.txt": "attached letter"}
	if got := sentTree(t, folder); !equalTree(got, want) {
		t.Errorf("sent/ = %v, want %v", got, want)
	}
	lines := "  - {path: \"attached/resume/Résumé \U0001f389.docx\", bytes: 15}\n  - {path: \"attached/cover-letter/Letter.txt\", bytes: 15}\n"
	if got := readManifest(t, folder); !strings.HasSuffix(got, lines) {
		t.Errorf("manifest.yml = %s", got)
	}
	// Replacing the working copy leaves what was sent.
	attach(t, s, slotOf(t, folder, store.AttachedCoverLetter), "Letter.txt", "changed")
	if b, _ := os.ReadFile(filepath.Join(folder, "sent", "attached", "cover-letter", "Letter.txt")); string(b) != "attached letter" {
		t.Errorf("sent/ changed to %q", b)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if warnings, err := doctor.Check(filepath.Join(folder, "sent"), nil); err != nil || len(warnings) > 0 {
			t.Errorf("doctor on sent/: %v, %v", warnings, err)
		}
	})
}

// An attached file that cannot be copied stops the move, as any other does.
func TestMoveStopsWhenAnAttachedFileIsNotCopied(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"resume.md": "resume", "attached/resume/Mine.pdf": "mine"})
	n := 0
	s, err := openFS(t, root, sentFS{failAt: 2, n: &n}) // resume.md, then the attached file
	if err != nil {
		t.Fatal(err)
	}
	before := metaText(t, s, folder)
	if _, err := s.Move(folder, store.StatusApplied, appliedAt); err == nil {
		t.Fatal("injected failure not returned")
	}
	if _, err := os.Lstat(filepath.Join(folder, "sent")); !os.IsNotExist(err) {
		t.Errorf("sent/ exists: %v", err)
	}
	noStaging(t, folder)
	if got := metaText(t, s, folder); got != before {
		t.Errorf("the record changed: %q", got)
	}
}

// An attached file, whatever its name, is nothing to the rest of the store.
func TestAttachedFilesConfuseNoOtherReader(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"jd.md": "jd"})
	s := openWorkspace(t, root)
	before, err := s.ScanFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	cvs := []string{}
	attach(t, s, slotOf(t, folder, store.AttachedResume), "Owner Resume Role Cover Letter.pdf", "x")
	attach(t, s, slotOf(t, folder, store.AttachedCoverLetter), "resume.md", "x")
	attach(t, s, store.CVSlot(), "general.md", "x")
	after, err := s.ScanFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	if after.AttachedResume == nil || after.AttachedCoverLetter == nil {
		t.Fatalf("the scan found %v and %v", after.AttachedResume, after.AttachedCoverLetter)
	}
	after.AttachedResume, after.AttachedCoverLetter = nil, nil
	if !reflect.DeepEqual(after, before) {
		t.Errorf("the scan changed:\n%+v\n%+v", *before, *after)
	}
	list, err := s.CVs()
	for _, cv := range list {
		cvs = append(cvs, cv.Name)
	}
	if err != nil || len(cvs) != 0 {
		t.Errorf("CVs = %v, %v", cvs, err)
	}
	if found, err := s.BrokenFolders(); err != nil || len(found) != 0 {
		t.Errorf("BrokenFolders = %v, %v", found, err)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		if warnings, err := doctor.Check(root, nil); err != nil || len(warnings) != 0 {
			t.Errorf("doctor = %v, %v", warnings, err)
		}
		loose := filepath.Join(folder, "attached", "cover-letter", "resume.md")
		if err := os.Chmod(loose, 0o644); err != nil {
			t.Fatal(err)
		}
		if warnings, _ := doctor.Check(root, nil); len(warnings) != 1 {
			t.Errorf("doctor on a loose file = %v", warnings)
		}
		if n, err := doctor.Fix(root); n != 1 || err != nil {
			t.Errorf("doctor --fix = %d, %v", n, err)
		}
	})
}
