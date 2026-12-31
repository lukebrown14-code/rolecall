package documents

// The rewrites between a Document's Markdown and the Typst source it is compiled from,
// and the names the Build gives the PDFs.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// smallWords stay lower case inside a title.
var smallWords = []string{"of", "and", "the", "for", "in", "on", "at", "to", "a", "an"}

var wordBreak = regexp.MustCompile(`[` + spaceChars + `_-]+`)

// nameWordBreak is wordBreak without the hyphen, which an employer's name must keep:
// "4-Sight Australia" is one name, and splitting it would change the name the letter
// gate and the PDFs show.
var nameWordBreak = regexp.MustCompile(`[` + spaceChars + `_]+`)

// titlecase capitalises each word of a role title for a PDF name. A word already
// spelled with a capital after its first letter ("GitLab") is left as it is.
func titlecase(s string) string { return titlecaseOn(wordBreak, s) }

// companyTitlecase is the employer's name as the Build titles it: each word capitalised
// as titlecase does, but with the hyphens kept, so a letter that names the company as
// saved matches and the PDF names keep its hyphen.
func companyTitlecase(s string) string { return titlecaseOn(nameWordBreak, s) }

func titlecaseOn(boundaries *regexp.Regexp, s string) string {
	var out []string
	for i, w := range boundaries.Split(strip(s), -1) {
		switch {
		case w == "":
			continue
		case styled(w):
		case i > 0 && slices.Contains(smallWords, lower(w)):
			w = lower(w)
		default:
			w = capitalise(lower(w))
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

func styled(w string) bool {
	if isUpper(w) {
		return true
	}
	for i, r := range w {
		if i > 0 && unicode.In(r, unicode.Upper, unicode.Other_Uppercase) {
			return true
		}
	}
	return false
}

// capitalise raises the first ASCII lower case letter, so "(cyber" becomes "(Cyber".
func capitalise(w string) string {
	for i := range len(w) {
		if c := w[i]; c >= 'a' && c <= 'z' {
			return w[:i] + strings.ToUpper(w[i:i+1]) + w[i+1:]
		}
	}
	return w
}

// signOff is a salutation or sign-off line whose next line is the name or the first
// sentence, not a blank line.
var signOff = regexp.MustCompile(`(?i)^(?:dear` + space + `.+|(?:(?:kind|warm|warmest|best|with` + space + `+(?:best|kind))` +
	space + `+)?regards|yours` + space + `+(?:sincerely|faithfully|truly)|sincerely|respectfully|(?:many` + space +
	`+)?thanks|thank` + space + `+you|cheers|best(?:` + space + `+wishes)?|all` + space + `+the` + space +
	`+best),` + space + `*$`)

const (
	codeFence     = "```"
	boldMark      = "**"
	hardLineBreak = `\`
)

// keepLineBreaks adds Pandoc's hard line break where the Owner meant a new line: after a
// sign-off such as "Kind regards," and between consecutive bold lines, which Markdown
// would join into one.
func keepLineBreaks(markdown string) string {
	lines := strings.Split(markdown, "\n")
	fenced := false
	for i, line := range lines[:len(lines)-1] {
		if strings.HasPrefix(lstrip(line), codeFence) {
			fenced = !fenced
		}
		stripped := strip(line)
		if fenced || stripped == "" || strings.HasSuffix(line, hardLineBreak) || strings.HasSuffix(line, "  ") {
			continue
		}
		following := lines[i+1]
		if strip(following) == "" || strings.HasPrefix(lstrip(following), codeFence) {
			continue
		}
		if strings.HasPrefix(stripped, "#") || strings.HasPrefix(stripped, "|") {
			continue
		}
		bold := strings.HasPrefix(stripped, boldMark) || strings.HasPrefix(stripped, "- "+boldMark) ||
			strings.HasPrefix(stripped, "* "+boldMark)
		if signOff.MatchString(stripped) || (bold && strings.HasPrefix(following, boldMark)) {
			lines[i] = rstrip(line) + hardLineBreak
		}
	}
	return strings.Join(lines, "\n")
}

var firstHeading = regexp.MustCompile(`^` + space + `*=` + space + `+[^\n]*\n+`)

// stripFirstHeading drops a leading level-1 heading: the Template already prints the name.
func stripFirstHeading(typst string) string { return firstHeading.ReplaceAllString(typst, "") }

var skillsSection = regexp.MustCompile(`(?m)^== Key Skills\n+`)

// skillsAsChips swaps the Key Skills paragraph for a skill-chips() call. The keywords
// come from the Markdown, so each is a clean string literal.
func skillsAsChips(typst, markdown string) string {
	keywords, ok := KeySkills(markdown)
	at := skillsSection.FindStringIndex(typst)
	if !ok || at == nil || at[1] == len(typst) {
		return typst
	}
	end := len(typst)
	if i := strings.Index(typst[at[1]+1:], "\n\n"); i >= 0 {
		end = at[1] + 1 + i
	}
	quoted := make([]string, len(keywords))
	for i, k := range keywords {
		quoted[i] = typstString(k)
	}
	return typst[:at[1]] + "#skill-chips((" + strings.Join(quoted, ", ") + ",))" + typst[end:]
}

// typstString is s as a Typst string literal.
func typstString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < ' ':
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// liftSubject splits the letter's opening "Company — Role (Ref)" line from the body,
// which the Template prints beside the date. A letter that opens on the salutation has
// no subject line.
func liftSubject(typst string) (subject, body string) {
	first, rest, _ := strings.Cut(lstrip(typst), "\n\n")
	if strings.HasPrefix(first, "Dear") || rest == "" {
		return "", typst
	}
	return strip(first), rest
}

// The PDF names, which readers classify by how they start (SCHEMA.md). An employer
// receives these, so they hold only characters that every upload form accepts.

func resumePDF(label string) string { return applicationPDF("resume", label) }

func letterPDF(label string) string { return applicationPDF("cover-letter", label) }

// notInPDFName keeps "/" and NUL, so compile still refuses a name that could steer a path.
var notInPDFName = regexp.MustCompile(`[^\p{L}\p{M}\p{N}/\x00]+`)

func applicationPDF(document, label string) string {
	return strings.Trim(document+"-"+notInPDFName.ReplaceAllString(lower(label), "-"), "-") + ".pdf"
}

// generalCV is the CV whose PDF carries no name of its own.
const generalCV = "general"

func cvPDF(owner, stem string) string {
	if lower(stem) == generalCV {
		return owner + " Resume.pdf"
	}
	return owner + " Resume " + titlecase(stem) + ".pdf"
}
