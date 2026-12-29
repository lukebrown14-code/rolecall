package store

import (
	"slices"
	"strings"
)

// ProfileSection is one `##` section of the Profile: its heading, the Markdown under
// it, and the count of what it holds. Kind is empty when the section is prose.
type ProfileSection struct {
	Heading, Body string
	Count         int
	Kind          string // entries, rows, bullets or items; "" for no count
	// Hint is the text of an HTML comment in the section, how to fill it in a starter
	// file; the comment is not part of Body.
	Hint string
}

// ProfileFile is one of the other Profile files beside master-profile.md: its whole
// Markdown for the screen to read, and the path e opens.
type ProfileFile struct {
	Name, Path, Body string
}

// Profile is the locked fact set documents are written from: its Contact fields, its
// sections in file order, and the other Profile files that exist.
type Profile struct {
	Exists   bool              // master-profile.md was read
	Contact  map[string]string // field -> cleaned value
	Missing  []string          // required fields with no value, in Name, Email order
	Sections []ProfileSection  // `##` sections in file order
	Files    []ProfileFile     // other Profile files, in profileFileNames order
	CVs      []CV              // the CVs in cv/, general first (CVs)
}

// profileFileNames are the other files the Harness reads, in the order the screen lists
// them. Anything else in profile/ is the Owner's business and is not listed.
var profileFileNames = []string{"projects.md", "writing-preferences.md", "phrasing-bank.md"}

// minCommaListItems is the shortest comma list: one comma joins two items.
const minCommaListItems = 2

// Profile reads profile/master-profile.md: its Contact, its `##` sections, and the
// other Profile files that exist. A missing file or section has no fields, so the
// required ones are reported missing, not an error.
func (s *Store) Profile() (Profile, error) {
	doc, err := s.ReadMasterProfile()
	if err != nil {
		return Profile{}, err
	}
	text := string(doc.Bytes())
	spans := profileSpans(text)
	contact := profileContact(text, spans)
	var sections []ProfileSection
	if doc.Exists() {
		sections = profileSections(text, spans)
	}
	files, err := s.profileFiles(profileFileNames)
	if err != nil {
		return Profile{}, err
	}
	cvs, err := s.CVs()
	if err != nil {
		return Profile{}, err
	}
	return Profile{Exists: doc.Exists(), Contact: contact, Missing: missingContact(contact), Sections: sections, Files: files, CVs: cvs}, nil
}

// spanIndex is the position of a heading among the spans, or -1.
func spanIndex(spans []profileSpan, heading string) int {
	return slices.IndexFunc(spans, func(span profileSpan) bool { return span.heading == heading })
}

// profileSpan is one `## ` heading and the bytes of its section: bodyStart is just after
// the heading line and bodyEnd the next heading line, or the end of the file.
type profileSpan struct {
	heading                   string
	start, bodyStart, bodyEnd int
}

// profileSpans finds every `## ` heading of text, in file order, ignoring a `##` inside
// fenced code. A heading line with no name is not a section. The offsets index the raw
// bytes, so a caller can splice the file and keep every other byte as it is.
func profileSpans(text string) []profileSpan {
	var spans []profileSpan
	fenced, at := false, 0
	for at < len(text) {
		end := len(text)
		if nl := strings.IndexByte(text[at:], '\n'); nl >= 0 {
			end = at + nl + 1
		}
		line := strings.TrimRight(text[at:end], "\r\n")
		switch {
		case strings.HasPrefix(line, "```"), strings.HasPrefix(line, "~~~"):
			fenced = !fenced
		case !fenced && strings.HasPrefix(line, "## "):
			if heading := strings.TrimSpace(line[3:]); heading != "" {
				if n := len(spans); n > 0 {
					spans[n-1].bodyEnd = at
				}
				spans = append(spans, profileSpan{heading: heading, start: at, bodyStart: end})
			}
		}
		at = end
	}
	if n := len(spans); n > 0 {
		spans[n-1].bodyEnd = len(text)
	}
	return spans
}

// ProfilePart is one part of a Profile file as it is written, HTML comments included. The
// text before the first `## ` heading is the part with no Heading.
type ProfilePart struct{ Heading, Text string }

// ProfileParts divides text at the headings an editor can change (ProfileSectionsOf).
func ProfileParts(text string) []ProfilePart {
	spans := profileSpans(text)
	end := len(text)
	if len(spans) > 0 {
		end = spans[0].start
	}
	parts := []ProfilePart{{Text: trimBlankText(text[:end])}}
	for _, span := range spans {
		parts = append(parts, ProfilePart{span.heading, trimBlankText(text[span.bodyStart:span.bodyEnd])})
	}
	return parts
}

// ProfileSectionsOf returns the same sections that the editor can change.
// A free-form profile with no headings is one section.
func ProfileSectionsOf(text string) []ProfileSection {
	return profileSections(text, profileSpans(text))
}

func profileSections(text string, spans []profileSpan) []ProfileSection {
	if len(spans) == 0 {
		return []ProfileSection{newSection("Profile", DocumentText(trimBlankText(text)))}
	}
	out := make([]ProfileSection, 0, len(spans))
	for _, span := range spans {
		out = append(out, newSection(DisplayText(span.heading), DocumentText(trimBlankText(text[span.bodyStart:span.bodyEnd]))))
	}
	return out
}

// newSection pairs a heading and body with the count of what the body holds.
func newSection(heading, body string) ProfileSection {
	body, hint := splitComments(body)
	count, kind := countSection(body)
	return ProfileSection{Heading: heading, Body: body, Count: count, Kind: kind, Hint: hint}
}

// countSection applies the Profile count rules in order: `###` entries, then table data
// rows, then bullets, then a one-paragraph comma list. Anything else is prose, with no
// count, so the list shows no meaningless number.
func countSection(body string) (int, string) {
	lines := strings.Split(body, "\n")
	entries := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "### ") {
			entries++
		}
	}
	if entries > 0 {
		return entries, "entries"
	}
	rows, header := 0, false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !tableRow(line) || tableDivider(line) {
			continue
		}
		if !header {
			header = true // the first row names the columns, so it is not data
			continue
		}
		rows++
	}
	if header {
		return rows, "rows"
	}
	bullets := 0
	for _, line := range lines {
		if isBullet(strings.TrimSpace(line)) {
			bullets++
		}
	}
	if bullets > 0 {
		return bullets, "bullets"
	}
	if items, ok := commaItems(body); ok {
		return items, "items"
	}
	return 0, ""
}

// tableRow reports a Markdown table row: it starts and ends with a pipe, as the
// tables in SCHEMA.md do.
func tableRow(line string) bool {
	return len(line) >= 2 && line[0] == '|' && line[len(line)-1] == '|'
}

// tableDivider reports a scaffolding row such as `| :-- | :-- |`: only pipes, colons,
// dashes and spaces, so it separates the header from the data and holds nothing.
func tableDivider(line string) bool {
	for _, r := range line {
		if !strings.ContainsRune("|:- \t", r) {
			return false
		}
	}
	return true
}

// isBullet reports a trimmed list line: `- `, `* ` or `+ `.
func isBullet(line string) bool {
	return strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ ")
}

// commaItems counts the items in a single-paragraph comma list. Prose is not a list:
// sentence punctuation or a colon means the commas join clauses, and a blank-line break
// means more than one paragraph. A list also needs at least two items.
func commaItems(body string) (int, bool) {
	if !strings.Contains(body, ",") {
		return 0, false
	}
	if strings.ContainsAny(body, ".!?;:") {
		return 0, false
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "" {
			return 0, false
		}
	}
	items := 0
	for _, item := range strings.Split(body, ",") {
		if strings.TrimSpace(item) != "" {
			items++
		}
	}
	if items < minCommaListItems {
		return 0, false
	}
	return items, true
}
