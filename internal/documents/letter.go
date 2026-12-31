package documents

// The cover letter's content checks.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// defaultBanned is used when the style guide gives no list.
var defaultBanned = []string{
	"I am writing to apply for",
	"I believe I would be a great fit",
	"This role is an exciting opportunity for me",
	"I was excited to see",
	"I am passionate about",
	"Thank you for considering my application",
	"Please find attached",
}

var (
	bannedHeading   = regexp.MustCompile(`### Banned openings and phrases`)
	quoted          = regexp.MustCompile(`"([^"]+)"`)
	ellipsis        = regexp.MustCompile(`…|\.\.\.`)
	curlyQuotes     = strings.NewReplacer("“", `"`, "”", `"`)
	paragraphBreak  = regexp.MustCompile(`\n` + space + `*\n`)
	companySuffix   = regexp.MustCompile(`(?i)` + space + `+(pty\.?` + space + `*)?(ltd|l` + anyI + `m` + anyI + `ted)\.?$`)
	asciiLetterRuns = regexp.MustCompile(`[A-Za-z]+`)
)

const practicalNote = "One practical note"

// bannedPhrases is the quoted openings and phrases of the style guide's list, each up
// to any "…".
func bannedPhrases(style string) []string {
	body, _, ok := sectionBody(universalNewlines(style), bannedHeading, false, "\n### ", "\n---")
	if !ok {
		return defaultBanned
	}
	var found []string
	for _, m := range quoted.FindAllStringSubmatch(curlyQuotes.Replace(body), -1) {
		if q := strip(ellipsis.Split(m[1], -1)[0]); q != "" {
			found = append(found, q)
		}
	}
	if len(found) == 0 {
		return defaultBanned
	}
	return found
}

// The lengths of a company name that can stand for its initials.
const (
	minInitials = 2
	maxInitials = 6
)

// acronymExpanded counts ABC as mentioned when "Australian Broadcasting Corporation" is.
func acronymExpanded(stem, text string) bool {
	n := len([]rune(stem))
	if !isUpper(stem) || n < minInitials || n > maxInitials {
		return false
	}
	words := asciiLetterRuns.FindAllString(text, -1)
	for i := 0; i+n <= len(words); i++ {
		var initials strings.Builder
		for _, w := range words[i : i+n] {
			if !isUpper(w[:1]) {
				break
			}
			initials.WriteByte(w[0])
		}
		if initials.String() == stem {
			return true
		}
	}
	return false
}

// letterErrors is every reason the letter reads wrong for this employer.
func (g Gates) letterErrors(text, company string) []string {
	var paragraphs []string
	for _, p := range paragraphBreak.Split(text, -1) {
		if strip(p) != "" && !strings.HasPrefix(lstrip(p), "#") {
			paragraphs = append(paragraphs, strip(p))
		}
	}
	if len(paragraphs) == 0 {
		return []string{"cover letter is empty"}
	}
	var errs []string
	if len(paragraphs) < 2 && !strings.HasPrefix(paragraphs[0], "Dear") {
		errs = append(errs, "no 'Dear ...' line or subject line")
	}
	stem := strip(companySuffix.ReplaceAllString(company, ""))
	if stem != "" && !namedEmployer(stem, text) && !acronymExpanded(stem, text) {
		errs = append(errs, "company name "+repr(company)+" is not mentioned")
	}
	// The style guide says when to leave the note out, so none is allowed.
	if n := strings.Count(text, practicalNote); n > 1 {
		errs = append(errs, fmt.Sprintf("'One practical note' paragraph appears %d times, expected at most once", n))
	}
	flat := lower(spaceRun.ReplaceAllString(strings.ReplaceAll(text, "’", "'"), " "))
	for _, phrase := range bannedPhrases(g.Style) {
		if strings.Contains(flat, lower(phrase)) {
			errs = append(errs, "banned phrase (plugin/styles/au.md): "+repr(phrase))
		}
	}
	return errs
}

// namedEmployer reports that the letter names the employer as a whole word, so
// "Sight-Corp" does not pass for a letter that only says "Insight-Corp". The match
// folds case and reads a curly apostrophe as a straight one, so a letter that spells a
// saved "O'Neil-Smith" as "O’Neil-Smith" still names it.
func namedEmployer(stem, text string) bool {
	return len(nameOccurrences(fold(strings.ReplaceAll(text, "’", "'")), stem)) > 0
}

// nameNeedles are the employer's name as saved and without its Pty/Ltd ending, either
// of which a letter may use to name it.
func nameNeedles(company string) []string {
	company = strip(company)
	if company == "" {
		return nil
	}
	needles := []string{company}
	if stem := strip(companySuffix.ReplaceAllString(company, "")); stem != "" && stem != company {
		needles = append(needles, stem)
	}
	return needles
}

// nameOccurrences is the [start, end) byte spans of each whole-word occurrence of the
// employer's name in the folded letter, which callers pass already folded and with a
// straight apostrophe.
func nameOccurrences(folded, company string) [][2]int {
	var spans [][2]int
	for _, name := range nameNeedles(company) {
		needle := fold(strings.ReplaceAll(name, "’", "'"))
		for from := 0; from < len(folded); {
			i := strings.Index(folded[from:], needle)
			if i < 0 {
				break
			}
			at := from + i
			if atBoundary(folded, at) && atBoundary(folded, at+len(needle)) {
				spans = append(spans, [2]int{at, at + len(needle)})
			}
			from = at + runeLen(folded, at)
		}
	}
	return spans
}

func (g Gates) checkLetterContent(text, company string) (string, error) {
	if errs := g.letterErrors(text, company); len(errs) > 0 {
		return "", errors.New("\n  cover-letter.md fails the letter checks:\n    - " + strings.Join(errs, "\n    - "))
	}
	if !strings.Contains(text, practicalNote) {
		return "        letter: ok (no practical note)", nil
	}
	return "        letter: ok", nil
}
