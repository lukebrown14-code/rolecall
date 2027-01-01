package documents

// The fact gate: nothing goes in a document that is not in the Profile.

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const notAvailableTitle = "Facts that are NOT available"

// extraForbidden are terms the NOT-available bullets imply but do not spell out.
var extraForbidden = []string{"certification", "incident response", "threat detection", "security operations"}

func (g Gates) checkFacts(name, text string, letter bool, company string, extra []string) (string, error) {
	errs := append(extra, g.factErrors(text, letter, company)...)
	if len(errs) > 0 {
		return "", errors.New("\n  " + name + " fails the fact gate:\n    - " +
			strings.Join(errs, "\n    - ") +
			"\n  Facts come only from profile/. Cut the line or add the fact to the profile.")
	}
	return "        facts: ok", nil
}

// FactErrors is every reason a Resume's or Cover letter's text breaks the fact rules,
// without the other gates, as a drift check reads a Document; none means it is clean.
// company is the employer of a letter, whose name's own digits are not claims; resumes
// pass "".
func (g Gates) FactErrors(text string, letter bool, company string) []string {
	return g.factErrors(universalNewlines(text), letter, company)
}

// factErrors is every reason the text breaks the fact rules. company is the employer
// a letter is to: its own digits ("4-Sight") are part of the name, not a claim.
func (g Gates) factErrors(text string, letter bool, company string) []string {
	profile := store.WithoutExperienceKeeps(universalNewlines(g.Profile.Master))
	errs := numberErrors(text, profile+"\n"+universalNewlines(g.Profile.Projects)+"\n"+universalNewlines(g.Profile.Evidence), letter, company)
	for _, term := range notAvailableTerms(profile) {
		haystack, starts := findTerm(text, term)
		disclaimedTo := 0 // the end of the last sentence judged, so each is read once
		for _, at := range starts {
			if at < disclaimedTo {
				continue
			}
			if letter {
				var ok bool
				if ok, disclaimedTo = disclaimed(haystack, at); ok {
					continue // the letter owning a gap, or quoting the ad, is not a claim
				}
			}
			errs = append(errs, "'"+term+"' is on the profile's 'Facts that are NOT available' list")
			break
		}
	}
	for _, found := range placeholders(text) {
		errs = append(errs, "placeholder left in the text: "+repr(strip(found)))
	}
	if !letter {
		for _, found := range visaWords.FindAllString(text, -1) {
			errs = append(errs, "visa wording on a resume: "+repr(found))
		}
		errs = append(errs, experienceHeadingErrors(text, profile)...)
	}
	return errs
}

// --- numbers --------------------------------------------------------------------

var numberPattern = regexp.MustCompile(`\p{Nd}[\p{Nd},]*(?:\.\p{Nd}+)?\+?%?`)

// numberErrors is the numbers the text claims and the register has not. The employer's
// own digits ("4-Sight") are the name, not a claim, but only where the name is written.
func numberErrors(text, facts string, letter bool, company string) []string {
	if letter {
		text = dropSubjectLine(text)
	}
	allowed, cores := map[string]bool{}, map[string]bool{}
	for _, t := range numericTokens(dropAddresses(facts), nil) {
		allowed[t] = true
		cores[strings.TrimRight(t, "%+")] = true
	}
	// Addresses go first, while the text has its case. Folding then changes no digit.
	text = foldName(dropAddresses(text))
	// A name with no letter in it cannot be told from a figure, so it exempts nothing.
	var exempt [][2]int
	if strings.IndexFunc(employerStem(company), unicode.IsLetter) >= 0 {
		exempt = employerMentions(text, company)
	}
	var errs []string
	seen := map[string]bool{}
	for _, t := range numericTokens(text, exempt) {
		if seen[t] {
			continue
		}
		seen[t] = true
		if allowed[t] || (!strings.HasSuffix(t, "%") && cores[t]) || allowed[strings.TrimRight(t, "+")] {
			continue
		}
		errs = append(errs, "number "+repr(t)+" is not in the metrics register or the experience facts")
	}
	return errs
}

// dropSubjectLine empties the letter's "Company -- Role (Ref 1234)" line, whose number
// is the ad's own reference: the first line that is not the salutation, a heading or a
// quote and that ends in brackets holding a digit.
func dropSubjectLine(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line == "" || strings.HasPrefix(line, "Dear") || line[0] == '#' || line[0] == '>' {
			continue
		}
		rest, closed := strings.CutSuffix(rstrip(line), ")")
		if !closed || rest == "" {
			continue
		}
		rest = rest[runeLen(rest, 0):]
		if open := strings.IndexByte(rest, '('); open >= 0 && strings.IndexFunc(rest[open:], unicode.IsDigit) >= 0 {
			lines[i] = ""
			break
		}
	}
	return strings.Join(lines, "\n")
}

// numericTokens is the numbers in text, which has had its links and addresses dropped,
// leaving out those wholly inside one of the exempt spans.
func numericTokens(text string, exempt [][2]int) []string {
	var tokens []string
	for _, at := range numberPattern.FindAllStringIndex(text, -1) {
		t := strings.TrimRight(text[at[0]:at[1]], ",.")
		end := at[0] + len(t)
		if !slices.ContainsFunc(exempt, func(span [2]int) bool { return span[0] <= at[0] && end <= span[1] }) {
			tokens = append(tokens, t)
		}
	}
	return tokens
}

// dropAddresses replaces each URL, email address and bare domain with a space: Python's
// `https?://\S+|\b[\w.+-]+@[\w.-]+\b|\b\S+\.(?:dev|com|io|au)\b`. Its time grows with
// the length of text alone: a Document can be one long unbroken run.
func dropAddresses(text string) string {
	var b strings.Builder
	s := addressScan{text: text}
	copied := 0
	for i := 0; i < len(text); {
		end := s.addressEnd(i)
		if end < 0 {
			i += runeLen(text, i)
			continue
		}
		b.WriteString(text[copied:i])
		b.WriteByte(' ')
		i, copied = end, end
	}
	b.WriteString(text[copied:])
	return b.String()
}

// addressScan looks for addresses in text, at positions that only go up. What it finds
// about a run of characters holds for every position in the run, so it keeps the last run
// of each sort instead of reading it again from each character.
type addressScan struct {
	text string
	// wordsEnd ends the last run of non-space characters looked at. domainDot is where the
	// last domain ending in the run has its dot, and domainStop where that ending stops;
	// domainDot is -1 when the run holds none.
	wordsEnd, domainDot, domainStop int
	// localEnd ends the last run of characters that can precede an "@", and emailStop is
	// where an address with its "@" there ends, or -1.
	localEnd, emailStop int
}

func notSpace(r rune) bool { return !isSpace(r) }

// addressEnd is where the address starting at i ends, or -1 when none starts there.
func (s *addressScan) addressEnd(i int) int {
	for _, scheme := range []string{"http://", "https://"} {
		if strings.HasPrefix(s.text[i:], scheme) {
			if end := runEnd(s.text, i+len(scheme), notSpace); end > i+len(scheme) {
				return end
			}
		}
	}
	if !atBoundary(s.text, i) {
		return -1
	}
	if end := s.emailEnd(i); end >= 0 {
		return end
	}
	return s.domainEnd(i)
}

func (s *addressScan) emailEnd(i int) int {
	if i >= s.localEnd {
		s.localEnd = runEnd(s.text, i, func(r rune) bool { return isWord(r) || r == '.' || r == '+' || r == '-' })
		s.emailStop = emailStop(s.text, s.localEnd)
	}
	if i == s.localEnd {
		return -1
	}
	return s.emailStop
}

// emailStop is the end of the longest domain after the "@" at at that stops at a word
// boundary, or -1.
func emailStop(text string, at int) int {
	if !strings.HasPrefix(text[at:], "@") {
		return -1
	}
	domain := func(r rune) bool { return isWord(r) || r == '.' || r == '-' }
	for end := runEnd(text, at+1, domain); end > at+1; end-- {
		if atBoundary(text, end) {
			return end
		}
	}
	return -1
}

// domainEnd is the end of the last ".dev", ".com", ".io" or ".au" after i, in the run of
// non-space characters i is in, that stops at a word boundary.
func (s *addressScan) domainEnd(i int) int {
	if i >= s.wordsEnd {
		s.wordsEnd = runEnd(s.text, i, notSpace)
		s.domainDot, s.domainStop = lastDomain(s.text, i, s.wordsEnd)
	}
	if s.domainDot > i {
		return s.domainStop
	}
	return -1
}

// lastDomain finds the last domain ending in text[start:end]: its dot and where it stops.
func lastDomain(text string, start, end int) (dot, stop int) {
	for at := strings.LastIndexByte(text[start:end], '.'); at >= 0; at = strings.LastIndexByte(text[start:start+at], '.') {
		dot = start + at
		for _, tld := range []string{"dev", "com", "io", "au"} {
			stop = dot + 1 + len(tld)
			if strings.HasPrefix(text[dot+1:], tld) && atBoundary(text, stop) {
				return dot, stop
			}
		}
	}
	return -1, -1
}

// --- facts that are not available -------------------------------------------------

var (
	notAvailableHeading = regexp.MustCompile(`(?m)^## ` + notAvailableTitle)
	bulletNo            = regexp.MustCompile(`^` + space + `*-` + space + `*No` + space + `+`)
	bracketed           = regexp.MustCompile(`\(.*?\)`)
	asciiWordPattern    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+#]*`)
	experienceSuffix    = regexp.MustCompile(space + `+experience$`)
)

// The shortest all-capitals word, and capitalised word, a bullet forbids by itself.
const (
	minAcronym = 3
	minProper  = 4
)

// notAvailableTerms is the terms to search for, from the Profile's NOT-available bullets.
func notAvailableTerms(profile string) []string {
	body, _, ok := sectionBody(profile, notAvailableHeading, false, "\n## ", "\n---")
	if !ok {
		return slices.Clone(extraForbidden)
	}
	var terms []string
	for _, line := range splitLines(body) {
		if !strings.HasPrefix(lstrip(line), "-") {
			continue
		}
		phrase := strip(bracketed.ReplaceAllString(bulletNo.ReplaceAllString(line, ""), ""))
		var named []string
		for _, w := range asciiWordPattern.FindAllString(phrase, -1) {
			if (isUpper(w) && len(w) >= minAcronym) || (isUpper(w[:1]) && len(w) >= minProper) {
				named = append(named, w)
			}
		}
		if len(named) == 0 {
			named = []string{experienceSuffix.ReplaceAllString(phrase, "")}
		}
		terms = append(terms, named...)
	}
	return unique(append(terms, extraForbidden...))
}

// unique keeps the first of each value, in order.
func unique(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

var termBreak = regexp.MustCompile(`[` + spaceChars + `\-]+`)

// findTerm finds the whole-word matches of term, its words split by any mix of spaces
// and hyphens. A term in capitals keeps its case. The starts index into haystack, which
// is text or its folded form.
func findTerm(text, term string) (haystack string, starts []int) {
	exact := isUpper(term)
	if !exact {
		text = fold(text)
	}
	var parts []string
	for _, p := range termBreak.Split(strip(term), -1) {
		if p == "" {
			continue
		}
		if !exact {
			p = fold(p)
		}
		parts = append(parts, regexp.QuoteMeta(p))
	}
	pattern := regexp.MustCompile(strings.Join(parts, termBreak.String()))
	for from := 0; from <= len(text); {
		at := pattern.FindStringIndex(text[from:])
		if at == nil {
			break
		}
		start, end := from+at[0], from+at[1]
		if !standsAlone(text, start, end) {
			from = start + runeLen(text, start)
			continue
		}
		starts = append(starts, start)
		from = end
		if end == start { // an empty term matches between characters
			from = start + runeLen(text, start)
		}
	}
	return text, starts
}

// sentenceEnds bound the sentence a term sits in.
const sentenceEnds = ".!?\n"

// disclaimers negate a term or attribute it to the ad. Python's patterns have \b on the
// sides marked open: false.
var disclaimers = []struct {
	words               string
	openStart, openStop bool
}{
	{words: "no"}, {words: "not"}, {words: "n't", openStart: true}, {words: "without"},
	{words: "never"}, {words: "gap"}, {words: "gaps"}, {words: "the ad"}, {words: "your ad"},
	{words: "the role"}, {words: "you ask", openStop: true}, {words: "you want", openStop: true},
	{words: "you need", openStop: true},
}

// disclaimed reports that the sentence around pos negates the term or quotes the ad, and
// where the sentence ends.
func disclaimed(text string, pos int) (ok bool, end int) {
	start := strings.LastIndexAny(text[:pos], sentenceEnds) + 1
	end = len(text)
	if i := strings.IndexAny(text[pos:], sentenceEnds); i >= 0 {
		end = pos + i
	}
	sentence := fold(text[start:end])
	for _, d := range disclaimers {
		words := fold(d.words)
		for from := 0; ; {
			i := strings.Index(sentence[from:], words)
			if i < 0 {
				break
			}
			at := from + i
			if (d.openStart || !wordBefore(sentence, at)) && (d.openStop || !wordAt(sentence, at+len(words))) {
				return true, end
			}
			from = at + 1
		}
	}
	return false, end
}

// --- placeholders and visa wording -------------------------------------------------

// anyI is the letter i under Python's re.IGNORECASE, which also takes İ and ı.
const anyI = `[i\x{130}\x{131}]`

var visaWords = regexp.MustCompile(`(?i)subclass|work` + anyI + `ng hol` + anyI + `day`)

// placeholderForms are text left unfilled. wordStart and wordEnd are Python's \b, and
// notLink its (?!\() after a bracket.
var placeholderForms = []struct {
	pattern            string
	wordStart, wordEnd bool
	notLink            bool
}{
	{pattern: `TODO`, wordStart: true, wordEnd: true},
	{pattern: `TBD`, wordStart: true, wordEnd: true},
	{pattern: `F` + anyI + `XME`, wordStart: true, wordEnd: true},
	{pattern: `XXX+`, wordStart: true, wordEnd: true},
	{pattern: `lorem ` + anyI + `psum`},
	{pattern: `\[[^\]\n]{0,40}\]`, notLink: true},
	{pattern: `\{\{`},
	{pattern: `<[A-Z\x{130}\x{131}][A-Za-z\x{130}\x{131} ]{1,30}>`},
	{pattern: `(?:Company|Employer|Role|H` + anyI + `r` + anyI + `ng Manager) Name`, wordStart: true, wordEnd: true},
}

var (
	anyPlaceholder      *regexp.Regexp
	anchoredPlaceholder []*regexp.Regexp
)

func init() {
	var all []string
	for _, form := range placeholderForms {
		// This one only finds where a form may start, so it need not read a repeat to its end.
		all = append(all, strings.TrimSuffix(form.pattern, "+"))
		anchoredPlaceholder = append(anchoredPlaceholder, regexp.MustCompile(`(?i)^(?:`+form.pattern+`)`))
	}
	anyPlaceholder = regexp.MustCompile(`(?i)` + strings.Join(all, "|"))
}

// placeholders is each placeholder left in text, in order.
func placeholders(text string) []string {
	var found []string
	for from := 0; from < len(text); {
		at := anyPlaceholder.FindStringIndex(text[from:])
		if at == nil {
			break
		}
		start := from + at[0]
		if end := placeholderEnd(text, start); end >= 0 {
			found = append(found, text[start:end])
			from = end
			continue
		}
		from = start + runeLen(text, start)
	}
	return found
}

func placeholderEnd(text string, start int) int {
	for i, form := range placeholderForms {
		// Checked first, so a long run that is no placeholder is read once, not from each letter.
		if form.wordStart && !atBoundary(text, start) {
			continue
		}
		m := anchoredPlaceholder[i].FindString(text[start:])
		end := start + len(m)
		if m == "" || (form.wordEnd && !atBoundary(text, end)) ||
			(form.notLink && strings.HasPrefix(text[end:], "(")) {
			continue
		}
		return end
	}
	return -1
}

// --- experience headings: employers, titles and dates -------------------------------

var (
	experienceHeading   = regexp.MustCompile(`(?m)^## Experience`)
	professionalHeading = regexp.MustCompile(`(?m)^## Professional Experience`)
	entryHeading        = regexp.MustCompile(`(?m)^### `)
	roleHeading         = regexp.MustCompile(`(?m)^### (.+)$`)
	datesField          = regexp.MustCompile(`\*\*Dates:\*\*` + space + `*(.+)`)
	longDashBreak       = regexp.MustCompile(space + `+—` + space + `+`)
	dashWithSpace       = regexp.MustCompile(space + `*[–—-]` + space + `*`)
)

// role is one `###` entry of the Profile's Experience: its employer, dates and text.
type role struct{ employer, dates, block string }

// profileRoles reads the Experience section, which must have a section after it.
func profileRoles(profile string) []role {
	body, _, _ := sectionBody(profile, experienceHeading, true, "\n## ")
	var roles []role
	for _, block := range entryHeading.Split(body, -1)[1:] {
		head, rest, _ := strings.Cut(block, "\n")
		r := role{employer: strip(longDashBreak.Split(head, -1)[0]), block: block}
		if d := datesField.FindStringSubmatch(rest); d != nil {
			r.dates = strip(d[1])
		}
		roles = append(roles, r)
	}
	return roles
}

var isoExperienceMonth = regexp.MustCompile(`\b[0-9]{4}-(?:0[1-9]|1[0-2])\b`)

var longExperienceMonth = regexp.MustCompile(`(?i)\b(Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|Jun(?:e)?|Jul(?:y)?|Aug(?:ust)?|Sep(?:t(?:ember)?)?|Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?)(\s+[0-9]{4})\b`)

func normalDates(s string) string {
	s = isoExperienceMonth.ReplaceAllStringFunc(s, func(value string) string {
		month, _ := time.Parse("2006-01", value)
		return month.Format("Jan 2006")
	})
	s = longExperienceMonth.ReplaceAllStringFunc(s, func(value string) string {
		fields := strings.Fields(value)
		return fields[0][:len("Jan")] + " " + fields[1]
	})
	return dashWithSpace.ReplaceAllString(spaceRun.ReplaceAllString(lower(strip(s)), " "), "-")
}

// experienceHeadingErrors holds each `### Title — Employer | Dates` of the resume to the
// Profile's employers, dates and approved titles.
func experienceHeadingErrors(text, profile string) []string {
	body, _, ok := sectionBody(text, professionalHeading, false, "\n## ")
	roles := profileRoles(profile)
	if !ok || len(roles) == 0 {
		return nil
	}
	var errs []string
	for _, m := range roleHeading.FindAllStringSubmatch(body, -1) {
		heading := m[1]
		left, dates, _ := strings.Cut(heading, " | ")
		i := slices.IndexFunc(roles, func(r role) bool {
			_, starts := findTerm(left, r.employer)
			return len(starts) > 0
		})
		if i < 0 {
			errs = append(errs, "employer not in the profile: "+repr(heading))
			continue
		}
		hit := roles[i]
		if dates != "" && hit.dates != "" && normalDates(dates) != normalDates(hit.dates) {
			errs = append(errs, fmt.Sprintf("dates %s for %s differ from the profile's %s",
				repr(dates), hit.employer, repr(hit.dates)))
		}
		title := strip(longDashBreak.Split(left, -1)[0])
		if !strings.Contains(lower(hit.block), lower(title)) {
			errs = append(errs, "job title "+repr(title)+" is not an approved title for "+hit.employer)
		}
	}
	return errs
}
