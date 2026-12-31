package documents

// The cover letter's content checks.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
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
	stem := employerStem(company)
	if stem != "" && len(employerMentions(foldName(text), company)) == 0 && !acronymExpanded(stem, text) {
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

// foldName is s as names are compared: case folded, a curly apostrophe read as straight,
// and each run of spaces or underscores, of any kind, read as one space.
func foldName(s string) string {
	return fold(nameWordBreak.ReplaceAllString(strings.ReplaceAll(s, "’", "'"), " "))
}

// employerStem is the employer's name without its Pty/Ltd ending, which a letter may omit.
func employerStem(company string) string {
	return strip(companySuffix.ReplaceAllString(strip(nameWordBreak.ReplaceAllString(company, " ")), ""))
}

// employerMentions is the [start, end) byte spans where folded, a text passed through
// foldName, names the employer. A name inside a longer word or hyphenated name is not a
// mention: neither "Insight-Corp" nor "Clear-Sight-Corp" names "Sight-Corp". The name's
// own punctuation ("Yahoo!") is part of it.
func employerMentions(folded, company string) [][2]int {
	name := foldName(employerStem(company))
	if name == "" {
		return nil
	}
	var spans [][2]int
	for from := 0; from < len(folded); {
		i := strings.Index(folded[from:], name)
		if i < 0 {
			break
		}
		at := from + i
		if end := at + len(name); !joinedBefore(folded, at) && !joinedAfter(folded, end) {
			spans = append(spans, [2]int{at, end})
		}
		from = at + runeLen(folded, at)
	}
	return spans
}

func isHyphen(r rune) bool { return r == '-' || r == '\u2010' || r == '\u2011' }

// joinedBefore reports that a word runs into byte i, directly or through a hyphen;
// joinedAfter, that one runs on from it.
func joinedBefore(s string, i int) bool {
	r, n := utf8.DecodeLastRuneInString(s[:i])
	if isHyphen(r) {
		return wordBefore(s, i-n)
	}
	return isWord(r)
}

func joinedAfter(s string, i int) bool {
	r, n := utf8.DecodeRuneInString(s[i:])
	if isHyphen(r) {
		return wordAt(s, i+n)
	}
	return isWord(r)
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
