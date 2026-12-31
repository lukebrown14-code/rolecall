package sweep

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The default target boards. A workspace's workspace.json `sources`
// key wholly replaces these when present.
var (
	// Greenhouse slugs, from job-boards.greenhouse.io/<slug>.
	Greenhouse = []string{"cultureamp", "buildkite", "eucalyptus", "octopusdeploy"}
	// Ashby slugs, from <slug>.ashbyhq.com.
	Ashby = []string{"upguard", "airtasker", "lorikeet", "relevanceai"}
	// Lever slugs, from jobs.lever.co/<slug>.
	Lever = []string{}
	// SmartRecruiters company identifiers.
	SmartRecruiters = []string{}
	// Michael Page category pages worth sweeping.
	MichaelPage = []string{
		"https://www.michaelpage.com.au/jobs/technology",
		"https://www.michaelpage.com.au/jobs/business-analyst",
	}
)

// MPMaxAds caps Michael Page ad fetches per category page (each is a serial request).
const MPMaxAds = 25

// MPDelay is the gap between Michael Page ad fetches.
const MPDelay = 300 * time.Millisecond

// MaxPostings caps the postings read from one board, however many it sends.
const MaxPostings = 1000

// BoardMaxBytes caps a board source's body. Public Greenhouse and Ashby feeds measured on
// 2026-12-31 ran to 8.7 MB, past the shared guard's 2 MB, so a Sweep source is read further
// than an ordinary ad page, which keeps MaxBytes.
const BoardMaxBytes = 10_000_000

const platformMichaelPage = "michaelpage"

// capped is at most MaxPostings of what a board listed.
func capped[T any](items []T) []T { return items[:min(len(items), MaxPostings)] }

// The Sweep's own User-Agent (unlike the shared guard's UserAgent).
const SweepUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36"

// Candidate is one posting a board collector read, the Go form of the Sweep's job dict.
type Candidate struct {
	Title    string
	Company  string
	Location string
	URL      string
	Closes   string
	Posted   string
	Content  string
	Source   string
	// TypeHint is Michael Page's ad-term hint; empty for every other platform.
	TypeHint string
}

// SourceError is a source that could not be read: network error, HTTP error or bad JSON.
// Access says why, in the registry's words: 403, login wall, cloudflare, or error.
type SourceError struct {
	Message string
	Access  string
}

func (e *SourceError) Error() string { return e.Message }

// The access statuses a Source reports, in the registry's words.
const (
	accessError      = "error"
	accessWorks      = "works"
	accessCloudflare = "cloudflare"
	accessLoginWall  = "login wall"
	accessForbidden  = "403"
)

// NewSourceError builds a SourceError; an empty access reads as "error".
func NewSourceError(message, access string) *SourceError {
	if access == "" {
		access = accessError
	}
	return &SourceError{Message: message, Access: access}
}

// Getter fetches a URL's text, or returns a SourceError.
type Getter func(url string) (string, error)

// Quiet fetches an optional per-ad URL: "" on failure, never an error.
type Quiet func(url string) string

var (
	cloudflareRe = regexp.MustCompile(`(?i)just a moment|cf-chl|cf-ray|attention required|cloudflare`)
	loginRe      = regexp.MustCompile(`(?i)<title>[^<]*(sign ?in|log ?in|join)[^<]*</title>|authwall|login-form`)
	slugSepRe    = regexp.MustCompile(`[-_]+`)
	postedRe     = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})`)
)

// ClassifyAccess is the registry status an HTTP response shows: works, 403, login wall
// or cloudflare.
func ClassifyAccess(status int, body string) string {
	switch {
	case (status == statusForbidden || status == statusTooManyRequests || status == statusUnavailable) &&
		cloudflareRe.MatchString(body):
		return accessCloudflare
	case status == statusUnauthorized || status == statusRateLimited ||
		(status < statusBadRequest && loginRe.MatchString(body)):
		return accessLoginWall
	case status == statusForbidden:
		return accessForbidden
	case status < statusBadRequest:
		return accessWorks
	default:
		return accessError
	}
}

// ParseJSON is json.Unmarshal that returns a SourceError with context instead of a bare
// decode error.
func ParseJSON(raw, what string) (any, error) {
	var data any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, NewSourceError(fmt.Sprintf("%s: bad JSON (%v)", what, err), "")
	}
	return data, nil
}

// DisplayName turns "relevance-ai" / "octopus_deploy" into a readable company name.
func DisplayName(slug string) string {
	return titleCase(strings.TrimSpace(slugSepRe.ReplaceAllString(slug, " ")))
}

// titleCase capitalises the first letter of each run of letters and lowercases the rest,
// as Python's str.title() does.
func titleCase(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevLetter := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r):
			if prevLetter {
				b.WriteRune(unicode.ToLower(r))
			} else {
				b.WriteRune(unicode.ToUpper(r))
			}
			prevLetter = true
		default:
			b.WriteRune(r)
			prevLetter = false
		}
	}
	return b.String()
}

// PostedDate is YYYY-MM-DD from an API's posting time (ISO 8601 text or epoch
// milliseconds), or "".
func PostedDate(value any) string {
	switch v := value.(type) {
	case string:
		return matchPosted(v)
	case float64:
		return epochMillis(v)
	}
	return ""
}

// The epoch-millisecond bounds of Python's datetime range, so an out-of-range time reads
// as unreadable rather than wrapping.
const (
	minUnixMillis = -62135596800000 // 0001-01-01T00:00:00Z
	maxUnixMillis = 253402300799999 // 9999-12-31T23:59:59.999Z
)

func epochMillis(ms float64) string {
	if ms < minUnixMillis || ms > maxUnixMillis {
		return ""
	}
	t := time.UnixMilli(int64(ms)).UTC()
	if t.Year() < 1 || t.Year() > 9999 {
		return ""
	}
	return t.Format("2006-01-02")
}

func matchPosted(s string) string {
	if m := postedRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

var (
	scriptRe     = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	styleRe      = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	blockTagRe   = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</li>|</div>`)
	anyTagRe     = regexp.MustCompile(`<[^>]+>`)
	blankLinesRe = regexp.MustCompile(`\n{3,}`)
	runsOfSpace  = regexp.MustCompile(`[ \t]+`)
)

// StripHTML turns an ad's HTML into plain text.
func StripHTML(page string) string {
	page = scriptRe.ReplaceAllString(page, " ")
	page = styleRe.ReplaceAllString(page, " ")
	page = blockTagRe.ReplaceAllString(page, "\n")
	text := anyTagRe.ReplaceAllString(page, " ")
	for _, e := range []struct{ old, new string }{
		{"&amp;", "&"}, {"&lt;", "<"}, {"&gt;", ">"}, {"&#39;", "'"},
		{"&quot;", `"`}, {"&nbsp;", " "}, {"&rsquo;", "'"},
	} {
		text = strings.ReplaceAll(text, e.old, e.new)
	}
	text = blankLinesRe.ReplaceAllString(text, "\n\n")
	text = runsOfSpace.ReplaceAllString(text, " ")
	return strings.TrimSpace(text)
}

// getFetch is Get and GetBoard's shared body: a Sweep fetch turned into a SourceError so a
// dead source is never mistaken for an empty one. opts already holds MaxBytes and
// RefuseOverLimit; only Timeout and UserAgent are filled here.
func (f Fetcher) getFetch(ctx context.Context, url string, timeout time.Duration, opts FetchOptions) (string, error) {
	opts.Timeout = timeout
	opts.UserAgent = SweepUA
	body, err := f.Fetch(ctx, url, opts)
	if err == nil {
		return body, nil
	}
	var fetchErr *FetchError
	if !errors.As(err, &fetchErr) {
		return "", err
	}
	if fetchErr.Status == 0 {
		return "", NewSourceError(fetchErr.Message, "")
	}
	access := ClassifyAccess(fetchErr.Status, fetchErr.Body)
	label := ""
	if access != accessError {
		label = " [" + access + "]"
	}
	return "", NewSourceError(fetchErr.Message+label, access)
}

// Get fetches a URL for the Sweep, raising a SourceError so a dead source is never
// mistaken for an empty one. It reads an ordinary page: at most MaxBytes, cut off beyond.
func (f Fetcher) Get(ctx context.Context, url string, timeout time.Duration) (string, error) {
	return f.getFetch(ctx, url, timeout, FetchOptions{})
}

// GetBoard fetches one board API feed, read up to BoardMaxBytes and refused as too_large,
// naming the limit, when a feed is larger than the board cap.
func (f Fetcher) GetBoard(ctx context.Context, url string, timeout time.Duration) (string, error) {
	return f.getFetch(ctx, url, timeout, FetchOptions{MaxBytes: BoardMaxBytes, RefuseOverLimit: true})
}

// GetQuiet is Get for an optional per-ad fetch: "" on failure, never an error.
func (f Fetcher) GetQuiet(ctx context.Context, url string, timeout time.Duration) string {
	body, err := f.Get(ctx, url, timeout)
	if err != nil {
		return ""
	}
	return body
}

// ---------------------------------------------------------------- collectors

// boardJSON fetches a board API's answer as decoded JSON. source names it in an error.
func boardJSON(get Getter, source, url string) (any, error) {
	raw, err := get(url)
	if err != nil {
		return nil, err
	}
	return ParseJSON(raw, source)
}

// postings are the JSON objects among a board's first items, up to the cap.
func postings(items []any) []map[string]any {
	var out []map[string]any
	for _, item := range capped(items) {
		if posting, ok := item.(map[string]any); ok {
			out = append(out, posting)
		}
	}
	return out
}

// FromGreenhouse reads one board's public jobs API, ad text included.
func FromGreenhouse(slug string, get Getter) ([]Candidate, error) {
	data, err := boardJSON(get, "greenhouse:"+slug, fmt.Sprintf("https://boards-api.greenhouse.io/v1/boards/%s/jobs?content=true", slug))
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, j := range postings(listField(data, "jobs")) {
		out = append(out, Candidate{
			Title:    text(j["title"]),
			Company:  cmp.Or(text(j["company_name"]), DisplayName(slug)),
			Location: text(nested(j["location"], "name")),
			URL:      text(j["absolute_url"]),
			Closes:   text(j["application_deadline"]),
			Posted:   PostedDate(firstTruthy(j["first_published"], j["updated_at"])),
			Content:  StripHTML(text(j["content"])),
			Source:   "greenhouse:" + slug,
		})
	}
	return out, nil
}

// FromAshby reads one board's posting API; the ad text prefers the HTML.
func FromAshby(slug string, get Getter) ([]Candidate, error) {
	data, err := boardJSON(get, "ashby:"+slug, fmt.Sprintf("https://api.ashbyhq.com/posting-api/job-board/%s?includeCompensation=true", slug))
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, j := range postings(listField(data, "jobs")) {
		content := StripHTML(text(j["descriptionHtml"]))
		if content == "" {
			content = text(j["descriptionPlain"])
		}
		out = append(out, Candidate{
			Title:    text(j["title"]),
			Company:  DisplayName(slug),
			Location: text(j["location"]),
			URL:      text(j["jobUrl"]),
			Posted:   PostedDate(j["publishedAt"]),
			Content:  content,
			Source:   "ashby:" + slug,
		})
	}
	return out, nil
}

// FromLever reads one board's postings; an error object is a dead source, not an empty one.
func FromLever(slug string, get Getter) ([]Candidate, error) {
	data, err := boardJSON(get, "lever:"+slug, fmt.Sprintf("https://api.lever.co/v0/postings/%s?mode=json", slug))
	if err != nil {
		return nil, err
	}
	if obj, ok := data.(map[string]any); ok {
		msg := text(obj["error"])
		if msg == "" {
			msg = "unexpected response"
		}
		return nil, NewSourceError(fmt.Sprintf("lever:%s: %s", slug, msg), "")
	}
	items, ok := data.([]any)
	if !ok {
		return nil, NewSourceError(fmt.Sprintf("lever:%s: unexpected response", slug), "")
	}
	var out []Candidate
	for _, j := range postings(items) {
		out = append(out, Candidate{
			Title:    text(j["text"]),
			Company:  DisplayName(slug),
			Location: text(nested(j["categories"], "location")),
			URL:      text(j["hostedUrl"]),
			Posted:   PostedDate(j["createdAt"]),
			Content:  StripHTML(cmp.Or(text(j["descriptionPlain"]), text(j["description"]))),
			Source:   "lever:" + slug,
		})
	}
	return out, nil
}

// FromSmartRecruiters reads one board's postings; wantsContent decides which postings
// earn a second fetch for their ad body.
func FromSmartRecruiters(slug string, get Getter, quiet Quiet, wantsContent func(string) bool) ([]Candidate, error) {
	data, err := boardJSON(get, "smartrecruiters:"+slug, fmt.Sprintf("https://api.smartrecruiters.com/v1/companies/%s/postings?limit=100", slug))
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, j := range postings(listField(data, "content")) {
		loc, _ := j["location"].(map[string]any)
		title := text(j["name"])
		content := ""
		if wantsContent(title) {
			content = srContent(slug, idText(j["id"]), quiet)
		}
		out = append(out, Candidate{
			Title:   title,
			Company: cmp.Or(text(nested(j["company"], "name")), DisplayName(slug)),
			Location: joinNonEmpty(", ", text(loc["city"]), text(loc["region"]),
				strings.ToUpper(text(loc["country"]))),
			URL:     fmt.Sprintf("https://jobs.smartrecruiters.com/%s/%s", slug, idText(j["id"])),
			Posted:  PostedDate(j["releasedDate"]),
			Content: content,
			Source:  "smartrecruiters:" + slug,
		})
	}
	return out, nil
}

// srContent is the ad text of one SmartRecruiters posting, joined in section order;
// "" when the second call fails or the payload is malformed.
func srContent(slug, id string, quiet Quiet) string {
	raw := quiet(fmt.Sprintf("https://api.smartrecruiters.com/v1/companies/%s/postings/%s", slug, id))
	if raw == "" {
		return ""
	}
	var detail struct {
		JobAd struct {
			Sections json.RawMessage `json:"sections"`
		} `json:"jobAd"`
	}
	if err := json.Unmarshal([]byte(raw), &detail); err != nil {
		return ""
	}
	return strings.Join(sectionTexts(detail.JobAd.Sections), "\n\n")
}

// sectionTexts reads a SmartRecruiters jobAd.sections object in the order the server
// sent it, since Go maps do not keep JSON object order.
func sectionTexts(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	var out []string
	for dec.More() {
		if _, err := dec.Token(); err != nil {
			return out
		}
		var section map[string]any
		if err := dec.Decode(&section); err != nil {
			return out
		}
		if text, ok := section["text"].(string); ok && text != "" {
			out = append(out, StripHTML(text))
		}
	}
	return out
}

var (
	michaelPagePathRe = regexp.MustCompile(`job-detail/[a-z0-9-]+/ref/[a-z0-9-]+`)
	contractTypeRe    = regexp.MustCompile(`(?i)\b(contract|temporary|permanent|fixed term)\b`)
)

// FromMichaelPage scrapes a category page for links, then fetches each ad (capped,
// delay apart). Once ctx is done the remaining ads are listed without their text.
func FromMichaelPage(ctx context.Context, pageURL string, get Getter, quiet Quiet, delay time.Duration) ([]Candidate, error) {
	page, err := get(pageURL)
	if err != nil {
		return nil, err
	}
	paths := capped(michaelPagePaths(page))
	city := DisplayName(lastPathSegment(pageURL))
	var out []Candidate
	for i, p := range paths {
		url := "https://www.michaelpage.com.au/" + p
		body := ""
		if i < MPMaxAds && (i == 0 || pause(ctx, delay)) {
			body = quiet(url)
		}
		text := StripHTML(body)
		typeHint := ""
		if m := contractTypeRe.FindStringSubmatch(text); m != nil {
			typeHint = titleCase(m[1])
		}
		out = append(out, Candidate{
			Title:    titleCase(strings.ReplaceAll(strings.Split(p, "/")[1], "-", " ")),
			Company:  "Michael Page (client undisclosed)",
			Location: city,
			URL:      url,
			Content:  text,
			Source:   platformMichaelPage,
			TypeHint: typeHint,
		})
	}
	return out, nil
}

// pause waits delay, and reports false when ctx is done first.
func pause(ctx context.Context, delay time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

func michaelPagePaths(page string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range michaelPagePathRe.FindAllString(page, -1) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

func lastPathSegment(pageURL string) string {
	trimmed := strings.TrimRight(pageURL, "/")
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 {
		return trimmed[idx+1:]
	}
	return trimmed
}

// ---------------------------------------------------------------- registry

// Platform is one entry of the platform registry: a name, its default targets and its
// collector bound to a fetch.
type Platform struct {
	Name     string
	Defaults []string
	Collect  func(target string) ([]Candidate, error)
}

// Platforms is the single registration point for a new platform:
// name -> collector and default targets. boardGet reads a board API feed (up to
// BoardMaxBytes); get reads everything else an ordinary Sweep page, such as a Michael Page
// category page, and quiet a per-ad fetch. wantsContent decides which SmartRecruiters
// postings earn a second fetch; ctx ends the pauses between ad fetches.
func Platforms(ctx context.Context, boardGet, get Getter, quiet Quiet, wantsContent func(string) bool) []Platform {
	return []Platform{
		{Name: "greenhouse", Defaults: Greenhouse, Collect: func(t string) ([]Candidate, error) {
			return FromGreenhouse(t, boardGet)
		}},
		{Name: "ashby", Defaults: Ashby, Collect: func(t string) ([]Candidate, error) {
			return FromAshby(t, boardGet)
		}},
		{Name: "lever", Defaults: Lever, Collect: func(t string) ([]Candidate, error) {
			return FromLever(t, boardGet)
		}},
		{Name: "smartrecruiters", Defaults: SmartRecruiters, Collect: func(t string) ([]Candidate, error) {
			return FromSmartRecruiters(t, boardGet, quiet, wantsContent)
		}},
		{Name: platformMichaelPage, Defaults: MichaelPage, Collect: func(t string) ([]Candidate, error) {
			return FromMichaelPage(ctx, t, get, quiet, MPDelay)
		}},
	}
}

// ---------------------------------------------------------------- JSON helpers

// listField is obj[key] when obj is a JSON object and the value is a list; otherwise nil.
func listField(data any, key string) []any {
	obj, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	items, _ := obj[key].([]any)
	return items
}

// nested is obj[key] when obj is a JSON object.
func nested(obj any, key string) any {
	m, ok := obj.(map[string]any)
	if !ok {
		return nil
	}
	return m[key]
}

// text is a JSON string value; "" for any other type or a missing key.
func text(v any) string {
	s, _ := v.(string)
	return s
}

// idText is a posting id: a JSON string, or a JSON number written out in full, as Python's
// str() wrote it. "" for any other value.
func idText(v any) string {
	if n, ok := v.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return text(v)
}

// truthy is Python's truth test for the JSON values a board API returns.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	case map[string]any:
		return len(x) != 0
	case []any:
		return len(x) != 0
	default:
		return true
	}
}

// firstTruthy is Python's a or b or ... .
func firstTruthy(vals ...any) any {
	for _, v := range vals {
		if truthy(v) {
			return v
		}
	}
	return nil
}

func joinNonEmpty(sep string, parts ...string) string {
	kept := parts[:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}
