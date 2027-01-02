package store

import (
	"slices"
	"strings"
)

// Two plain layouts a Profile part may have, which the Desktop app shows as a list or a form
// rather than as text: a list of lines, and a table of two columns. Each changes only what it
// is about, and everything around it keeps its bytes. A part laid out any other way is not
// read here, and is edited as Markdown.

// ProfileList is a part that is only a list: bullets, or words with commas between them.
type ProfileList struct {
	// Commas marks words on one line rather than bullets.
	Commas bool
	Items  []string

	before, after string
	sources       []string // each bullet's own lines
}

// ParseProfileList reads text as a list, or false when it holds anything else. Headings and
// comments above the list are kept.
func ParseProfileList(text string) (*ProfileList, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	before, body, after := listBody(text)
	l := &ProfileList{before: before, after: after}
	if words := commaList(strings.ReplaceAll(body, "\n", " ")); shortWords(body, words) {
		l.Commas, l.Items = true, words
		return l, true
	}
	for line := range strings.Lines(body) {
		text := strings.TrimRight(line, "\n")
		last := len(l.Items) - 1
		switch {
		case isBullet(text):
			l.Items, l.sources = append(l.Items, strings.TrimSpace(text[2:])), append(l.sources, line)
		case last >= 0 && strings.HasPrefix(text, " ") && !isBullet(strings.TrimSpace(text)):
			l.Items[last] += " " + strings.TrimSpace(text)
			l.sources[last] += line
		default:
			return nil, false
		}
	}
	return l, len(l.Items) > 0 && !slices.Contains(l.Items, "")
}

// shortWords reports one paragraph of words or names with commas between them. Prose has
// longer parts, or sentences in them.
func shortWords(body string, words []string) bool {
	const longest = 40
	return len(words) > 0 && !isBullet(body) && !strings.Contains(body, "\n\n") &&
		!slices.ContainsFunc(words, func(word string) bool {
			return len(word) > longest || strings.ContainsAny(word, "!?;:|#") || strings.HasSuffix(word, ".") || strings.Contains(word, ". ")
		})
}

// listBody is text without the headings, comments and blank lines around its content.
func listBody(text string) (before, body, after string) {
	start := 0
	for start < len(text) {
		rest := text[start:]
		if strings.HasPrefix(rest, "<!--") {
			end := strings.Index(rest, "-->")
			if end < 0 {
				return text, "", ""
			}
			start += end + len("-->")
			continue
		}
		line, _, _ := strings.Cut(rest, "\n")
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "# ") {
			break
		}
		start = min(start+len(line)+1, len(text))
	}
	end := len(strings.TrimRight(text, " \t\n"))
	if end <= start {
		return text, "", ""
	}
	return text[:start], text[start:end], text[end:]
}

// Add puts an item at the end.
func (l *ProfileList) Add(item string) {
	l.Items = append(l.Items, item)
	l.sources = append(l.sources, "")
}

// Remove takes out the item at i.
func (l *ProfileList) Remove(i int) {
	l.Items = slices.Delete(l.Items, i, i+1)
	if !l.Commas {
		l.sources = slices.Delete(l.sources, i, i+1)
	}
}

// Text is the part with its list as it now is.
func (l *ProfileList) Text() string {
	if l.Commas {
		return l.before + strings.Join(l.Items, ", ") + l.after
	}
	marker := "- "
	if len(l.sources) > 0 && l.sources[0] != "" {
		marker = l.sources[0][:2]
	}
	var b strings.Builder
	for i, item := range l.Items {
		if source := strings.TrimRight(l.sources[i], "\n"); source != "" {
			b.WriteString(source + "\n")
		} else {
			b.WriteString(marker + item + "\n")
		}
	}
	return l.before + strings.TrimRight(b.String(), "\n") + l.after
}

// NewProfileList is a list for a part that holds nothing yet but text, such as its heading.
func NewProfileList(text string, commas bool) (*ProfileList, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	before, body, after := listBody(text)
	if body != "" {
		return nil, false
	}
	if before != "" && !strings.HasSuffix(before, "\n\n") {
		before = strings.TrimRight(before, "\n") + "\n\n"
	}
	return &ProfileList{Commas: commas, before: before, after: after}, true
}

// ProfilePair is one row of a ProfileTable.
type ProfilePair struct{ Name, Value string }

// ProfileTable is a part that is only a table of two columns.
type ProfileTable struct {
	Rows []ProfilePair

	before, head, after string
}

// ParseProfileTable reads text as a two-column table, or false when it holds anything else.
// An empty part is a table with no rows yet, under head.
func ParseProfileTable(text, head string) (*ProfileTable, bool) {
	before, body, after := listBody(strings.ReplaceAll(text, "\r\n", "\n"))
	if body == "" {
		if before != "" {
			before = strings.TrimRight(before, "\n") + "\n\n"
		}
		return &ProfileTable{before: before, head: head, after: after}, true
	}
	lines := strings.Split(body, "\n")
	if len(lines) < 2 || !tableRow(lines[0]) || !tableRow(lines[1]) || !tableDivider(lines[1]) {
		return nil, false
	}
	t := &ProfileTable{before: before, head: lines[0] + "\n" + lines[1], after: after}
	for _, line := range append([]string{lines[0]}, lines[2:]...) {
		cells := tableCells(line)
		if !tableRow(line) || len(cells) != 2 {
			return nil, false
		}
		t.Rows = append(t.Rows, ProfilePair{cells[0], cells[1]})
	}
	t.Rows = t.Rows[1:]
	return t, true
}

// tableCells are a row's cells, with an escaped pipe kept inside its cell.
func tableCells(line string) []string {
	const held = "\x00"
	line = strings.ReplaceAll(line, `\|`, held)
	cells := strings.Split(strings.Trim(line, "|"), "|")
	for i, cell := range cells {
		cells[i] = strings.TrimSpace(strings.ReplaceAll(cell, held, "|"))
	}
	return cells
}

// Text is the part with the table's rows as they now are.
func (t *ProfileTable) Text() string {
	out := t.before + t.head
	for _, row := range t.Rows {
		out += "\n| " + strings.ReplaceAll(row.Name, "|", `\|`) + " | " + strings.ReplaceAll(row.Value, "|", `\|`) + " |"
	}
	return out + t.after
}
