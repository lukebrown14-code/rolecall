package sweep

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// blockerSpec is one default blocker: a pattern and its label.
type blockerSpec struct{ pattern, label string }

// defaultBlockerSpecs are the phrases that decide an application before the writing
// starts: near-certain rejections for a short-contract visa. Shared by the Sweep and FetchAd.
var defaultBlockerSpecs = []blockerSpec{
	{`australian citizens?(hip)?\b`, "requires Australian citizenship"},
	{
		`\b(nv1|nv2|nv-1|nv-2|agsva|negative vetting)\b|baseline clearance|security clearance`,
		"requires an AU security clearance (citizens only)",
	},
	// "PR" alone is also "PR review"/"pull request": only the capitalised abbreviation
	// next to residency wording counts.
	{
		`permanent resident|permanent residency|(?-i:\bPR\b)\s+(holders?|status|only|required|or\s+citizen)` +
			`|(citizen(ship)?|resident)\s+or\s+(?-i:PR)\b|\b(?:AU|Australian)\s+(?-i:PR)\b`,
		"asks for permanent residency",
	},
	{
		`(no|not|unable to|cannot|won't|will not)\s+(offer\s+|provide\s+)?(visa\s+)?sponsor`,
		"states sponsorship is not available",
	},
	{
		`unrestricted work(ing)? rights|full working rights without restriction`,
		"asks for unrestricted work rights (short-contract visas have a term limit)",
	},
}

// favourableSpec is one default favourable signal: a pattern and its label.
type favourableSpec struct{ pattern, label string }

// defaultFavourableSpecs are the short-contract signals.
var defaultFavourableSpecs = []favourableSpec{
	{
		`\b(3|three|6|six)[\s-]months?\s+(contract|fixed|initial|engagement|assignment|term|temporary|rolling)` +
			`|\b(contract|term|engagement|assignment)\s+(of|for)\s+(up to\s+)?(3|three|6|six)\s+months`,
		"short contract term — suits a short-contract visa",
	},
	{
		`\bcontract\b|\bfixed[\s-]term\b|\bday rate\b|\bcontractor\b`,
		"contract role — the contract-term limit is a non-issue",
	},
}

// Blocker is one compiled blocker: a label and the pattern that finds it.
type Blocker struct {
	Label string
	// Pattern is the source text, used only for the "sponsor" check that skips negation.
	Pattern string
	re      *regexp.Regexp
}

// DefaultBlockerNames are the short names of the defaults, in order: what
// drop_default_blockers lists to switch one off.
var DefaultBlockerNames = []string{"citizenship", "clearance", "residency", "sponsorship", "work_rights"}

// DefaultBlockers and DefaultFavourable are the shared lists, compiled once.
var (
	DefaultBlockers   = compileBlockers(defaultBlockerSpecs)
	DefaultFavourable = compileFavourable(defaultFavourableSpecs)
)

// spaceChars is Python's \s, for use inside an RE2 class.
const spaceChars = `\t-\r\x1c-\x20\x{85}\p{Z}`

// pythonClasses widens RE2's ASCII \s and \w to Python's, which the patterns were written
// for: a scraped ad's non-breaking space would otherwise hide a negation and report a blocker the ad waives.
var pythonClasses = strings.NewReplacer(`[\s-]`, `[`+spaceChars+`-]`, `\s`, `[`+spaceChars+`]`, `\w`, `[\p{L}\p{N}_]`)

// defaultRegexp compiles one of the default patterns, in any case.
func defaultRegexp(pattern string) *regexp.Regexp {
	return regexp.MustCompile("(?i)" + pythonClasses.Replace(pattern))
}

func compileBlockers(specs []blockerSpec) []Blocker {
	out := make([]Blocker, 0, len(specs))
	for _, s := range specs {
		out = append(out, Blocker{Label: s.label, Pattern: s.pattern, re: defaultRegexp(s.pattern)})
	}
	return out
}

// Favourable is one compiled favourable signal: a label and the pattern that finds it.
type Favourable struct {
	Label   string
	Pattern string
	re      *regexp.Regexp
}

func compileFavourable(specs []favourableSpec) []Favourable {
	out := make([]Favourable, 0, len(specs))
	for _, s := range specs {
		out = append(out, Favourable{Label: s.label, Pattern: s.pattern, re: defaultRegexp(s.pattern)})
	}
	return out
}

// The negation and equal-opportunity guards. A sentence
// that says the requirement does not apply, or that lists citizens/residents as groups
// welcomed, must not count as a blocker.
var (
	negationRe = defaultRegexp(
		`(?:\bnot|n't|\bno longer)\s+(?:be\s+)?(?:required|necessary|needed|essential|mandatory|a requirement)` +
			`|\b(?:no|without)\s+(?:\w+\s+){0,2}(?:requirement|need)\b` +
			`|\b(?:do|does|did)(?:n't|\s+not)\s+(?:need|require|have to)` +
			`|\bneed not\b|\bnot\s+need\s+to\b|\bnot\s+(?:a\s+)?(?:pre-?requisite|condition)`,
	)
	eeoRe = regexp.MustCompile(
		`(?i)\b(?:equal opportunity|encourage[sd]?|welcomes?|welcomed|diversity|diverse|inclusive|inclusion|` +
			`all applicants|regardless|indigenous|aboriginal|torres strait|underrepresented)\b`,
	)
	noWordRe   = regexp.MustCompile(`(?i)\bno\b`)
	needWordRe = regexp.MustCompile(`(?i)\b(?:required|necessary|needed)\b`)
)

// The lookless form of the negation guard's "no ... required" reach: Python allows a "."
// inside it only when the "." is not followed by whitespace, which Go's RE2 cannot say.
const noWindowReach = 40

// BlockersFor is the compiled blockers of a Workspace: the defaults, then the Owner's
// own. configured is `blockers`; dropped is `drop_default_blockers`, the names of the
// defaults to leave out. An entry with a default's label replaces that default.
func BlockersFor(configured []any, dropped []string) ([]Blocker, error) {
	for _, name := range dropped {
		if !slices.Contains(DefaultBlockerNames, name) {
			return nil, fmt.Errorf("drop_default_blockers: want a list of %s",
				strings.Join(DefaultBlockerNames, ", "))
		}
	}
	own := make([]Blocker, 0, len(configured))
	for i, item := range configured {
		blocker, err := ownBlocker(i, item)
		if err != nil {
			return nil, err
		}
		own = append(own, blocker)
	}
	replaced := make(map[string]bool, len(own))
	for _, b := range own {
		replaced[b.Label] = true
	}
	var defaults []blockerSpec
	for i, name := range DefaultBlockerNames {
		if slices.Contains(dropped, name) || replaced[defaultBlockerSpecs[i].label] {
			continue
		}
		defaults = append(defaults, defaultBlockerSpecs[i])
	}
	return append(compileBlockers(defaults), own...), nil
}

// CompileBlockers is BlockersFor as the store takes it: the Workspace's blockers as a
// matcher over an ad's text.
func CompileBlockers(configured []any, dropped []string) (store.BlockerMatcher, error) {
	blockers, err := BlockersFor(configured, dropped)
	if err != nil {
		return nil, err
	}
	return func(adText string) []string {
		// BlockerHits reads a nil list as the defaults; an emptied list matches nothing.
		if len(blockers) == 0 {
			return nil
		}
		return BlockerHits(adText, blockers)
	}, nil
}

// BlockerLabels names the blockers a Workspace applies, in the order they are checked.
func BlockerLabels(configured []any, dropped []string) ([]string, error) {
	blockers, err := BlockersFor(configured, dropped)
	labels := make([]string, len(blockers))
	for i, b := range blockers {
		labels[i] = b.Label
	}
	return labels, err
}

// ownBlocker compiles one `blockers` entry: a text, matched as whole words in any case,
// or a [pattern, label] pair whose pattern is an RE2 regular expression. Its errors name the
// entry (counted from 1, as the Owner reads the list) and never quote it: the store passes
// them to the client as they are.
func ownBlocker(index int, item any) (Blocker, error) {
	where := fmt.Sprintf("blockers entry %d", index+1)
	if s, ok := item.(string); ok {
		if text := strings.TrimSpace(s); text != "" {
			pattern := plainPattern(text)
			return Blocker{Label: text, Pattern: pattern, re: regexp.MustCompile(pattern)}, nil
		}
	}
	if pair, ok := item.([]any); ok && len(pair) == 2 {
		pattern, ok1 := pair[0].(string)
		label, ok2 := pair[1].(string)
		if ok1 && ok2 && strings.TrimSpace(pattern) != "" && strings.TrimSpace(label) != "" {
			re, err := regexp.Compile("(?i)" + pattern)
			if err != nil {
				// err quotes the pattern, so it is left out.
				return Blocker{}, fmt.Errorf("%s is not valid RE2: no lookahead, lookbehind, "+
					"backreferences, \\Z or repeat count over 1000", where)
			}
			return Blocker{Label: label, Pattern: pattern, re: re}, nil
		}
	}
	return Blocker{}, fmt.Errorf("%s: want a text or a [pattern, label] pair", where)
}

// plainPattern is a text blocker as whole words in any case, where "#" and "+" count as
// part of a word so "C" is not found inside "C#" or "C++".
func plainPattern(text string) string {
	return `(?i)(?:^|[^A-Za-z0-9])` + regexp.QuoteMeta(text) + `(?:[^A-Za-z0-9#+]|$)`
}

// BlockerHits are the labels of blockers present as real requirements: matched sentence by
// sentence, ignoring negated requirements and equal-opportunity boilerplate.
func BlockerHits(text string, blockers []Blocker) []string {
	if blockers == nil {
		blockers = DefaultBlockers
	}
	parts := sentences(text)
	var out []string
	for _, b := range blockers {
		sponsor := strings.Contains(b.Pattern, "sponsor")
		for _, part := range parts {
			if !b.re.MatchString(part) {
				continue
			}
			if !sponsor && (negationMatch(part) || eeoRe.MatchString(part)) {
				continue
			}
			out = append(out, b.Label)
			break
		}
	}
	return out
}

// negationMatch is signals.NEGATION.search, with the one lookahead alternative handled by
// a manual scan (Go's RE2 has no lookahead).
func negationMatch(s string) bool {
	return negationRe.MatchString(s) || negationNoWindow(s)
}

// negationNoWindow matches `\bno\b` up to 40 units before required/necessary/needed,
// where the units are characters, not bytes, and cannot include ";" and a "." must not be
// followed by whitespace.
func negationNoWindow(s string) bool {
	needs := needWordRe.FindAllStringIndex(s, -1)
	if len(needs) == 0 {
		return false
	}
	nos := noWordRe.FindAllStringIndex(s, -1)
	if len(nos) == 0 {
		return false
	}
	next := 0
	for _, need := range needs {
		for next+1 < len(nos) && nos[next+1][1] <= need[0] {
			next++
		}
		if next >= len(nos) || nos[next][1] > need[0] {
			continue
		}
		start := nos[next][1]
		if utf8.RuneCountInString(s[start:need[0]]) > noWindowReach {
			continue
		}
		if windowOK(s, start, need[0]) {
			return true
		}
	}
	return false
}

// windowOK reports whether s[start:end] holds no ";" and no "." followed by whitespace.
func windowOK(s string, start, end int) bool {
	for j := start; j < end; j++ {
		switch s[j] {
		case ';':
			return false
		case '.':
			if j+1 < len(s) && isSpaceRune(rune(s[j+1])) {
				return false
			}
		}
	}
	return true
}

// Signal is one (label, kind) pair a sweep scan found.
type Signal struct {
	Label string
	Kind  string
}

// SignalBlocker and SignalFavourable are the two Signal kinds.
const (
	SignalBlocker    = "BLOCKER"
	SignalFavourable = "favourable"
)

// Scan reports the visa and clearance signals in text: the blockers
// first, then only the favourable patterns specific enough to survive a full-page scrape.
func Scan(text string, blockers []Blocker, favourable []Favourable) []Signal {
	hits := make([]Signal, 0)
	for _, label := range BlockerHits(text, blockers) {
		hits = append(hits, Signal{Label: label, Kind: SignalBlocker})
	}
	for _, f := range favourable {
		if !strings.Contains(f.Pattern, "month") {
			continue // skip the generic contract/day-rate catch-all
		}
		if f.re.MatchString(text) {
			hits = append(hits, Signal{Label: f.Label, Kind: SignalFavourable})
		}
	}
	return hits
}

// sentences splits text at sentence ends and newlines, as signals._sentences does:
// whitespace after ".", "!" or "?" is a break, and so is a run of newlines.
func sentences(text string) []string {
	runes := []rune(text)
	var out []string
	var cur strings.Builder
	for i := 0; i < len(runes); {
		if isSpaceRune(runes[i]) && i > 0 && isSentenceEnd(runes[i-1]) {
			j := i
			for j < len(runes) && isSpaceRune(runes[j]) {
				j++
			}
			out = append(out, cur.String())
			cur.Reset()
			i = j
			continue
		}
		if runes[i] == '\n' {
			j := i
			for j < len(runes) && runes[j] == '\n' {
				j++
			}
			out = append(out, cur.String())
			cur.Reset()
			i = j
			continue
		}
		cur.WriteRune(runes[i])
		i++
	}
	out = append(out, cur.String())
	kept := out[:0]
	for _, s := range out {
		if strings.TrimSpace(s) != "" {
			kept = append(kept, s)
		}
	}
	return kept
}

func isSentenceEnd(r rune) bool { return r == '.' || r == '!' || r == '?' }

func isSpaceRune(r rune) bool { return unicode.IsSpace(r) }
