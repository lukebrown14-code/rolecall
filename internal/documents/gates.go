// Package documents is the Build: it turns an Application's Documents, or a CV, into PDFs
// with pandoc and typst (Builder). The gates are the hard checks a Resume, Cover letter
// or CV must pass before its PDF is made, and the checks on the text of the PDF
// afterwards; they are pure functions of the text passed in.
//
// A failure's error text and each note carry their own leading layout, as the Owner's
// Harness sees them.
package documents

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Limits are the numeric gates workspace.json can set.
type Limits struct {
	LetterMaxWords, LetterMinWords int
	KeySkillsMin, KeySkillsMax     int
}

// LimitsFrom takes the gates from a Workspace's settings, which hold the defaults for
// the ones workspace.json leaves out.
func LimitsFrom(ws store.WorkspaceSettings) Limits {
	return Limits{
		LetterMaxWords: ws.LetterWordCap, LetterMinWords: ws.LetterWordMin,
		KeySkillsMin: ws.KeySkillsMin, KeySkillsMax: ws.KeySkillsMax,
	}
}

// Gates is what the document gates check a document against.
type Gates struct {
	Profile Profile
	Limits  Limits
	// Style is the text of plugin/styles/au.md, which lists the banned letter phrases.
	// Empty means the built-in list.
	Style string
}

// The document names the failure messages use.
const (
	resumeName = "resume.md"
	letterName = "cover-letter.md"
)

// CheckResume runs the gates on an Application's resume.md, in the Build's order: Key
// Skills, then facts, with the headline checked against the Profile and the JD's text.
// The notes are the gates passed, up to the first failure.
func (g Gates) CheckResume(text, headline, jd string) (notes []string, err error) {
	text = universalNewlines(text)
	return g.resume(resumeName, text, g.Profile.headlineErrors(headline, universalNewlines(jd)))
}

// CheckCV runs the gates that need no JD on a CV; name is its path, as "cv/general.md".
func (g Gates) CheckCV(name, text string) (notes []string, err error) {
	return g.resume(name, universalNewlines(text), nil)
}

func (g Gates) resume(name, text string, extra []string) ([]string, error) {
	skills, err := g.checkKeySkills(name, text)
	if err != nil {
		return nil, err
	}
	facts, err := g.checkFacts(name, text, false, "", extra)
	if err != nil {
		return []string{skills}, err
	}
	return []string{skills, facts}, nil
}

// CheckLetter runs the gates on cover-letter.md, in the Build's order: word limits,
// letter content, facts. company is the employer as the record saves it: the letter
// check folds case and matches the name whole, and the error shows it as saved. The
// notes are the gates passed, up to the first failure; a letter under the minimum words
// passes with a WARNING note.
func (g Gates) CheckLetter(text, company string) (notes []string, err error) {
	text = universalNewlines(text)
	length, err := g.checkLetterLength(text)
	if err != nil {
		return nil, err
	}
	notes = []string{length}
	content, err := g.checkLetterContent(text, company)
	if err != nil {
		return notes, err
	}
	notes = append(notes, content)
	facts, err := g.checkFacts(letterName, text, true, company, nil)
	if err != nil {
		return notes, err
	}
	return append(notes, facts), nil
}

// CheckLetterPresent requires a letter unless the Application is Resume only.
func CheckLetterPresent(letter string, resumeOnly bool) error {
	if strip(letter) != "" || resumeOnly {
		return nil
	}
	return errors.New("\nGate: cover-letter.md is empty. Write cover-letter.md, attach a current PDF," +
		" or confirm that the Cover letter can be omitted.")
}

// --- word limits ----------------------------------------------------------------

var (
	headingLine = regexp.MustCompile(`(?m)^#.*$`)
	quoteLine   = regexp.MustCompile(`(?m)^>.*$`)
	inlineMark  = regexp.MustCompile("[*_`#>|-]")
)

// letterWordCount counts the words of the letter's body. The practical note counts: the
// reader receives it.
func letterWordCount(text string) int {
	text = headingLine.ReplaceAllString(text, "")
	text = quoteLine.ReplaceAllString(text, "")
	return len(fields(inlineMark.ReplaceAllString(text, " ")))
}

func (g Gates) checkLetterLength(text string) (string, error) {
	n, most, least := letterWordCount(text), g.Limits.LetterMaxWords, g.Limits.LetterMinWords
	if n > most {
		return "", fmt.Errorf("\n  cover-letter.md is %d words. The hard cap is %d"+
			" (letterWordCap in workspace.json).\n  Cut %d words and build again.", n, most, n-most)
	}
	if n < least {
		return fmt.Sprintf("        WARNING: %d words, under the %d-word guide.", n, least), nil
	}
	return fmt.Sprintf("        length: %d words (cap %d)", n, most), nil
}

// --- Key Skills ------------------------------------------------------------------

var keySkillsHeading = regexp.MustCompile(`(?m)^## Key Skills`)

// KeySkills is the keywords of the resume's `## Key Skills` block, and whether it has one.
func KeySkills(markdown string) ([]string, bool) {
	keywords, _, ok := keySkills(universalNewlines(markdown))
	return keywords, ok
}

// keySkills also reports where the block ends, the evidence being what follows it.
func keySkills(text string) (keywords []string, end int, ok bool) {
	body, end, ok := sectionBody(text, keySkillsHeading, false, "\n## ")
	if !ok {
		return nil, 0, false
	}
	for _, k := range strings.Split(strings.ReplaceAll(body, "\n", " "), ",") {
		if k = strip(k); k != "" {
			keywords = append(keywords, k)
		}
	}
	return keywords, end, true
}

// checkKeySkills holds the block to its size and to evidence. It is the most
// ATS-visible part of the resume and so the easiest place to overclaim by accident.
func (g Gates) checkKeySkills(name, text string) (string, error) {
	keywords, end, ok := keySkills(text)
	if !ok {
		return "", fmt.Errorf("\n  %s has no '## Key Skills' block. AU resumes need one under the"+
			" summary (8-12 keywords in the ad's wording).", name)
	}
	n, least, most := len(keywords), g.Limits.KeySkillsMin, g.Limits.KeySkillsMax
	if n < least || n > most {
		return "", fmt.Errorf("\n  Key Skills has %d keywords; the range is %d-%d (plugin/styles/au.md).", n, least, most)
	}
	body := text[end:]
	// The gap list names skills the Owner does NOT have, so it is no evidence.
	pool, _, _ := strings.Cut(universalNewlines(g.Profile.Master), "\n## "+notAvailableTitle)
	var orphans []string
	for _, k := range keywords {
		if !containsKeyword(body, k) && !containsKeyword(pool, k) {
			orphans = append(orphans, k)
		}
	}
	if len(orphans) > 0 {
		return "", errors.New("\n  Key Skills keywords with no evidence below them or in the profile:\n    " +
			strings.Join(orphans, "\n    ") +
			"\n  Every keyword in that block must be backed. Cut them or evidence them.")
	}
	return fmt.Sprintf("        key skills: %d keywords, all evidenced", n), nil
}

// caseSensitiveLength is the longest keyword matched with its case, so "Go" is not "go".
const caseSensitiveLength = 3

// containsKeyword is a whole-word match: "Go" is not in "going", nor "Java" in
// "JavaScript".
func containsKeyword(text, keyword string) bool {
	if len([]rune(keyword)) > caseSensitiveLength {
		text, keyword = fold(text), fold(keyword)
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], keyword)
		if i < 0 {
			return false
		}
		at := from + i
		if standsAlone(text, at, at+len(keyword)) {
			return true
		}
		from = at + runeLen(text, at)
	}
	return false
}

// standsAlone reports that no ASCII letter or digit touches text[start:end].
func standsAlone(text string, start, end int) bool {
	return (start == 0 || !asciiAlnum(text[start-1])) && (end == len(text) || !asciiAlnum(text[end]))
}

func asciiAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}
