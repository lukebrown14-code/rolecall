package build

// The fact gate: nothing goes in a document that is not in the Profile.

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const notAvailableTitle = "Facts that are NOT available"

// extraForbidden are terms the NOT-available bullets imply but do not spell out.
var extraForbidden = []string{"certification", "incident response", "threat detection", "security operations"}

func (g Gates) checkFacts(name, text string, letter bool, extra []string) (string, error) {
	errs := append(extra, g.factErrors(text, letter)...)
	if len(errs) > 0 {
		return "", errors.New("\n  " + name + " fails the fact gate:\n    - " +
			strings.Join(errs, "\n    - ") +
			"\n  Facts come only from profile/. Cut the line or add the fact to the profile.")
	}
	return "        facts: ok", nil
}

// FactErrors is every reason a Resume's or Cover letter's text breaks the fact rules,
// without the other gates, as a drift check reads a Document; none means it is clean.
func (g Gates) FactErrors(text string, letter bool) []string {
	return g.factErrors(universalNewlines(text), letter)
}

// factErrors is every reason the text breaks the fact rules.
func (g Gates) factErrors(text string, letter bool) []string {
	profile := universalNewlines(g.Profile.Master)
	errs := numberErrors(text, profile+"\n"+universalNewlines(g.Profile.Projects), letter)
	for _, term := range notAvailableTerms(profile) {
		haystack, starts := findTerm(text, term)
		for _, at := range starts {
			if letter && disclaimed(haystack, at) {
				continue // the letter owning a gap, or quoting the ad, is not a claim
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

func numberErrors(text, facts string, letter bool) []string {
	if letter {
		text = dropSubjectLine(text)
	}
	allowed, cores := map[string]bool{}, map[string]bool{}
	for _, t := range numericTokens(facts) {
		allowed[t] = true
		cores[strings.TrimRight(t, "%+")] = true
	}
	var errs []string
	seen := map[string]bool{}
	for _, t := range numericTokens(text) {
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

// numericTokens is the numbers in text, those inside links and addresses aside.
func numericTokens(text string) []string {
	tokens := numberPattern.FindAllString(dropAddresses(text), -1)
	for i, t := range tokens {
		tokens[i] = strings.TrimRight(t, ",.")
	}
	return tokens
}

// dropAddresses replaces each URL, email address and bare domain with a space: Python's
// `https?://\S+|\b[\w.+-]+@[\w.-]+\b|\b\S+\.(?:dev|com|io|au)\b`.
func dropAddresses(text string) string {
	var b strings.Builder
	copied := 0
	for i := 0; i < len(text); {
		end := addressEnd(text, i)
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

// addressEnd is where the address starting at i ends, or -1 when none starts there.
func addressEnd(text string, i int) int {
	notSpace := func(r rune) bool { return !isSpace(r) }
	for _, scheme := range []string{"http://", "https://"} {
		if strings.HasPrefix(text[i:], scheme) {
			if end := runEnd(text, i+len(scheme), notSpace); end > i+len(scheme) {
				return end
			}
		}
	}
	if !atBoundary(text, i) {
		return -1
	}
	if end := emailEnd(text, i); end >= 0 {
		return end
	}
	return domainEnd(text, i, runEnd(text, i, notSpace))
}

func emailEnd(text string, i int) int {
	local := func(r rune) bool { return isWord(r) || r == '.' || r == '+' || r == '-' }
	domain := func(r rune) bool { return isWord(r) || r == '.' || r == '-' }
	at := runEnd(text, i, local)
	if at == i || !strings.HasPrefix(text[at:], "@") {
		return -1
	}
	// The longest domain that stops at a word boundary.
	for end := runEnd(text, at+1, domain); end > at+1; end-- {
		if atBoundary(text, end) {
			return end
		}
	}
	return -1
}

// domainEnd is the end of the last ".dev", ".com", ".io" or ".au" in text[i:limit]
// that stops at a word boundary.
func domainEnd(text string, i, limit int) int {
	for dot := strings.LastIndexByte(text[i:limit], '.'); dot > 0; dot = strings.LastIndexByte(text[i:i+dot], '.') {
		for _, tld := range []string{"dev", "com", "io", "au"} {
			end := i + dot + 1 + len(tld)
			if strings.HasPrefix(text[i+dot+1:], tld) && atBoundary(text, end) {
				return end
			}
		}
	}
	return -1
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

// disclaimed reports that the sentence around pos negates the term or quotes the ad.
func disclaimed(text string, pos int) bool {
	start := strings.LastIndexAny(text[:pos], sentenceEnds) + 1
	end := len(text)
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
				return true
			}
			from = at + 1
		}
	}
	return false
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
		all = append(all, form.pattern)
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
		m := anchoredPlaceholder[i].FindString(text[start:])
		end := start + len(m)
		if m == "" || (form.wordStart && !atBoundary(text, start)) || (form.wordEnd && !atBoundary(text, end)) ||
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

func normalDates(s string) string {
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
