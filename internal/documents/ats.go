package documents

// The checks on a built PDF's text, as an applicant tracking system reads it.

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// PDF is what the Build tools read back from one built PDF.
type PDF struct {
	Layout string // pdftotext -layout
	Raw    string // pdftotext, in reading order
	Fonts  string // pdffonts' table, or "" when pdffonts is not installed
}

// Source is the Markdown a PDF was built from. Name is its file name, as messages use
// it. Letter skips Resume-only checks and uses a one-page target.
type Source struct {
	Name, Markdown   string
	Letter           bool
	ResumePageTarget int
}

// CheckPDF confirms the PDF yields clean, ordered text and carries the Owner's Contact.
// hint, from TemplateHint, is added to a failure. The notes are the ATS line and any
// page-count warning, which does not fail the Build.
func CheckPDF(source Source, pdf PDF, contact Contact, hint string) (notes []string, err error) {
	layout, raw := universalNewlines(pdf.Layout), universalNewlines(pdf.Raw)
	if reason := contactFailure(layout, contact.Name(), contact.Email()); reason != "" {
		return nil, errors.New("\n  " + source.Name + " fails the contact gate: " + reason + "." +
			"\n  The document must carry the Profile's Contact -- check the workspace templates." + hint)
	}
	fonts := universalNewlines(pdf.Fonts)
	if problems := atsProblems(universalNewlines(source.Markdown), raw, layout, fonts, source.Letter); len(problems) > 0 {
		return nil, errors.New("\n  " + source.Name + " fails the ATS check (the PDF's text, as an ATS reads it):\n    - " +
			strings.Join(problems, "\n    - ") +
			"\n  Fix a heading in the Markdown; anything else comes from the Template." + hint)
	}
	pages := max(1, strings.Count(layout, "\f"))
	checked := "characters, hyphens"
	if !source.Letter {
		checked = "dates, headings, Key Skills order, " + checked
	}
	if fonts != "" {
		checked += ", fonts"
	}
	notes = []string{fmt.Sprintf("        ATS: ok (%s), %s words, %d page(s)", checked, thousands(len(fields(layout))), pages)}
	target := source.ResumePageTarget
	if target == 0 {
		target = store.DefaultResumePageTarget
	}
	switch {
	case source.Letter && pages > 1:
		notes = append(notes, fmt.Sprintf("        OVERFLOW: %d pages, Cover letter target is 1.", pages))
	case source.Letter:
	case pages > target:
		notes = append(notes, fmt.Sprintf("        OVERFLOW: %d pages, Resume target is %d.", pages, target))
	}
	return notes, nil
}

// thousands writes n with a comma between each three digits.
func thousands(n int) string {
	const group = 3
	s := strconv.Itoa(n)
	for i := len(s) - group; i > 0; i -= group {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// contactFailure says why the text does not carry the Owner's Contact, or "". It catches
// a stale Template that still prints someone else's.
func contactFailure(text, name, email string) string {
	if name != "" && !strings.Contains(upper(text), upper(name)) {
		return "the Profile name " + repr(name) + " is not in the extracted text"
	}
	if email != "" && !strings.Contains(text, email) {
		return "the Profile email " + repr(email) + " is not in the extracted text"
	}
	return ""
}

// atsProblems is every reason the PDF's text would read badly to an ATS.
func atsProblems(markdown, raw, layout, fonts string, letter bool) []string {
	var problems []string
	if !letter {
		var lines []string
		for _, line := range splitLines(raw) {
			if strip(line) != "" {
				lines = append(lines, line)
			}
		}
		problems = append(problems, roleLineProblems(markdown, lines)...)
		var layoutLines []string
		if isWindows {
			layoutLines = splitLines(layout)
		}
		problems = append(problems, headingProblems(markdown, lines, layoutLines)...)
		problems = append(problems, skillsOrderProblems(markdown, raw)...)
	}
	problems = append(problems, charProblems(raw)...)
	problems = append(problems, hyphenProblems(layout)...)
	return append(problems, fontProblems(fonts)...)
}

var (
	plainQuotes  = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`)
	markdownMark = regexp.MustCompile("[*_`\\\\]")
	datedRole    = regexp.MustCompile(`(?m)^###` + space + `+(.+?)` + space + `+\|` + space + `+(.+?)` + space + `*$`)
	section2     = regexp.MustCompile(`(?m)^##` + space + `+(.+?)` + space + `*#*` + space + `*$`)
)

// flat is text as compared across Markdown and PDF: one space, plain dashes and quotes.
func flat(s string) string {
	s = dashWithSpace.ReplaceAllString(plainQuotes.Replace(s), "-")
	return lower(strip(spaceRun.ReplaceAllString(s, " ")))
}

// markdownPlain is a heading's text without inline marks or escapes.
func markdownPlain(s string) string {
	return strip(strings.ReplaceAll(markdownMark.ReplaceAllString(s, ""), "--", "–"))
}

// roleLineProblems is each `### Role | Dates` whose dates are not on the role's
// extracted line. A role wrapped over two lines may carry its dates on the second.
func roleLineProblems(markdown string, lines []string) []string {
	flatLines := make([]string, len(lines))
	for i, line := range lines {
		flatLines[i] = flat(line)
	}
	var problems []string
	for _, m := range datedRole.FindAllStringSubmatch(markdown, -1) {
		role, when := flat(markdownPlain(m[1])), flat(markdownPlain(m[2]))
		found, matched := roleLine(flatLines, role, when)
		switch {
		case matched:
		case found:
			problems = append(problems, "the dates of "+repr(markdownPlain(m[1]))+" are not on its line in the PDF text")
		default:
			problems = append(problems, "the role "+repr(markdownPlain(m[1]))+" is not in the PDF text as one line")
		}
	}
	return problems
}

// roleLine reports whether the lines hold the role, and whether with its dates.
func roleLine(lines []string, role, when string) (found, matched bool) {
	for i, line := range lines {
		if at := strings.Index(line, role); at >= 0 {
			found = true
			if strings.Contains(line[at+len(role):], when) {
				return true, true
			}
		} else if i+1 < len(lines) && strings.Contains(line+" "+lines[i+1], role) && strings.Contains(lines[i+1], when) {
			return true, true
		}
	}
	return found, false
}

// standardHeadings are the section headings an ATS files a resume's text under. A
// heading outside this list reads as part of the section above it.
var standardHeadings = []string{
	"summary", "professional summary", "profile", "career summary", "objective",
	"key skills", "skills", "technical skills", "core skills", "core competencies",
	"experience", "professional experience", "work experience", "employment history",
	"relevant experience", "career history",
	"education", "education and training", "qualifications", "training",
	"professional development",
	"certifications", "certificates", "licences", "licenses",
	"certifications and licences", "certifications and licenses",
	"projects", "selected projects", "personal projects", "open source",
	"publications", "awards", "honours", "honors", "achievements",
	"volunteering", "volunteer experience", "languages", "interests",
	"referees", "references", "additional information",
}

// headingProblems is each level-2 heading that is not standard, or that the PDF does not
// yield as words.
func headingProblems(markdown string, lines, layoutLines []string) []string {
	printed := map[string]bool{}
	readingOrder := make([]string, 0, len(lines))
	for _, line := range lines {
		line = flat(line)
		printed[line] = true
		readingOrder = append(readingOrder, line)
	}
	laidOut := map[string]bool{}
	for _, line := range layoutLines {
		laidOut[flat(line)] = true
	}
	var problems []string
	for _, m := range section2.FindAllStringSubmatch(markdown, -1) {
		plain := markdownPlain(m[1])
		heading := flat(plain)
		// Windows Poppler can join a heading to the paragraph. Accept that
		// only if the words stay intact and the heading has its own layout line.
		joined := laidOut[heading] && slices.ContainsFunc(readingOrder, func(line string) bool {
			return strings.HasPrefix(line, heading+" ")
		})
		switch {
		case !slices.Contains(standardHeadings, heading):
			problems = append(problems, "section heading "+repr(plain)+" is not one an ATS recognises; use a standard one"+
				" such as Professional Summary, Key Skills, Professional Experience, Skills or Education")
		case !printed[heading] && !joined:
			problems = append(problems, "section heading "+repr(plain)+" does not come out of the PDF as one line")
		}
	}
	return problems
}

// skillsOrderProblems wants each Key Skills keyword, after the heading, in the
// Markdown's order. Tags a reader takes for columns come out shuffled.
func skillsOrderProblems(markdown, raw string) []string {
	keywords, _, ok := keySkills(markdown)
	if !ok {
		return nil
	}
	text := flat(raw)
	pos := strings.Index(text, "key skills")
	if pos < 0 {
		return nil
	}
	for _, keyword := range keywords {
		at := strings.Index(text[pos:], flat(keyword))
		if at < 0 {
			return []string{"Key Skills come out of the PDF out of order, from " + repr(keyword) + " on"}
		}
		pos += at + len(flat(keyword))
	}
	return nil
}

// badChars are merged-letter glyphs (ligatures) and the marks of text a PDF reader could
// not map back to letters.
var badChars = regexp.MustCompile(`[\x{fb00}-\x{fb06}\x{fffd}\x{e000}-\x{f8ff}]`)

// maxBadWords is the most words a character failure lists.
const maxBadWords = 6

func charProblems(text string) []string {
	var words []string
	for _, w := range fields(text) {
		if badChars.MatchString(w) {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return nil
	}
	slices.Sort(words)
	words = slices.Compact(words)
	words = words[:min(len(words), maxBadWords)]
	for i, w := range words {
		words[i] = repr(w)
	}
	return []string{"merged-letter or unreadable characters in the PDF text: " + strings.Join(words, ", ")}
}

var (
	trailingHyphen = regexp.MustCompile(`([A-Za-z]+)-$`)
	leadingWord    = regexp.MustCompile(`^` + space + `*([A-Za-z]+)`)
)

// hyphenProblems is each word broken across lines at a hyphen: a PDF reader joins the
// halves, so the word is lost.
func hyphenProblems(layout string) []string {
	lines := splitLines(layout)
	var problems []string
	for i := 0; i+1 < len(lines); i++ {
		head := trailingHyphen.FindStringSubmatch(rstrip(lines[i]))
		tail := leadingWord.FindStringSubmatch(rstrip(lines[i+1]))
		if head != nil && tail != nil {
			problems = append(problems, head[1]+"-"+tail[1]+" is split across two lines at its hyphen")
		}
	}
	return problems
}

// embeddedColumn is the header of pdffonts' column saying a font is embedded.
const embeddedColumn = "emb"

// fontHeaderLines is the column names and the rule under them.
const fontHeaderLines = 2

// fontProblems is each font pdffonts lists as not embedded. The column is found from
// the header, since a font type may hold a space ("CID TrueType").
func fontProblems(table string) []string {
	lines := splitLines(table)
	if len(lines) < fontHeaderLines {
		return nil
	}
	before, _, ok := strings.Cut(lines[0], embeddedColumn)
	if !ok {
		return nil
	}
	column := len([]rune(before))
	var problems []string
	for _, line := range lines[fontHeaderLines:] {
		runes := []rune(line)
		if strip(line) == "" || column >= len(runes) {
			continue
		}
		if strip(string(runes[column:min(column+len(embeddedColumn), len(runes))])) == "no" {
			problems = append(problems, "font not embedded: "+fields(line)[0])
		}
	}
	return problems
}
