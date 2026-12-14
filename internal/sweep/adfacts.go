package sweep

// Pay, close date, employment type and seniority read from an ad's own words. Each reports
// only what the text states; anything unclear stays empty or as written.

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	months = `jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec`
	adDate = `(\d{4}-\d{2}-\d{2}|\d{1,2}(?:st|nd|rd|th)?\s+(?:` + months + `)[a-z]*\.?,?\s+\d{4}` +
		`|(?:` + months + `)[a-z]*\.?\s+\d{1,2}(?:st|nd|rd|th)?,?\s+\d{4}|\d{1,2}/\d{1,2}/\d{2,4})`
	money  = `\$\s?\d[\d,]*(?:\.\d+)?\s?[kK]?`
	period = `(?:\s*(?:per|/|a|p\.?)\s*(?:year|annum|yr|hour|hr|day|week|a\.?|pa)\b\.?` +
		`|\s*p\.?a\.?\b|\s*(?:pa|ph|p/h)\b)?`
)

var (
	closingRe = defaultRegexp(`(?:closes?|closing(?:\s+date)?|applications?\s+close|apply\s+by|expires?|deadline)` +
		`[^\n\d]{0,25}` + adDate)
	closePhraseRe = defaultRegexp(`\b(?:closes?|closing date|applications? close|apply by|deadline)\b`)
	ordinalRe     = regexp.MustCompile(`(\d)(?:st|nd|rd|th)`)

	salaryRe = defaultRegexp(`(?:AUD\s*)?(` + money + `)(?:\s*(?:-|–|—|to)\s*(?:AUD\s*)?(` + money + `))?(` + period + `)`)
	shortRe  = regexp.MustCompile(`hour|hr|day|ph\b|p/h`)
	payRe    = regexp.MustCompile(`salary|package|remuneration|base|ote|rate|\bpay\b`)
	notNumRe = regexp.MustCompile(`[^\d.]`)

	labelledTypeRe = defaultRegexp(`(?:employment|work|job)\s+type\s*[:\-]\s*([A-Za-z][A-Za-z \-/]{2,30})`)
	adTypes        = []struct {
		name string
		re   *regexp.Regexp
	}{
		{"Fixed term", defaultRegexp(`fixed[\s-]term`)},
		{"Contract", defaultRegexp(`\bcontract(?:or)?\b`)},
		{"Temporary", defaultRegexp(`\btemp(?:orary)?\b`)},
		{"Casual", defaultRegexp(`\bcasual\b`)},
		{"Part time", defaultRegexp(`part[\s-]time`)},
		{"Permanent", defaultRegexp(`\bpermanent\b`)},
		{"Full time", defaultRegexp(`full[\s-]time`)},
	}

	seniorRe = defaultRegexp(`\b(senior|snr|sr\.?|lead|principal|staff|head of)\b`)
	juniorRe = defaultRegexp(`\b(junior|jr\.?|graduate|entry[\s-]level|intern)\b`)
	midRe    = defaultRegexp(`\b(mid[\s-]?level|intermediate)\b`)
	yearsRe  = defaultRegexp(`(\d{1,2})\s*\+?\s*(?:-\s*\d+\s*)?years`)
)

// adDateLayouts are the ways an ad writes a date, its commas, stops and ordinals dropped.
// A slashed date is day first.
var adDateLayouts = []string{time.DateOnly, "2 January 2006", "2 Jan 2006", "January 2 2006",
	"Jan 2 2006", "2/1/2006", "2/1/06"}

// isoDate is value as YYYY-MM-DD, or value tidied when it is not a date.
func isoDate(value string) string {
	value = strings.ReplaceAll(value, ",", "")
	value = strings.ReplaceAll(ordinalRe.ReplaceAllString(value, "$1"), ".", "")
	value = trimPageSpace(value)
	spaced := spaceRunRe.ReplaceAllString(value, " ")
	for _, text := range []string{spaced, strings.ReplaceAll(spaced, "Sept", "Sep")} {
		for _, layout := range adDateLayouts {
			if t, err := time.Parse(layout, text); err == nil && t.Year() > 0 {
				return t.Format(time.DateOnly)
			}
		}
	}
	return strings.ReplaceAll(value, "Sept", "Sep")
}

func closingDate(text string) string {
	if m := closingRe.FindStringSubmatch(text); m != nil {
		return isoDate(m[1])
	}
	return ""
}

// The pay that reads as pay without a word saying so: a yearly figure, or an hourly or
// daily one.
const (
	yearlyPay   = 20000
	lowestRate  = 20
	highestRate = 5000
	// namedPay is the least a figure after "salary", "package" and the like counts.
	namedPay = 1000
	thousand = 1000
	// payContext is how many characters before a figure are read for what it is.
	payContext = 60
)

// statedPay is the first plausible pay figure ("$120k - $140k", "$85 per hour"), or "".
func statedPay(text string) string {
	for _, m := range salaryRe.FindAllStringSubmatchIndex(text, -1) {
		start := m[0]
		for i := 0; i < payContext && start > 0; i++ {
			_, size := utf8.DecodeLastRuneInString(text[:start])
			start -= size
		}
		context := strings.ToLower(text[start:m[0]])
		low := trimPageSpace(text[m[2]:m[3]])
		number, _ := strconv.ParseFloat(notNumRe.ReplaceAllString(low, ""), 64)
		if strings.HasSuffix(strings.ToLower(low), "k") {
			number *= thousand
		}
		short := shortRe.MatchString(strings.ToLower(text[m[6]:m[7]])) || strings.Contains(context, "rate")
		if number >= yearlyPay || short && number >= lowestRate && number < highestRate ||
			payRe.MatchString(context) && number >= namedPay {
			return strings.TrimRight(trimPageSpace(spaceRunRe.ReplaceAllString(text[m[0]:m[1]], " ")), ".")
		}
	}
	return ""
}

// statedType is the ad's employment type, from its "Employment type:" line when it has one.
func statedType(text string) string {
	if m := labelledTypeRe.FindStringSubmatch(text); m != nil {
		text = m[1]
	}
	for _, kind := range adTypes {
		if kind.re.MatchString(text) {
			return kind.name
		}
	}
	return ""
}

// The seniorities, and the years of experience that read as senior.
const (
	seniorityHigh = "senior"
	seniorityLow  = "junior"
	seniorityMid  = "mid"
	seniorYears   = 8
)

// seniority is read from the title, else from the years of experience asked for.
func seniority(role, text string) string {
	switch {
	case seniorRe.MatchString(role):
		return seniorityHigh
	case juniorRe.MatchString(role):
		return seniorityLow
	case midRe.MatchString(role):
		return seniorityMid
	}
	for _, m := range yearsRe.FindAllStringSubmatch(text, -1) {
		if years, err := strconv.Atoi(m[1]); err == nil && years >= seniorYears {
			return seniorityHigh
		}
	}
	return ""
}
