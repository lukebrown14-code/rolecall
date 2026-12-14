package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// profileWriteStore is a fixture Workspace whose Profile holds text.
func profileWriteStore(t *testing.T, text string) *store.Store {
	t.Helper()
	s := fixtureProfileStore(t)
	writeMasterProfile(t, s, text)
	return s
}

func profileText(t *testing.T, s *store.Store) string {
	t.Helper()
	return readMasterProfile(t, s)
}

func TestSetProfileSectionKeepsEveryOtherByte(t *testing.T) {
	s := profileWriteStore(t, "# Me\n\nIntro line.\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Old |\n\n## Experience\n\n- one\n- two\n\n## Summary\n\nOld summary.\n")
	rev := profileRevisionOf(t, s)
	if _, _, err := s.SetProfileSection(2, "New summary.\n\nA second line.", rev); err != nil {
		t.Fatal(err)
	}
	want := "# Me\n\nIntro line.\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Old |\n\n## Experience\n\n- one\n- two\n\n## Summary\n\nNew summary.\n\nA second line.\n"
	if got := profileText(t, s); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestSetProfileSectionTargetsTheRightDuplicateHeading(t *testing.T) {
	s := profileWriteStore(t, "# Me\n\n## Summary\n\nFirst.\n\n## Other\n\nmiddle\n\n## Summary\n\nSecond.\n")
	rev := profileRevisionOf(t, s)
	if _, _, err := s.SetProfileSection(2, "Second edited.", rev); err != nil {
		t.Fatal(err)
	}
	want := "# Me\n\n## Summary\n\nFirst.\n\n## Other\n\nmiddle\n\n## Summary\n\nSecond edited.\n"
	if got := profileText(t, s); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestSetProfileSectionIgnoresHeadingsInFencedCode(t *testing.T) {
	s := profileWriteStore(t, "# Me\n\n## One\n\n```\n## Not a section\n```\n\n## Two\n\nbody\n")
	rev := profileRevisionOf(t, s)
	// Index 1 is Two, because the fenced `## Not a section` is not a heading.
	if _, _, err := s.SetProfileSection(1, "changed", rev); err != nil {
		t.Fatal(err)
	}
	want := "# Me\n\n## One\n\n```\n## Not a section\n```\n\n## Two\n\nchanged\n"
	if got := profileText(t, s); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestSetProfileSectionKeepsCRLF(t *testing.T) {
	s := profileWriteStore(t, "# Me\r\n\r\n## One\r\n\r\nold\r\n\r\n## Two\r\n\r\nbody\r\n")
	rev := profileRevisionOf(t, s)
	if _, _, err := s.SetProfileSection(0, "new\nline", rev); err != nil {
		t.Fatal(err)
	}
	want := "# Me\r\n\r\n## One\r\n\r\nnew\r\nline\r\n\r\n## Two\r\n\r\nbody\r\n"
	if got := profileText(t, s); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestSetProfileSectionRefusesAChangedFile(t *testing.T) {
	s := profileWriteStore(t, "# Me\n\n## One\n\nold\n")
	rev := profileRevisionOf(t, s)
	writeMasterProfile(t, s, "# Me\n\n## One\n\nchanged by hand\n")
	_, _, err := s.SetProfileSection(0, "mine", rev)
	if !errors.Is(err, store.ErrProfileChanged) {
		t.Fatalf("err = %v, want ErrProfileChanged", err)
	}
	if got := profileText(t, s); got != "# Me\n\n## One\n\nchanged by hand\n" {
		t.Fatalf("the file changed: %q", got)
	}
}

func TestSetProfileContactKeepsEveryOtherByte(t *testing.T) {
	s := profileWriteStore(t, "# Me\n\nIntro.\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Old |\n| GitHub | github.com/old |\n| Website | old.test |\n\n## Experience\n\n- Job\n")
	rev := profileRevisionOf(t, s)
	if _, _, err := s.SetProfileContact(map[string]string{"Name": "New", "Email": "sam@example.test", "Phone": " "}, rev); err != nil {
		t.Fatal(err)
	}
	want := "# Me\n\nIntro.\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | New |\n| Email | sam@example.test |\n| GitHub | github.com/old |\n| Website | old.test |\n\n## Experience\n\n- Job\n"
	if got := profileText(t, s); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestSetProfileContactAddsTheSectionAfterTheTitle(t *testing.T) {
	s := profileWriteStore(t, "# Me\n\n## Experience\n\n- Job\n")
	rev := profileRevisionOf(t, s)
	if _, _, err := s.SetProfileContact(map[string]string{"Name": "A", "Email": "jobs@example.test"}, rev); err != nil {
		t.Fatal(err)
	}
	want := "# Me\n\n## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | A |\n| Email | jobs@example.test |\n\n## Experience\n\n- Job\n"
	if got := profileText(t, s); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
}

func TestPutMasterProfileBackUndoesTheWrite(t *testing.T) {
	original := "# Me\n\n## One\n\nold\n"
	s := profileWriteStore(t, original)
	rev := profileRevisionOf(t, s)
	before, wrote, err := s.SetProfileSection(0, "new", rev)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutMasterProfileBack(before, wrote); err != nil {
		t.Fatal(err)
	}
	if got := profileText(t, s); got != original {
		t.Fatalf("undo gave %q, want %q", got, original)
	}
	// A second undo, over a file that moved on, is refused.
	if err := s.PutMasterProfileBack(before, wrote); !errors.Is(err, store.ErrProfileChanged) {
		t.Fatalf("second undo err = %v, want ErrProfileChanged", err)
	}
}

func TestProfileWriteRefusesASymlinkedFile(t *testing.T) {
	s := fixtureProfileStore(t)
	outside := filepath.Join(t.TempDir(), "master-profile.md")
	if err := os.WriteFile(outside, []byte("# Me\n\n## One\n\nold\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(s.Root(), "profile", "master-profile.md")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, target); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadMasterProfile(); err == nil {
		t.Fatal("a symlinked Profile was read")
	}
	if _, _, err := s.SetProfileSection(0, "mine", ""); !errors.Is(err, store.ErrLinked) {
		t.Fatalf("err = %v, want ErrLinked", err)
	}
	b, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "# Me\n\n## One\n\nold\n" {
		t.Fatalf("the linked file changed: %q", b)
	}
}

func TestProfileWriteRefusesASymlinkedFolder(t *testing.T) {
	s := fixtureProfileStore(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "master-profile.md"), []byte("# Me\n\n## One\n\nold\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Root(), "profile")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadMasterProfile(); err == nil {
		t.Fatal("a symlinked profile/ was read")
	}
	if _, _, err := s.SetProfileContact(map[string]string{"Name": "A"}, ""); err == nil {
		t.Fatal("a symlinked profile/ was written")
	}
}

func TestProfileSectionsOfIgnoresFencedHeadings(t *testing.T) {
	text := "# Me\n\n## One\n\n```md\n## Not a section\n```\n\n## Two\n\n- a\n- b\n"
	sections := store.ProfileSectionsOf(text)
	if len(sections) != 2 || sections[0].Heading != "One" || sections[1].Heading != "Two" {
		t.Fatalf("sections = %+v", sections)
	}
	if sections[1].Count != 2 || sections[1].Kind != "bullets" {
		t.Fatalf("Two = %+v, want 2 bullets", sections[1])
	}
	if !strings.Contains(sections[0].Body, "## Not a section") {
		t.Fatalf("the fenced heading is not part of One: %q", sections[0].Body)
	}
}

func writeProfileFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCVPDFServesOnlyABuiltRegularFile(t *testing.T) {
	root := t.TempDir()
	writeProfileFile(t, filepath.Join(root, "cv", "general.md"), "# Sam\n")
	writeProfileFile(t, filepath.Join(root, "cv", "out", "general", "Sam Resume.pdf"), "%PDF")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cvs, err := s.CVs()
	if err != nil || len(cvs) != 1 {
		t.Fatalf("CVs = %+v, %v", cvs, err)
	}
	f, name, _, err := s.OpenCVPDF(cvs[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if name != "Sam Resume.pdf" {
		t.Fatalf("name = %q", name)
	}

	// A CV whose out/ folder is a link is not served.
	elsewhere := t.TempDir()
	writeProfileFile(t, filepath.Join(elsewhere, "Linked.pdf"), "%PDF")
	if err := os.RemoveAll(filepath.Join(root, "cv", "out", "general")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(root, "cv", "out", "general")); err != nil {
		t.Fatal(err)
	}
	cv := cvs[0]
	cv.PDF = "Linked.pdf"
	if _, _, _, err := s.OpenCVPDF(cv); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a linked CV out/ err = %v, want os.ErrNotExist", err)
	}
}

// profileRevisionOf is the revision the store's own read gives, as a form would carry it.
func profileRevisionOf(t *testing.T, s *store.Store) string {
	t.Helper()
	p, err := s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	return p.Revision()
}

func TestStartMasterProfileWritesTheSkeletonOnceAndNeverOverwrites(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartMasterProfile(map[string]string{"Name": " Sam ", "Email": "sam@example.test"}); err != nil {
		t.Fatal(err)
	}
	got := profileText(t, s)
	if want := store.ProfileSkeleton(map[string]string{"Name": "Sam", "Email": "sam@example.test"}); got != want {
		t.Fatalf("master-profile.md =\n%q\nwant\n%q", got, want)
	}
	if err := s.StartMasterProfile(map[string]string{"Name": "Other"}); !errors.Is(err, store.ErrProfileChanged) {
		t.Fatalf("a second start = %v, want ErrProfileChanged", err)
	}
	if profileText(t, s) != got {
		t.Error("a second start overwrote the file")
	}
}
