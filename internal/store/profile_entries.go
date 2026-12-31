package store

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// The jobs, projects and courses in a Profile section, read out of its Markdown one entry at
// a time so the Desktop app can edit each in its own box. An edit changes only the lines it is
// about: every other entry, and every other line of this one, keeps its bytes. An entry that
// holds anything the boxes cannot show is Plain, and is edited as its own Markdown instead.

// ProfileEntryKind is how a section writes its entries.
type ProfileEntryKind struct {
	// bullets marks entries that are `- **name** — text` lines rather than `### ` blocks.
	bullets bool
	// keys are the `**Key:** value` lines a block may hold, in the order they are written.
	keys []string
}

// The lines under a job or course heading, as the Profile writes them.
const (
	entryDates    = "Dates"
	entryTitle    = "Canonical title"
	entryVariants = "Approved variants"
	entrySchedule = "Work schedule"
)

var profileEntryKinds = map[string]ProfileEntryKind{
	ExperienceHeading: {keys: []string{entryDates, entryTitle, entryVariants, entrySchedule}},
	"Education":       {keys: []string{entryDates}},
	"Projects":        {bullets: true},
}

// ProfileEntryKindOf is how the section under heading writes its entries, or false when it is
// not a list of them.
func ProfileEntryKindOf(heading string) (ProfileEntryKind, bool) {
	kind, ok := profileEntryKinds[heading]
	return kind, ok
}

// ProfileEntry is one job, project or course.
type ProfileEntry struct {
	// Name is the employer, course or project, and Place the employer's place or the school.
	Name, Place string
	// From and To are the dates as written. Current is an entry with no end yet, whose To is "".
	From, To string
	Current  bool
	Schedule string
	Title    string   // a job's canonical title
	Variants []string // the other titles a resume may use for it
	Points   []string // what was done, one bullet each; a line break is a wrapped or nested line
	Text     string   // what a project is
	// Plain is an entry not in the layout above. Only Name and Source describe it.
	Plain bool
	// Source is the entry's Markdown as it stands.
	Source string

	sep, now, marker string // how its dates, or a project's name, are joined; its word for Present; its bullet
	loose            bool   // a blank line between its bullets
	first            int    // the line its bullets start on, or -1
}

// ProfileEntries is one section's entries, with what stands before and between them.
type ProfileEntries struct {
	// Lead is the text before the first entry, without its comments.
	Lead string
	List []ProfileEntry

	kind ProfileEntryKind
	lead string
	gaps []string // what separates each entry from the next
}

// ErrProfileEntryHeading reports an entry's Markdown that no longer starts as one, so saving
// it would join it to the entry above.
var ErrProfileEntryHeading = errors.New("keep the first line's ### heading or bullet, so this stays an entry of its own")

// ErrProfileEntryOpen reports an entry's Markdown that would take in what follows it.
var ErrProfileEntryOpen = errors.New("leave out ## headings and close every ``` block, so the rest of your Profile stays as it is")

const (
	blockStart = "### "
	entryDash  = " — "
	rangeDash  = " – "
	present    = "Present"
)

var (
	compactDateRange = regexp.MustCompile(`^([0-9]{4}(?:-[0-9]{2})?)-([0-9]{4}(?:-[0-9]{2})?|(?i:present|ongoing|current|now))$`)
	entryLine        = regexp.MustCompile(`^(\*\*([^*:]+)(?::\*\*|\*\*:)\s*)(.*?)(\s*)$`)
	projectLine      = regexp.MustCompile(`^([-*+] )\*\*([^*]+?)(?:\*\*(\s+[—–-]\s+|:\s+|\s*$)|(:\*\*\s*))(.*)$`)
	presentWord      = regexp.MustCompile(`(?i)^(present|ongoing|current|now)$`)
)

// ProfileSectionText is the index-th `##` section's Markdown as it stands, comments included,
// with LF line endings and without the blank lines around it.
func ProfileSectionText(text string, index int) (string, bool) {
	spans := profileSpans(text)
	if index < 0 || index >= len(spans) {
		return "", false
	}
	body := text[spans[index].bodyStart:spans[index].bodyEnd]
	return trimBlankText(strings.ReplaceAll(body, "\r\n", "\n")), true
}

// ParseProfileEntries reads a section's Markdown as entries. A list of projects written as
// `### ` blocks has no layout of its own, so each of those is Plain.
func ParseProfileEntries(kind ProfileEntryKind, text string) *ProfileEntries {
	blocks := splitEntries(text, func(line string) bool { return strings.HasPrefix(line, blockStart) })
	plain := kind.bullets && len(blocks) > 1
	if plain {
		kind = ProfileEntryKind{}
	} else if kind.bullets {
		blocks = splitEntries(text, isBullet)
	}
	p := &ProfileEntries{kind: kind, lead: blocks[0]}
	p.Lead, _ = splitComments(DocumentText(p.lead))
	for _, block := range blocks[1:] {
		source := trimBlankText(block)
		entry, ok := kind.read(source)
		if !ok || plain || DocumentText(source) != source {
			entry = ProfileEntry{Name: plainName(source), Plain: true, Source: source}
		}
		p.List = append(p.List, entry)
		p.gaps = append(p.gaps, block[len(source):])
	}
	return p
}

// splitEntries is text cut before every line that starts an entry: what comes first, then
// each entry with the blank lines after it. A line inside fenced code starts nothing.
func splitEntries(text string, starts func(string) bool) []string {
	out, fenced := []string{""}, false
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
		} else if !fenced && starts(line) {
			out = append(out, "")
		}
		out[len(out)-1] += line
	}
	return out
}

// plainName is what to call an entry that is edited as Markdown.
func plainName(source string) string {
	line, _, _ := strings.Cut(source, "\n")
	line = strings.TrimSpace(strings.TrimLeft(line, "#-*+ "))
	return DisplayText(strings.NewReplacer("**", "", "`", "").Replace(line))
}

// read is the entry source holds, or false when any of it would not show in the entry's box.
func (k ProfileEntryKind) read(source string) (ProfileEntry, bool) {
	if k.bullets {
		return readProject(source)
	}
	lines := strings.Split(source, "\n")
	e := ProfileEntry{Source: source, first: -1}
	e.Name = strings.TrimSpace(strings.TrimPrefix(lines[0], blockStart))
	if at := strings.LastIndex(e.Name, entryDash); at > 0 {
		e.Name, e.Place = e.Name[:at], strings.TrimSpace(e.Name[at+len(entryDash):])
	}
	seen, blank := map[string]bool{}, false
	for i, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			blank = true
			continue
		}
		switch m := entryLine.FindStringSubmatch(line); {
		case e.first < 0 && m != nil && slices.Contains(k.keys, m[2]) && !seen[m[2]]:
			seen[m[2]] = true
			e.setLine(m[2], m[3])
		case isBullet(line) && (e.marker == "" || e.marker == line[:2]):
			if e.first < 0 {
				e.first, e.marker = i+1, line[:2]
			} else if blank {
				e.loose = true
			}
			e.Points = append(e.Points, line[2:])
		case e.first >= 0 && !blank && strings.HasPrefix(line, "  "):
			e.Points[len(e.Points)-1] += "\n" + line[2:]
		default:
			return ProfileEntry{}, false
		}
		blank = false
	}
	return e, true
}

// setLine reads one `**Key:** value` line into e.
func (e *ProfileEntry) setLine(key, value string) {
	switch key {
	case entryDates:
		e.From = value
		for _, sep := range []string{rangeDash, entryDash, " - ", " to ", "–", "—"} {
			from, to, ok := strings.Cut(value, sep)
			if !ok {
				continue
			}
			e.From, e.To, e.sep = strings.TrimSpace(from), strings.TrimSpace(to), sep
			if presentWord.MatchString(e.To) {
				e.Current, e.now, e.To = true, e.To, ""
			}
			return
		}
		if dates := compactDateRange.FindStringSubmatch(value); dates != nil {
			e.From, e.To, e.sep = dates[1], dates[2], "-"
			if presentWord.MatchString(e.To) {
				e.Current, e.now, e.To = true, e.To, ""
			}
		}
	case entryTitle:
		e.Title = value
	case entryVariants:
		e.Variants = commaList(value)
	case entrySchedule:
		e.Schedule = value
	}
}

func commaList(value string) []string {
	var out []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func readProject(source string) (ProfileEntry, bool) {
	line, rest, more := strings.Cut(source, "\n")
	m := projectLine.FindStringSubmatch(line)
	if m == nil {
		return ProfileEntry{}, false
	}
	e := ProfileEntry{Source: source, marker: m[1], Name: m[2], sep: m[3] + m[4], Text: m[5]}
	if more {
		for line := range strings.SplitSeq(rest, "\n") {
			if !strings.HasPrefix(line, "  ") || strings.TrimSpace(line) == "" {
				return ProfileEntry{}, false
			}
			e.Text += "\n" + line[2:]
		}
	}
	return e, true
}

// Text is the section's Markdown with the edits made.
func (p *ProfileEntries) Text() string {
	var b strings.Builder
	b.WriteString(p.lead)
	for i, e := range p.List {
		b.WriteString(e.Source)
		if i < len(p.List)-1 {
			b.WriteString(p.gaps[i])
		}
	}
	return b.String()
}

// Set changes the lines of entry i that e has different values for.
func (p *ProfileEntries) Set(i int, e ProfileEntry) { p.List[i].Source = p.kind.write(p.List[i], e) }

// SetSource replaces entry i's Markdown. A section heading in it, or code left open, is
// refused: the entries and sections below would no longer be read as they were.
func (p *ProfileEntries) SetSource(i int, source string) error {
	source = trimBlankText(strings.ReplaceAll(source, "\r\n", "\n"))
	start, _, _ := strings.Cut(source, "\n")
	if p.kind.bullets && !isBullet(start) || !p.kind.bullets && !strings.HasPrefix(start, blockStart) {
		return ErrProfileEntryHeading
	}
	if below := profileSpans(source + "\n## Below\n"); len(below) != 1 || below[0].start <= len(source) {
		return ErrProfileEntryOpen
	}
	p.List[i].Source = source
	return nil
}

// Add puts a new entry first, as the newest is.
func (p *ProfileEntries) Add(e ProfileEntry) {
	blank, gap := ProfileEntry{Source: "###", first: -1}, "\n\n"
	if p.kind.bullets {
		blank, gap = ProfileEntry{Source: "- ", marker: "- "}, "\n"
	}
	if len(p.gaps) > 1 {
		gap = p.gaps[0]
	}
	if p.lead != "" {
		p.lead = strings.TrimRight(p.lead, "\n") + "\n\n"
	}
	e.Source = p.kind.write(blank, e)
	p.List, p.gaps = slices.Insert(p.List, 0, e), slices.Insert(p.gaps, 0, gap)
}

// MoveUp swaps entry i with the one above it.
func (p *ProfileEntries) MoveUp(i int) { p.List[i-1], p.List[i] = p.List[i], p.List[i-1] }

// Remove takes entry i out.
func (p *ProfileEntries) Remove(i int) {
	p.List, p.gaps = slices.Delete(p.List, i, i+1), slices.Delete(p.gaps, i, i+1)
}

// write is old's Markdown with the lines changed that e differs in.
func (k ProfileEntryKind) write(old, e ProfileEntry) string {
	if k.bullets {
		if old.Name == e.Name && old.Text == e.Text {
			return old.Source
		}
		out := old.marker + "**" + e.Name + "**"
		switch {
		case e.Text == "":
			return out
		case strings.HasPrefix(old.sep, ":**"):
			out = old.marker + "**" + e.Name + old.sep
		case strings.TrimSpace(old.sep) == "":
			out += entryDash
		default:
			out += old.sep
		}
		return out + strings.ReplaceAll(e.Text, "\n", "\n  ")
	}
	lines := strings.Split(old.Source, "\n")
	var points []string
	if old.first >= 0 {
		lines, points = slices.Clip(lines[:old.first]), lines[old.first:]
	}
	if old.Name != e.Name || old.Place != e.Place {
		lines[0] = blockStart + e.Name
		if e.Place != "" {
			lines[0] += entryDash + e.Place
		}
	}
	if old.From != e.From || old.To != e.To || old.Current != e.Current {
		lines = k.setLine(lines, entryDates, datesOf(old, e))
	}
	if old.Title != e.Title {
		lines = k.setLine(lines, entryTitle, e.Title)
	}
	if !slices.Equal(old.Variants, e.Variants) {
		lines = k.setLine(lines, entryVariants, strings.Join(e.Variants, ", "))
	}
	if old.Schedule != e.Schedule {
		lines = k.setLine(lines, entrySchedule, e.Schedule)
	}
	if !slices.Equal(old.Points, e.Points) {
		points = nil
		for i, point := range e.Points {
			if old.loose && i > 0 {
				points = append(points, "")
			}
			points = append(points, orBullet(old.marker)+strings.ReplaceAll(point, "\n", "\n  "))
		}
	}
	if old.first < 0 || len(points) == 0 {
		for strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		if len(points) > 0 {
			lines = append(lines, "")
		}
	}
	return strings.Join(append(lines, points...), "\n")
}

func orBullet(marker string) string {
	if marker == "" {
		return "- "
	}
	return marker
}

// datesOf is e's dates, joined and worded as old's were.
func datesOf(old, e ProfileEntry) string {
	to, sep := e.To, old.sep
	if e.Current {
		if to = old.now; to == "" {
			to = present
		}
	}
	if sep == "" {
		sep = rangeDash
	}
	if to == "" {
		return e.From
	}
	return e.From + sep + to
}

// setLine writes one `**Key:** value` line of an entry above its bullets, takes it out when
// the value is empty, or puts it in where it belongs.
func (k ProfileEntryKind) setLine(lines []string, key, value string) []string {
	at, after := -1, 0
	for i, line := range lines {
		m := entryLine.FindStringSubmatch(line)
		if i == 0 || m == nil {
			continue
		}
		if m[2] == key {
			at = i
			lines[i] = m[1] + value + m[4]
		} else if slices.Index(k.keys, m[2]) < slices.Index(k.keys, key) {
			after = i
		}
	}
	switch line := "**" + key + ":** " + value; {
	case at >= 0 && value == "":
		return slices.Delete(lines, at, at+1)
	case at >= 0 || value == "":
		return lines
	case after > 0:
		return slices.Insert(lines, after+1, line)
	default:
		rest := lines[1:]
		for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
			rest = rest[1:]
		}
		if len(rest) == 0 || entryLine.FindStringSubmatch(rest[0]) == nil {
			rest = append([]string{""}, rest...) // a blank line before the bullets
		}
		return append([]string{lines[0], "", line}, rest...)
	}
}

// AddProfileSection puts a new `##` section at the end of master-profile.md, for one the
// Profile does not have yet. was, before and wrote are as for SetProfileSection.
func (s *Store) AddProfileSection(heading, body, was string) (before []byte, wrote string, err error) {
	err = s.exclusively(func(tx *Store) error {
		text, readErr := tx.readMasterProfileText()
		if readErr != nil {
			return readErr
		}
		if profileRevision([]byte(text)) != was {
			return ErrProfileChanged
		}
		eol := lineEnding(text)
		out := strings.TrimRight(text, "\r\n") + eol + eol + "## " + heading + eol + eol + profileBlock(body, eol)
		out = carryExperienceKeeps(text, out)
		if writeErr := tx.replaceProfile(masterProfileName, []byte(out), was); writeErr != nil {
			return writeErr
		}
		before, wrote = []byte(text), profileRevision([]byte(out))
		return nil
	})
	return before, wrote, err
}
