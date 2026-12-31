package store

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const (
	jobsSegment   = "jobs"
	searchSegment = "search"
	linkedInView  = "/jobs/view/"
)

// Ad URLs as SCHEMA.md "Likely duplicate" compares them. fixtures/conformance.json holds
// the vectors.
var (
	// trackingParams say how the Owner arrived, never which ad it is.
	trackingParams = []string{"gclid", "fbclid", "msclkid", "mc_cid", "mc_eid", "trk", "trackingid", "refid",
		"gh_src", "lever-source", "lever-origin"}
	// adIDParams name one ad, even on a page whose path says search.
	adIDParams = []string{"jobid", "job_id", "gh_jid", "currentjobid", "jk", "vjk", "jid", "id", "reqid",
		"req_id", "requisitionid", "adid", "advertid"}
	searchSegments = []string{searchSegment, "search-results", "jobsearch", "job-search", "search-jobs"}
	searchParams   = []string{"q", "query", "keyword", "keywords", "locationsearch", "searchterm", "what", "where"}
	listSegments   = []string{jobsSegment, "careers", "vacancies", "positions"}
	listParams     = []string{"location", "department", "team", "page", searchSegment}
	// adNumber is a last path segment holding an ad's number or UUID.
	adNumber          = regexp.MustCompile(`[0-9]{4,}|[0-9a-f]{8}-[0-9a-f]{4}-`)
	pathAdID          = regexp.MustCompile(`(?i)(?:^|-)([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9]+)$`)
	linkedInID        = regexp.MustCompile(`(?:^|-)([0-9]+)$`)
	smartRecruitersID = regexp.MustCompile(`^(/[^/]+/)([0-9]+)(-[^/]+)$`)
	workdayID         = regexp.MustCompile(`_(?:JR|R-?)([0-9]+)(?:-[0-9]+)?$`)
)

// WebURL parses an http or https address with a host, spaces around it ignored; nil for
// anything else.
func WebURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !webAddress(u) {
		return nil
	}
	return u
}

// queryPairs returns the lower-cased names and original spellings of URL parameters.
func queryPairs(raw string) (names, pairs []string) {
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		name, _, _ := strings.Cut(pair, "=")
		names, pairs = append(names, strings.ToLower(name)), append(pairs, pair)
	}
	return names, pairs
}

// adParam returns one unambiguous posting ID. A name with an empty ID signals an
// empty, malformed, or conflicting selector.
func adParam(raw string, fragment bool) (name, id string) {
	values, err := url.ParseQuery(raw)
	for key, v := range values {
		key = strings.ToLower(key)
		if !slices.Contains(adIDParams, key) && (!fragment || key != "job") {
			continue
		}
		if name != "" || err != nil || len(v) != 1 || strings.TrimSpace(v[0]) == "" {
			return key, ""
		}
		name, id = key, v[0]
	}
	return name, id
}

// adPath normalizes LinkedIn's two job-detail routes to the numeric route.
func adPath(u *url.URL) string {
	path := strings.TrimRight(u.EscapedPath(), "/")
	if host := u.Hostname(); strings.EqualFold(host, "linkedin.com") || strings.EqualFold(host, "www.linkedin.com") {
		if last, ok := strings.CutPrefix(path, linkedInView); ok && !strings.Contains(last, "/") {
			if m := linkedInID.FindStringSubmatch(last); m != nil {
				return linkedInView + m[1]
			}
		}
	}
	return path
}

// fragmentParts splits a client-side path, hashbang, or fragment parameters.
func fragmentParts(fragment string) (route, query string) {
	path, query, _ := strings.Cut(fragment, "?")
	if strings.Contains(path, "/") {
		return path, query
	}
	if query, ok := strings.CutPrefix(fragment, "!"); ok {
		return "!", query
	}
	return "", fragment
}

func sortedAdQuery(raw string, dropSource, seek bool) string {
	names, pairs := queryPairs(raw)
	var query []string
	for i, name := range names {
		if slices.Contains(trackingParams, name) || strings.HasPrefix(name, "utm_") ||
			dropSource && name == "source" || seek && pairs[i] == "ref=search-standalone" {
			continue
		}
		query = append(query, pairs[i])
	}
	slices.Sort(query)
	return strings.Join(query, "&")
}

// URLKey is an ad URL as two are compared, with tracking removed and known aliases
// normalized. It returns "" for an address other than HTTP or HTTPS.
func URLKey(raw string) string {
	u := WebURL(raw)
	if u == nil {
		return ""
	}
	return urlKey(u)
}

func urlKey(u *url.URL) string {
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	path := adPath(u)
	key := host + path
	seek := (host == "seek.com.au" || host == "seek.co.nz") && strings.HasPrefix(path, "/job/")
	_, queryID := adParam(u.RawQuery, false)
	if query := sortedAdQuery(u.RawQuery, queryID != "", seek); query != "" {
		key += "?" + query
	}
	fragment := u.EscapedFragment()
	route, query := fragmentParts(fragment)
	_, fragmentID := adParam(query, true)
	switch {
	case (route == "" || route == "!") && fragmentID != "":
		key += "#" + route + sortedAdQuery(query, true, false)
	case route != "" && route != "!":
		if fragmentID != "" {
			fragment = route + "?" + sortedAdQuery(query, true, false)
		}
		key += "#" + fragment
	}
	return key
}

// postingID identifies a job within one host, route, and form of ID. IDs in
// different scopes give no evidence that two addresses refer to different jobs.
type postingID struct{ scope, id string }

func pathPostingID(base, path string) postingID {
	i := strings.LastIndex(path, "/") + 1
	if m := pathAdID.FindStringSubmatchIndex(path[i:]); m != nil {
		start := i + m[2]
		return postingID{base + path[:start], strings.ToLower(path[start:])}
	}
	return postingID{}
}

// boardPathID recognises IDs in the detail routes of boards with a fixed path format.
func boardPathID(host, path string) postingID {
	if host == "jobs.smartrecruiters.com" {
		if m := smartRecruitersID.FindStringSubmatch(path); m != nil {
			return postingID{host + m[1] + m[3], m[2]}
		}
	}
	if strings.HasSuffix(host, ".myworkdayjobs.com") && strings.Contains(path, "/job/") {
		if m := workdayID.FindStringSubmatchIndex(path); m != nil {
			// Workday can append a variant number to the same requisition.
			return postingID{host + path[:m[2]], path[m[2]:m[3]]}
		}
	}
	return pathPostingID(host, path)
}

func postingOf(u *url.URL) postingID {
	path := adPath(u)
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	base := host + path
	pathID := boardPathID(host, path)
	queryName, queryID := adParam(u.RawQuery, false)
	route, query := fragmentParts(u.EscapedFragment())
	fragmentName, fragmentID := adParam(query, true)

	if route != "" && route != "!" || fragmentName != "" {
		routeID := pathPostingID(base+"#", route)
		if queryName != "" || fragmentName != "" && routeID.id != "" {
			return postingID{}
		}
		if fragmentName != "" {
			return postingID{base + "#" + route + "?" + fragmentName, fragmentID}
		}
		return routeID
	}
	if queryName != "" && queryID != pathID.id {
		if pathID.id != "" {
			return postingID{}
		}
		return postingID{base + "?" + queryName, queryID}
	}
	return pathID
}

// IsSearchURL reports a URL that looks like a page of search results.
func IsSearchURL(raw string) bool {
	u := WebURL(raw)
	return u != nil && isSearchURL(u)
}

func isSearchURL(u *url.URL) bool {
	route, query := fragmentParts(u.EscapedFragment())
	_, fragmentID := adParam(query, true)
	if route != "" && route != "!" || fragmentID != "" {
		return false
	}
	names, _ := queryPairs(u.RawQuery)
	segments := strings.FieldsFunc(strings.ToLower(u.EscapedPath()), func(r rune) bool { return r == '/' })
	last := ""
	n := len(segments)
	if n > 0 {
		last = segments[n-1]
	}
	in := func(have, wanted []string) bool {
		return slices.ContainsFunc(have, func(v string) bool { return slices.Contains(wanted, v) })
	}
	_, queryID := adParam(u.RawQuery, false)
	switch {
	case queryID != "" || adNumber.MatchString(last):
		return false
	case in(names, searchParams):
		return true
	case n >= 3 && segments[n-3] == searchSegment && segments[n-2] == jobsSegment &&
		!slices.Contains(searchSegments, last) && !slices.Contains(listSegments, last) && !in(names, listParams):
		return false // /search/jobs/<slug> is a detail route.
	case in(segments, searchSegments):
		return true
	}
	return slices.Contains(listSegments, last) && in(names, listParams)
}

// webAddress reports that u is an http or https address with a host.
func webAddress(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
