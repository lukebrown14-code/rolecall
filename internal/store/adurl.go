package store

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// jobsSegment is the commonest path of a page listing many ads.
const jobsSegment = "jobs"

// Ad URLs as SCHEMA.md "Likely duplicate" compares them, as plugin/scripts/adfacts.py
// does. fixtures/conformance.json holds both sides to it.
var (
	// trackingParams say how the Owner arrived, never which ad it is.
	trackingParams = []string{"gclid", "fbclid", "msclkid", "mc_cid", "mc_eid", "trk", "trackingid", "refid",
		"gh_src", "lever-source", "lever-origin"}
	// adIDParams name one ad, even on a page whose path says search.
	adIDParams = []string{"jobid", "job_id", "gh_jid", "currentjobid", "jk", "vjk", "jid", "id", "reqid",
		"req_id", "requisitionid", "adid", "advertid"}
	searchSegments = []string{"search", "search-results", "jobsearch", "job-search", "search-jobs"}
	searchParams   = []string{"q", "query", "keyword", "keywords", "locationsearch", "searchterm", "what", "where"}
	listSegments   = []string{jobsSegment, "careers", "vacancies", "positions"}
	listParams     = []string{"location", "department", "team", "page", "search"}
	// adNumber is a last path segment holding an ad's number or UUID.
	adNumber = regexp.MustCompile(`[0-9]{4,}|[0-9a-f]{8}-[0-9a-f]{4}-`)
)

// WebURL parses an http or https address with a host, spaces around it ignored; nil for
// anything else.
func WebURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	return u
}

// queryPairs are each query parameter's lower-cased name and the pair as written.
func queryPairs(u *url.URL) (names, pairs []string) {
	for _, pair := range strings.Split(u.RawQuery, "&") {
		if pair == "" {
			continue
		}
		name, _, _ := strings.Cut(pair, "=")
		names, pairs = append(names, strings.ToLower(name)), append(pairs, pair)
	}
	return names, pairs
}

// URLKey is an ad URL as two are compared: no scheme, "www.", trailing slash, tracking
// parameter or plain anchor, the other parameters sorted. "" for no web address.
func URLKey(raw string) string {
	u := WebURL(raw)
	if u == nil {
		return ""
	}
	names, pairs := queryPairs(u)
	var query []string
	for i, name := range names {
		if !slices.Contains(trackingParams, name) && !strings.HasPrefix(name, "utm_") {
			query = append(query, pairs[i])
		}
	}
	slices.Sort(query)
	key := strings.TrimPrefix(strings.ToLower(u.Host), "www.") + strings.TrimRight(u.EscapedPath(), "/")
	if len(query) > 0 {
		key += "?" + strings.Join(query, "&")
	}
	if fragment := u.EscapedFragment(); strings.Contains(fragment, "/") {
		key += "#" + fragment // a single-page site's route names the ad
	}
	return key
}

// IsSearchURL reports a URL that looks like a page of search results rather than one ad.
func IsSearchURL(raw string) bool {
	u := WebURL(raw)
	if u == nil || strings.Contains(u.EscapedFragment(), "/") {
		return false
	}
	names, _ := queryPairs(u)
	segments := strings.FieldsFunc(strings.ToLower(u.EscapedPath()), func(r rune) bool { return r == '/' })
	last := ""
	if len(segments) > 0 {
		last = segments[len(segments)-1]
	}
	in := func(have, wanted []string) bool {
		return slices.ContainsFunc(have, func(v string) bool { return slices.Contains(wanted, v) })
	}
	switch {
	case in(names, adIDParams) || adNumber.MatchString(last):
		return false
	case in(segments, searchSegments) || in(names, searchParams):
		return true
	}
	return slices.Contains(listSegments, last) && in(names, listParams)
}
