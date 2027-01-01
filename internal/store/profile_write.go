package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The Desktop app's writes to profile/master-profile.md: the Contact table, or one `##`
// section at a time (SCHEMA.md, "Who may change what"). Everything outside the part being
// written stays byte for byte as it was, the file's own line endings included, and a write
// is refused when the file no longer holds the revision the form read (ErrProfileChanged).
// It is the profile/ twin of notes.md's AddNote/PutNotesBack.
//
// The section splitter here is the one the Profile screen and the write share, so the
// directory never lists a heading the write cannot reach: `##` inside fenced code is not a
// heading, a duplicate heading is reached by position, and CRLF is kept as found.

// masterProfileName is the Profile file with its own section writer.
const masterProfileName = "master-profile.md"

// ErrProfileChanged reports a master-profile.md that is not the one the form read.
var ErrProfileChanged = errors.New("profile/master-profile.md changed since it was read")

// ErrProfileSection reports a section index that names no `##` heading of the file.
var ErrProfileSection = errors.New("that Profile section is not in the file")

// ProfileDoc is one Profile file as it is on disk, read without following a link, and the
// revision that names it. A missing file is no document and the revision "".
type ProfileDoc struct {
	data []byte
	has  bool
}

// Exists reports that the file was read.
func (p ProfileDoc) Exists() bool { return p.has }

// Bytes is the file exactly as it is on disk, for the screen to split.
func (p ProfileDoc) Bytes() []byte { return p.data }

// Revision names this text of the file, as notes.md's does. A file that is not there is "".
func (p ProfileDoc) Revision() string {
	if !p.has {
		return ""
	}
	return profileRevision(p.data)
}

// ReadMasterProfile reads profile/master-profile.md, never through a link. A missing file
// is no Profile and no error; a file or folder that is a link is refused.
func (s *Store) ReadMasterProfile() (ProfileDoc, error) { return s.readProfileDoc(masterProfileName) }

// readProfileDoc reads profile/<name>, never through a link. name is a fixed name the
// caller has already chosen, never a path.
func (s *Store) readProfileDoc(name string) (ProfileDoc, error) {
	if s.Imported() {
		return s.storedProfile(name)
	}
	dir, err := realDir(s.root, nil, "profile")
	if errors.Is(err, os.ErrNotExist) {
		return ProfileDoc{}, nil
	}
	if err != nil {
		return ProfileDoc{}, err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return ProfileDoc{}, nil
	}
	if err != nil {
		return ProfileDoc{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ProfileDoc{}, &os.PathError{Op: opRead, Path: path, Err: ErrLinked}
	}
	if !info.Mode().IsRegular() {
		return ProfileDoc{}, &os.PathError{Op: opRead, Path: path, Err: errors.New("not a regular file")}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ProfileDoc{}, err
	}
	return ProfileDoc{data: b, has: true}, nil
}

// profileRevision is the hex SHA-256 of the file, or "" when it is absent.
func profileRevision(b []byte) string {
	return string(revisionOf(b))
}

// readMasterProfileText is the file's text, or os.ErrNotExist when it is missing. A link
// is refused.
func (s *Store) readMasterProfileText() (string, error) {
	p, err := s.ReadMasterProfile()
	if err != nil {
		return "", err
	}
	if !p.has {
		return "", os.ErrNotExist
	}
	return string(p.data), nil
}

// SetProfileSection replaces the body of the index-th `##` section of master-profile.md,
// counting only real headings, and keeps every other byte of the file. was is the Revision
// the form read; a file holding anything else is ErrProfileChanged. before is the whole
// file as it was, and wrote the Revision written, both for PutMasterProfileBack.
//
// A duplicate heading is reached by position, so the wrong one is never edited. The blank
// lines around the section are kept as found; the body's own line endings become the
// file's. The read, the compare and the write are one change under the Workspace lock.
func (s *Store) SetProfileSection(index int, body, was string) (before []byte, wrote string, err error) {
	return s.setProfileSection(masterProfileName, index, body, was)
}

// SetProfileDocumentSection is SetProfileSection for any of ProfileDocuments: an AI
// client's way to change one section of a Profile file and leave the rest byte for byte. A
// file holding another revision than was is ErrProfileChanged for master-profile.md and
// ErrProfileFileChanged for the others.
func (s *Store) SetProfileDocumentSection(name string, index int, body, was string) (wrote string, err error) {
	if err := checkProfileDocument(name); err != nil {
		return "", err
	}
	_, wrote, err = s.setProfileSection(name, index, body, was)
	return wrote, err
}

func (s *Store) setProfileSection(name string, index int, body, was string) (before []byte, wrote string, err error) {
	err = s.exclusively(func(tx *Store) error {
		doc, readErr := tx.readProfileDoc(name)
		if readErr != nil {
			return readErr
		}
		if !doc.Exists() {
			return &os.PathError{Op: opRead, Path: filepath.Join(tx.root, "profile", name), Err: os.ErrNotExist}
		}
		text := string(doc.data)
		if profileRevision(doc.data) != was {
			return profileChanged(name)
		}
		spans := profileSpans(text)
		if index < 0 || index >= len(spans) {
			return ErrProfileSection
		}
		span := spans[index]
		lead, _, tail := blankEdges(text[span.bodyStart:span.bodyEnd])
		out := text[:span.bodyStart] + lead + profileBlock(body, lineEnding(text)) + tail + text[span.bodyEnd:]
		if name == masterProfileName {
			out = carryExperienceKeeps(text, out)
		}
		if writeErr := tx.replaceProfile(name, []byte(out), was); writeErr != nil {
			return writeErr
		}
		before, wrote = doc.data, profileRevision([]byte(out))
		return nil
	})
	return before, wrote, err
}

// StartMasterProfile writes the first profile/master-profile.md: the Contact, then every
// expected section under its heading with its how-to (ProfileSkeleton). A file that
// exists, or appears while it is being written, is ErrProfileChanged and is never
// overwritten. It is one change under the Workspace lock.
func (s *Store) StartMasterProfile(contact map[string]string) error {
	return s.exclusively(func(tx *Store) error {
		return tx.replaceProfile(masterProfileName, []byte(ProfileSkeleton(contact)), "")
	})
}

// PutMasterProfileBack undoes a write to master-profile.md: the file goes back to before,
// unless it no longer holds the Revision the write left (ErrProfileChanged). It is one
// change under the Workspace lock.
func (s *Store) PutMasterProfileBack(before []byte, wrote string) error {
	return s.exclusively(func(tx *Store) error {
		return tx.replaceProfile(masterProfileName, before, wrote)
	})
}

// insertProfileSection puts a new `## ` section after the file's `# ` title, with one
// blank line between it and what follows. Everything already there keeps its bytes.
func insertProfileSection(text, block, eol string) string {
	at := 0
	if strings.HasPrefix(text, "# ") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			at = nl + 1
		}
	}
	head := strings.TrimRight(text[:at], "\r\n")
	rest := strings.Trim(text[at:], "\r\n")
	block = strings.TrimRight(block, "\r\n")
	parts := []string{block}
	if head != "" {
		parts = append([]string{head}, parts...)
	}
	if rest != "" {
		parts = append(parts, rest)
	}
	return strings.Join(parts, eol+eol) + eol
}

// lineEnding is the line ending text uses: CRLF when its first line ends that way, else LF.
func lineEnding(text string) string {
	if i := strings.IndexByte(text, '\n'); i > 0 && text[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// blankEdges splits s into the whole blank lines at its start, its remaining lines, and
// the whole blank lines at its end, so a caller can keep the blank lines a section was
// written with while replacing only its content.
func blankEdges(s string) (lead, core, tail string) {
	lines := slices.Collect(strings.Lines(s))
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[:start], ""), strings.Join(lines[start:end], ""), strings.Join(lines[end:], "")
}

// trimBlankText is s without the blank lines around it and without a trailing line ending.
func trimBlankText(s string) string {
	_, core, _ := blankEdges(s)
	return strings.TrimRight(core, "\r\n")
}

// profileBlock is Markdown text with the file's line endings, its blank edge lines dropped
// and one line ending at the end, as a section's body is written.
func profileBlock(s, eol string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	_, core, _ := blankEdges(s)
	if core == "" {
		return ""
	}
	return strings.ReplaceAll(strings.TrimSuffix(core, "\n"), "\n", eol) + eol
}

// Headings are the file's `##` section headings in order, as the section writers count
// them, for display: the index of one names the section SetProfileDocumentSection writes. A
// file with none has no sections to write one at a time.
func (p ProfileDoc) Headings() []string {
	spans := profileSpans(string(p.data))
	out := make([]string, 0, len(spans))
	for _, span := range spans {
		out = append(out, DisplayText(span.heading))
	}
	return out
}
