package sweep

// What one job ad's page says: its text, and the facts in its JSON-LD, meta tags and title.
// A page is hostile data. It is read by a tokenizer and by regular expressions that run in
// linear time, so no nesting of tags recurses; JSON in it is read to maxJSONDepth at most.

import (
	"encoding/json"
	"errors"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
)

const (
	// minAdText is the fewest characters a page must give to be read as an ad.
	minAdText = 400
	// maxJSONDepth is how deeply a page's JSON may nest and still be read.
	maxJSONDepth = 1000
	// dateLength is the YYYY-MM-DD at the start of a JSON-LD date and time.
	dateLength = 10
	// The elements that hold raw text, and are never part of an ad.
	scriptElement = "script"
	styleElement  = "style"
	svgElement    = "svg"
	titleElement  = "title"
)

// pageFacts are what a page states about its ad in structured form.
type pageFacts struct {
	role, company, description, salary, closes, posted, employment string
}

// The elements whose text is not part of an ad. ATS pages often put the ad inside
// <header>, so the lenient set keeps it.
var (
	skippedElements        = []string{scriptElement, styleElement, "nav", "footer", "header", svgElement, "noscript"}
	skippedElementsLenient = []string{scriptElement, styleElement, svgElement, "noscript", "nav", "footer"}
	breakingElements       = []string{"p", "br", "li", "div", "h1", "h2", "h3", "h4", "tr"}
)

var (
	spacedBreakRe = regexp.MustCompile(` *\n *`)
	spaceRunRe    = regexp.MustCompile(`[` + spaceChars + `]+`)
)

// isPageSpace is Python's str.isspace.
func isPageSpace(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }

func trimPageSpace(s string) string { return strings.TrimFunc(s, isPageSpace) }

// pageTokens calls visit for each tag and text of page, in order. A tag's name is
// lowercased and a self-closing one is its start then its end. Only <script> and <style>
// hold raw text, so what is inside any other element is read as tags.
func pageTokens(page string, visit func(token pageToken)) {
	z := xhtml.NewTokenizer(strings.NewReader(page))
	for {
		kind := z.Next()
		switch kind {
		case xhtml.ErrorToken:
			return
		case xhtml.TextToken:
			// Raw, not Text, which would also rewrite line endings.
			visit(pageToken{text: html.UnescapeString(string(z.Raw()))})
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, more := z.TagName()
			tag := pageToken{start: string(name)}
			for more {
				var key, value []byte
				key, value, more = z.TagAttr()
				if tag.start == "a" && string(key) == "href" {
					tag.href = string(value)
				}
			}
			closed := kind == xhtml.SelfClosingTagToken
			if closed || tag.start != scriptElement && tag.start != styleElement {
				z.NextIsNotRawText()
			}
			visit(tag)
			if closed {
				visit(pageToken{end: tag.start})
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			visit(pageToken{end: string(name)})
		}
	}
}

// pageToken is one of a start tag (with an anchor's href), an end tag or a run of text.
type pageToken struct {
	start, end, href, text string
}

// pageText is the text of a page without the elements in skipped, one line a block.
func pageText(page string, skipped []string) string {
	var parts []string
	skipping := 0
	pageTokens(page, func(t pageToken) {
		switch {
		case t.start != "":
			if slices.Contains(skipped, t.start) {
				skipping++
			} else if slices.Contains(breakingElements, t.start) {
				parts = append(parts, "\n")
			}
		case t.end != "":
			if skipping > 0 && slices.Contains(skipped, t.end) {
				skipping--
			}
		case skipping == 0:
			if text := trimPageSpace(t.text); text != "" {
				parts = append(parts, text)
			}
		}
	})
	text := spacedBreakRe.ReplaceAllString(strings.Join(parts, " "), "\n")
	return trimPageSpace(blankLinesRe.ReplaceAllString(text, "\n\n"))
}

var blockEndRe = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</li>|</div>|</h\d>`)

// fragmentText is an HTML fragment, such as a JSON-LD description, as readable text.
func fragmentText(fragment string) string {
	if strings.Contains(fragment, "&lt;") {
		fragment = html.UnescapeString(fragment)
	}
	if !strings.Contains(fragment, "<") {
		return trimPageSpace(fragment)
	}
	return pageText(blockEndRe.ReplaceAllString(fragment, "\n"), skippedElementsLenient)
}

// readAdPage is the best ad text of a page and what the page states about the ad. It tries
// the plain extraction, a lenient one that keeps <header>, then JSON-LD and __NEXT_DATA__
// for pages built in the browser, and keeps whichever is longest. ats says an applicant
// tracking system hosts the page.
func readAdPage(page string, ats bool) (string, pageFacts) {
	facts := readPageFacts(page)
	var first string
	if ats {
		first = pageText(page, skippedElementsLenient)
	} else {
		first = pageText(page, skippedElements)
	}
	candidates := []string{first}
	if !ats && utf8.RuneCountInString(first) < minAdText {
		candidates = append(candidates, pageText(page, skippedElementsLenient))
	}
	candidates = append(candidates, facts.description, nextDataDescription(page))
	best := candidates[0]
	for _, candidate := range candidates[1:] {
		if utf8.RuneCountInString(candidate) > utf8.RuneCountInString(best) {
			best = candidate
		}
	}
	return best, facts
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// readPageFacts reads JSON-LD first, then og:title, then <title>.
func readPageFacts(page string) pageFacts {
	var facts pageFacts
	if posting := jobPosting(page); posting != nil {
		facts = postingFacts(posting)
	}
	if facts.role != "" && facts.company != "" {
		return facts
	}
	role, company := splitTitle(metaContent(page, "og:title"))
	if role == "" {
		title := ""
		if m := titleRe.FindStringSubmatch(page); m != nil {
			title = m[1]
		}
		role, company = splitTitle(title)
	}
	if facts.role == "" {
		facts.role = role
	}
	if facts.company == "" {
		facts.company = company
	}
	if facts.company == "" {
		facts.company = metaContent(page, "og:site_name")
	}
	return facts
}

var (
	roleAtRe     = regexp.MustCompile(`^(.+?)\s+at\s+(.+)$`)
	titleSplitRe = regexp.MustCompile(`\s+[|\-–—·]\s+`)
	titleTailRe  = regexp.MustCompile(`(?i)\b(careers?|jobs?|job openings?|apply( now)?)\b\s*$`)
	titleNoiseRe = regexp.MustCompile(`(?i)^(?:careers?|jobs?|seek|linkedin)$`)
)

// splitTitle is the role and company of "Role at Company", "Role | Company" or
// "Role - Company".
func splitTitle(title string) (role, company string) {
	title = trimPageSpace(spaceRunRe.ReplaceAllString(html.UnescapeString(title), " "))
	if title == "" {
		return "", ""
	}
	var parts []string
	if m := roleAtRe.FindStringSubmatch(title); m != nil {
		parts = m[1:]
	} else {
		parts = titleSplitRe.Split(title, -1)
	}
	var kept []string
	for _, part := range parts {
		part = strings.Trim(titleTailRe.ReplaceAllString(part, ""), " -|")
		if part != "" && !titleNoiseRe.MatchString(part) {
			kept = append(kept, part)
		}
	}
	switch len(kept) {
	case 0:
		return "", ""
	case 1:
		return kept[0], ""
	}
	return kept[0], kept[1]
}

var (
	metaTagRe     = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	metaContentRe = regexp.MustCompile(`(?is)content[` + spaceChars + `]*=[` + spaceChars + `]*(?:"([^"]*)"|'([^']*)')`)
)

// metaContent is the content of the first <meta> named property that has any.
func metaContent(page, property string) string {
	named := regexp.MustCompile(`(?i)(?:property|name)[` + spaceChars + `]*=[` + spaceChars + `]*["']` +
		regexp.QuoteMeta(property) + `["']`)
	for _, tag := range metaTagRe.FindAllString(page, -1) {
		if !named.MatchString(tag) {
			continue
		}
		if m := metaContentRe.FindStringSubmatch(tag); m != nil {
			return trimPageSpace(html.UnescapeString(m[1] + m[2]))
		}
	}
	return ""
}

// ---------------------------------------------------------------- JSON in the page

var (
	jsonLDRe   = regexp.MustCompile(`(?is)<script[^>]+application/ld\+json[^>]*>(.*?)</script>`)
	nextDataRe = regexp.MustCompile(`(?is)<script[^>]+id="__NEXT_DATA__"[^>]*>(.*?)</script>`)
	adKeyRe    = regexp.MustCompile(`(?i)descrip|content|body|summary|responsib`)
)

// jsonObject is a JSON object with its keys in the order the page wrote them.
type jsonObject struct {
	keys   []string
	values map[string]any
}

func (o *jsonObject) get(key string) any {
	if o == nil {
		return nil
	}
	return o.values[key]
}

var errTooDeep = errors.New("JSON nests too deeply")

// readJSON is raw as objects (*jsonObject), lists, strings, json.Number, bools and nil.
// ok is false for text that is not one JSON value or nests past maxJSONDepth.
func readJSON(raw string) (value any, ok bool) {
	raw = trimPageSpace(raw)
	if !json.Valid([]byte(raw)) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	value, err := readJSONValue(dec, 0)
	return value, err == nil
}

func readJSONValue(dec *json.Decoder, depth int) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	if depth >= maxJSONDepth {
		return nil, errTooDeep
	}
	var list []any
	var object *jsonObject
	if delim == '{' {
		object = &jsonObject{values: map[string]any{}}
	}
	for dec.More() {
		key := ""
		if object != nil {
			token, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ = token.(string)
		}
		value, err := readJSONValue(dec, depth+1)
		if err != nil {
			return nil, err
		}
		if object == nil {
			list = append(list, value)
			continue
		}
		// A repeated key keeps its first place and its last value.
		if _, seen := object.values[key]; !seen {
			object.keys = append(object.keys, key)
		}
		object.values[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if object != nil {
		return object, nil
	}
	return list, nil
}

// eachObject calls visit for every object in value, outer before inner, in the page's
// order, until visit returns false.
func eachObject(value any, visit func(*jsonObject) bool) bool {
	switch v := value.(type) {
	case *jsonObject:
		if !visit(v) {
			return false
		}
		for _, key := range v.keys {
			if !eachObject(v.values[key], visit) {
				return false
			}
		}
	case []any:
		for _, item := range v {
			if !eachObject(item, visit) {
				return false
			}
		}
	}
	return true
}

const jobPostingType = "JobPosting"

// jobPosting is the first schema.org JobPosting in the page's JSON-LD blocks, or nil.
func jobPosting(page string) *jsonObject {
	var found *jsonObject
	for _, m := range jsonLDRe.FindAllStringSubmatch(page, -1) {
		data, ok := readJSON(m[1])
		if !ok {
			continue
		}
		eachObject(data, func(node *jsonObject) bool {
			kind := node.get("@type")
			kinds, isList := kind.([]any)
			if kind == jobPostingType || isList && slices.Contains(kinds, any(jobPostingType)) {
				found = node
			}
			return found == nil
		})
		if found != nil {
			return found
		}
	}
	return nil
}

// nextDataDescription is the longest description-like string in a __NEXT_DATA__ blob, as
// text; "" when none is long enough to be an ad.
func nextDataDescription(page string) string {
	m := nextDataRe.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	data, ok := readJSON(m[1])
	if !ok {
		return ""
	}
	best, length := "", 0
	eachObject(data, func(node *jsonObject) bool {
		for _, key := range node.keys {
			value, isText := node.values[key].(string)
			if !isText || !adKeyRe.MatchString(key) {
				continue
			}
			if n := utf8.RuneCountInString(value); n > length {
				best, length = value, n
			}
		}
		return true
	})
	if length <= minAdText {
		return ""
	}
	return fragmentText(best)
}

// scalarText is a JSON string or number as text, and a boolean as Python writes it; "" for
// anything else, and for a false or zero value.
func scalarText(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		if text := numberText(v); text != "0" && text != "0.0" {
			return text
		}
	case bool:
		if v {
			return "True"
		}
	}
	return ""
}

// numberText is a JSON number as Python prints it.
func numberText(n json.Number) string {
	if !strings.ContainsAny(string(n), ".eE") {
		return string(n)
	}
	f, err := n.Float64()
	if err != nil {
		return string(n)
	}
	text := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

// postingFacts reads a JobPosting node.
func postingFacts(posting *jsonObject) pageFacts {
	var facts pageFacts
	facts.role = trimPageSpace(html.UnescapeString(scalarText(posting.get("title"))))
	org := posting.get("hiringOrganization")
	if object, ok := org.(*jsonObject); ok {
		org = object.get("name")
	}
	facts.company = trimPageSpace(html.UnescapeString(scalarText(org)))
	facts.description = fragmentText(scalarText(posting.get("description")))
	facts.closes = firstRunes(scalarText(posting.get("validThrough")), dateLength)
	facts.posted = firstRunes(scalarText(posting.get("datePosted")), dateLength)
	employment := scalarText(posting.get("employmentType"))
	if list, ok := posting.get("employmentType").([]any); ok {
		var kinds []string
		for _, item := range list {
			if text, ok := item.(string); ok {
				kinds = append(kinds, text)
			}
		}
		employment = strings.Join(kinds, ", ")
	}
	facts.employment = titleCase(strings.ReplaceAll(employment, "_", " "))
	if salary, ok := posting.get("baseSalary").(*jsonObject); ok {
		facts.salary = salaryText(salary)
	}
	return facts
}

func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// salaryText is a JSON-LD baseSalary as "AUD 120000-140000 year"; "" without an amount.
func salaryText(salary *jsonObject) string {
	value := salary
	if nested, ok := salary.get("value").(*jsonObject); ok {
		value = nested
	}
	low, high := value.get("minValue"), value.get("maxValue")
	var amount string
	switch {
	case low != nil && high != nil:
		amount = amountText(low) + "-" + amountText(high)
	case low != nil:
		amount = amountText(low)
	default:
		amount = amountText(value.get("value"))
	}
	if amount == "" {
		return ""
	}
	currency := scalarText(salary.get("currency"))
	if currency == "" {
		currency = scalarText(value.get("currency"))
	}
	unit := strings.ToLower(scalarText(value.get("unitText")))
	return trimPageSpace(currency + " " + amount + " " + unit)
}

// amountText is a pay figure; unlike scalarText it keeps a zero.
func amountText(value any) string {
	if n, ok := value.(json.Number); ok {
		return numberText(n)
	}
	return scalarText(value)
}
