package sweep

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// AGGREGATORS are the listing sites whose pages we can fetch and that copy ads from
// employers (aggregator.AGGREGATORS). Seek, LinkedIn, Indeed and Glassdoor are
// login-walled and handled before this package is reached.
var Aggregators = []string{
	"jora.com",
	"adzuna.com",
	"adzuna.com.au",
	"jooble.org",
	"careerjet.com",
	"careerjet.com.au",
	"talent.com",
	"ziprecruiter.com",
	"simplyhired.com",
	"jobrapido.com",
	"whatjobs.com",
	"careerone.com.au",
}

// ATSHosts are where applicant tracking systems host employer ads.
var ATSHosts = []string{
	"greenhouse.io", "lever.co", "ashbyhq.com", "workable.com", "smartrecruiters.com",
	"myworkdayjobs.com", "bamboohr.com", "teamtailor.com", "recruitee.com",
	"pageuppeople.com", "jobvite.com", "breezy.hr", "applytojob.com", "workforcenow.adp.com",
}

// notAnAd are hosts that are never the employer's posting: social sites, search, app
// stores, mail.
var notAnAd = []string{
	"facebook.com", "twitter.com", "x.com", "linkedin.com", "instagram.com", "youtube.com",
	"google.com", "apple.com", "play.google.com", "whatsapp.com", "pinterest.com",
	"t.co", "bit.ly",
}

// redirectParams are the query names an aggregator wraps its own redirect link in.
var redirectParams = []string{"url", "u", "redirect", "redirect_url", "target", "dest", "destination",
	"link", "ru", "to"}

var (
	linkTextRe   = regexp.MustCompile(`(?i)\b(apply|company (site|website|page)|original|employer|view (job|ad|posting|on)|careers?|see (the )?(full|original))\b`)
	jobPathRe    = regexp.MustCompile(`(?i)/(jobs?|careers?|apply|positions?|vacanc|opening)`)
	whitespaceRe = regexp.MustCompile(`\s+`)
)

// HostOf is url's host, lowercased, without "www." or a port, as aggregator.host_of.
func HostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// inDomains reports whether host is one of domains or a subdomain of one.
func inDomains(host string, domains []string) bool {
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// IsAggregator reports whether url is one of the listing sites whose link may wrap the
// employer's own ad.
func IsAggregator(raw string) bool { return inDomains(HostOf(raw), Aggregators) }

// IsATS reports whether url is hosted by an applicant tracking system.
func IsATS(raw string) bool { return inDomains(HostOf(raw), ATSHosts) }

// OriginalLink is the best link on a listing to the employer's own ad, or "" when there is
// none. It only ever returns a link that is on the page: a URL is never built or guessed.
func OriginalLink(page, baseURL string) string {
	baseHost := HostOf(baseURL)
	best, bestScore := "", 0
	for _, a := range anchorsOnPage(page) {
		link := unwrap(a.href, baseURL)
		host := HostOf(link)
		if link == "" || host == baseHost || IsAggregator(link) || inDomains(host, notAnAd) {
			continue
		}
		text := strings.TrimSpace(whitespaceRe.ReplaceAllString(a.text, " "))
		score := 0
		if IsATS(link) {
			score += 3
		}
		if linkTextRe.MatchString(text) {
			score += 2
		}
		if u, err := url.Parse(link); err == nil && jobPathRe.MatchString(u.Path) {
			score++
		}
		if score >= 2 && score > bestScore {
			best, bestScore = link, score
		}
	}
	return best
}

// unwrap is the absolute URL, with an aggregator's own redirect link replaced by its
// target.
func unwrap(href, base string) string {
	baseURL, err := url.Parse(base)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return ""
	}
	absolute := baseURL.ResolveReference(ref)
	if (absolute.Scheme != schemeHTTP && absolute.Scheme != schemeHTTPS) || absolute.Host == "" {
		return ""
	}
	if IsAggregator(absolute.String()) || HostOf(absolute.String()) == HostOf(base) {
		if query, err := url.ParseQuery(absolute.RawQuery); err == nil {
			for _, name := range redirectParams {
				for _, value := range query[name] {
					if target, ok := webAddress(value); ok {
						return target
					}
				}
			}
		}
	}
	return absolute.String()
}

// webAddress is value when it is an http or https URL with a host.
func webAddress(value string) (string, bool) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
		return "", false
	}
	return value, true
}

// anchor is one <a> tag's href and accumulated text, as aggregator._Anchors.
type anchor struct {
	href string
	text string
}

// anchorsOnPage is every anchor on page, in document order.
func anchorsOnPage(page string) []anchor {
	lower := strings.ToLower(page)
	var out []anchor
	pos := 0
	for {
		start := indexTag(lower, pos, "a")
		if start < 0 {
			return out
		}
		tagEnd := strings.IndexByte(page[start:], '>')
		if tagEnd < 0 {
			return out
		}
		tagEnd += start
		href := attrValue(page[start+2:tagEnd], "href")
		closeAt := strings.Index(lower[tagEnd+1:], "</a>")
		if closeAt < 0 {
			out = append(out, anchor{href: href, text: stripTags(page[tagEnd+1:])})
			return out
		}
		end := tagEnd + 1 + closeAt
		out = append(out, anchor{href: href, text: stripTags(page[tagEnd+1 : end])})
		pos = end + len("</a>")
	}
}

// indexTag is the next "<name" start tag at or after from, where name is lowercased and
// followed by whitespace or ">".
func indexTag(s string, from int, name string) int {
	for i := from; i < len(s); i++ {
		if s[i] != '<' || i+1+len(name) > len(s) || s[i+1:i+1+len(name)] != name {
			continue
		}
		next := i + 1 + len(name)
		if next >= len(s) {
			return i
		}
		switch s[next] {
		case ' ', '\t', '\n', '\r', '\f', '>':
			return i
		}
	}
	return -1
}

// attrValue is the value of the last named attribute in an opening tag's trailing text.
func attrValue(attrs, name string) string {
	lower := strings.ToLower(attrs)
	found := ""
	for i := 0; i < len(lower); {
		idx := strings.Index(lower[i:], name)
		if idx < 0 {
			break
		}
		idx += i
		if idx > 0 && !isSpaceByte(attrs[idx-1]) {
			i = idx + len(name)
			continue
		}
		j := idx + len(name)
		for j < len(attrs) && isSpaceByte(attrs[j]) {
			j++
		}
		if j >= len(attrs) || attrs[j] != '=' {
			i = idx + len(name)
			continue
		}
		j++
		for j < len(attrs) && isSpaceByte(attrs[j]) {
			j++
		}
		if j >= len(attrs) {
			break
		}
		if attrs[j] == '"' || attrs[j] == '\'' {
			quote := attrs[j]
			rest := attrs[j+1:]
			end := strings.IndexByte(rest, quote)
			if end < 0 {
				found = html.UnescapeString(rest)
				break
			}
			found = html.UnescapeString(rest[:end])
			i = j + 1 + end + 1
			continue
		}
		end := j
		for end < len(attrs) && !isSpaceByte(attrs[end]) && attrs[end] != '>' {
			end++
		}
		found = html.UnescapeString(attrs[j:end])
		i = end
	}
	return found
}

// stripTags removes tags from s, keeping their text, and unescapes HTML entities as
// Python's HTMLParser does.
func stripTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '<' {
			end := strings.IndexByte(s[i:], '>')
			if end < 0 {
				break
			}
			i += end + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return html.UnescapeString(b.String())
}

func isSpaceByte(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	default:
		return false
	}
}
