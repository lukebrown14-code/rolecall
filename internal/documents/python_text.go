package documents

// The gates were first written in Python, and their verdicts depend on how Python reads
// text. This file holds those differences from Go, so the gates can say what they mean.
// Every gate input passes through universalNewlines first, as Python's read_text does.

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// spaceChars is Python's \s, for use inside an RE2 class. RE2's own \s is ASCII and
// leaves out the vertical tab.
const spaceChars = `\t-\r\x1c-\x20\x{85}\p{Z}`

// space is Python's \s as a whole class.
const space = `[` + spaceChars + `]`

var (
	spaceRun     = regexp.MustCompile(space + `+`)
	newlineForms = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	// upperSpecials are the Latin letters whose Python upper() is more than one letter,
	// which unicode.ToUpper leaves alone. "Weiß" must still match "WEISS".
	upperSpecials = strings.NewReplacer("ß", "SS", "ﬀ", "FF", "ﬁ", "FI", "ﬂ", "FL", "ﬃ", "FFI",
		"ﬄ", "FFL", "ﬅ", "ST", "ﬆ", "ST", "ŉ", "ʼN", "ǰ", "J̌")
)

func universalNewlines(s string) string { return newlineForms.Replace(s) }

// isSpace is str.isspace: unicode.IsSpace and the four ASCII separators.
func isSpace(r rune) bool { return unicode.IsSpace(r) || (r >= '\x1c' && r <= '\x1f') }

func strip(s string) string  { return strings.TrimFunc(s, isSpace) }
func rstrip(s string) string { return strings.TrimRightFunc(s, isSpace) }
func lstrip(s string) string { return strings.TrimLeftFunc(s, isSpace) }

// fields is str.split with no argument.
func fields(s string) []string { return strings.FieldsFunc(s, isSpace) }

// splitLines is str.splitlines: more line breaks than "\n", the form feed pdftotext
// puts between pages among them, and no empty last line.
func splitLines(s string) []string {
	var lines []string
	start := 0
	for i, r := range s {
		switch r {
		case '\n', '\v', '\f', '\r', '\x1c', '\x1d', '\x1e', '\u0085', '\u2028', '\u2029':
			if i < start { // the "\n" of a "\r\n"
				continue
			}
			lines = append(lines, s[start:i])
			start = i + utf8.RuneLen(r)
			if r == '\r' && strings.HasPrefix(s[start:], "\n") {
				start++
			}
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// lower is str.lower. İ is the one letter whose lower case is two runes. Python also
// writes a word-final Σ as ς; that is left out, as the gates only compare the result.
func lower(s string) string { return strings.ToLower(strings.ReplaceAll(s, "İ", "i̇")) }

func upper(s string) string { return strings.ToUpper(upperSpecials.Replace(s)) }

// isUpper is str.isupper: some cased letter, and none lower or title case.
func isUpper(s string) bool {
	cased := false
	for _, r := range s {
		if unicode.In(r, unicode.Lower, unicode.Other_Lowercase, unicode.Title) {
			return false
		}
		cased = cased || unicode.In(r, unicode.Upper, unicode.Other_Uppercase)
	}
	return cased
}

// fold maps text to one case, rune for rune, so two strings Python's re.IGNORECASE
// would match become equal. It also turns the four non-ASCII letters that flag counts
// as A-Z (İ ı ſ and the Kelvin sign) into ASCII.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 'İ' || r == 'ı' {
			return 'I'
		}
		least := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			least = min(least, next)
		}
		return least
	}, s)
}

// isWord is Python's \w. RE2's \w and \b know only ASCII.
func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// wordAt reports whether a word rune starts at byte i; wordBefore, whether one ends there.
func wordAt(s string, i int) bool {
	r, n := utf8.DecodeRuneInString(s[i:])
	return n > 0 && isWord(r)
}

func wordBefore(s string, i int) bool {
	r, n := utf8.DecodeLastRuneInString(s[:i])
	return n > 0 && isWord(r)
}

// atBoundary is Python's \b at byte i.
func atBoundary(s string, i int) bool { return wordBefore(s, i) != wordAt(s, i) }

// runeLen is the width in bytes of the rune at i, and 1 at the end of s, so a scan that
// steps by it always moves on.
func runeLen(s string, i int) int {
	_, n := utf8.DecodeRuneInString(s[i:])
	return max(n, 1)
}

// runEnd is the end of the run of runes from i that all satisfy in.
func runEnd(s string, i int, in func(rune) bool) int {
	if n := strings.IndexFunc(s[i:], func(r rune) bool { return !in(r) }); n >= 0 {
		return i + n
	}
	return len(s)
}

// repr is Python's repr of a str, which the messages quote values with.
func repr(s string) string {
	quote := '\''
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteRune(quote)
	for _, r := range s {
		switch {
		case r == quote || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case unicode.IsPrint(r):
			b.WriteRune(r)
		case r <= math.MaxUint8:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r <= math.MaxUint16:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteRune(quote)
	return b.String()
}

// sectionBody finds what Python's `heading\s*\n(.*?)(?=stop|\Z)` captures, and where
// it ends. The \s* takes the blank lines after the heading, so a heading with nothing
// under it reads on into the next section; the Python gates do the same. With needStop
// the pattern has no \Z, and the body must be followed by one of stops.
func sectionBody(text string, heading *regexp.Regexp, needStop bool, stops ...string) (body string, end int, ok bool) {
	for _, at := range heading.FindAllStringIndex(text, -1) {
		blankEnd := runEnd(text, at[1], isSpace)
		// The last newline of the blank run first, as a greedy \s* backtracks.
		for nl := strings.LastIndexByte(text[at[1]:blankEnd], '\n'); nl >= 0; nl = strings.LastIndexByte(text[at[1]:at[1]+nl], '\n') {
			start := at[1] + nl + 1
			if stop := firstOf(text[start:], stops); stop >= 0 {
				return text[start : start+stop], start + stop, true
			}
			if !needStop {
				return text[start:], len(text), true
			}
		}
	}
	return "", 0, false
}

// firstOf is where the earliest of subs starts in s, or -1.
func firstOf(s string, subs []string) int {
	first := -1
	for _, sub := range subs {
		if i := strings.Index(s, sub); i >= 0 && (first < 0 || i < first) {
			first = i
		}
	}
	return first
}
