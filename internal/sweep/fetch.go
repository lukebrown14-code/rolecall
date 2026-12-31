// Package sweep is what reads job ads from the web: the guarded HTTP fetch, the board
// collectors, the aggregator listing follow, the visa/clearance signals, the Sweep's run and
// its report, and reading one ad from its link (FetchAd). It was ported from the Plugin's
// Python, which is why some text rules match Python's. It reads and writes the Workspace
// only through internal/store, which also holds the Search rules and duplicate keys it
// applies.
package sweep

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/documents"
)

const (
	// UserAgent is the shared guard's default User-Agent.
	UserAgent = "Mozilla/5.0 rolecall"
	// MaxBytes caps a body.
	MaxBytes = 2_000_000
	// defaultTimeout is the default whole-read deadline.
	defaultTimeout = 20 * time.Second
	// errorBodyLimit is how much of an HTTP error's page is kept for the access check.
	errorBodyLimit = 4096
	// maxRedirects matches urllib's HTTPRedirectHandler.max_redirections.
	maxRedirects = 10
	// The HTTP codes the access check names; 999 is the non-standard one some sites
	// answer a blocked fetch with.
	statusBadRequest      = 400
	statusUnauthorized    = 401
	statusForbidden       = 403
	statusTooManyRequests = 429
	statusUnavailable     = 503
	statusRateLimited     = 999

	// The two web schemes a fetch accepts, and the failure kinds, one word each, as
	// httpfetch's FetchError.kind.
	schemeHTTP      = "http"
	schemeHTTPS     = "https"
	KindBadURL      = "bad_url"
	KindTimeout     = "timeout"
	KindNotFound    = "not_found"
	KindBlocked     = "blocked"
	KindNonHTML     = "non_html"
	KindUnreachable = "unreachable"
	// KindLocal is a refused address: this machine or a local network.
	KindLocal = "local_address"
	// KindTooLarge is a body over the fetch's MaxBytes, cut off rather than misread.
	KindTooLarge = "too_large"

	// defaultCharset is what an absent or unusable charset falls back to.
	defaultCharset = "utf-8"
)

// FetchError is a fetch that produced no page, mirroring httpfetch.FetchError. Status is
// 0 when there was no HTTP answer, Body holds the start of an HTTP error's page and Kind
// names the failure in one word (bad_url, timeout, not_found, blocked, non_html,
// unreachable, local_address, credentials, and from FetchAd login_wall and thin_page) so a
// caller never parses the message.
type FetchError struct {
	Message string
	Status  int
	Body    string
	Kind    string
	cause   error
}

func (e *FetchError) Error() string { return e.Message }

func (e *FetchError) Unwrap() error { return e.cause }

// errRedirects is a redirect chain Fetch stopped following.
var errRedirects = errors.New("stopped after too many redirects")

// KindFor is the failure kind an HTTP status stands for; "unreachable" when there was none.
func KindFor(status int) string {
	switch status {
	case http.StatusNotFound, http.StatusGone:
		return KindNotFound
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, statusRateLimited:
		return KindBlocked
	default:
		return KindUnreachable
	}
}

// CheckURL returns a FetchError unless raw is an http or https URL with a host.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
		shown := raw
		if shown == "" {
			shown = "(empty)"
		}
		return &FetchError{
			Message: fmt.Sprintf("%s -- not a web address; it must start with http:// or https://", shown),
			Kind:    KindBadURL,
		}
	}
	return nil
}

// Fetcher is how the Sweep, FetchAd and the listing and Source checks reach the web. The
// zero value is what Rolecall runs: every connection goes through the guarded transport,
// which dials only public addresses.
type Fetcher struct {
	// Wrap, when set, is given each fetch's guarded transport and returns the one to use, so
	// a test can serve recorded pages or open one local test server. Only tests set it.
	Wrap func(guarded *http.Transport) http.RoundTripper
}

// FetchOptions guard a Fetch. The zero value applies httpfetch.fetch's own defaults.
type FetchOptions struct {
	// Timeout is the whole read's deadline. <= 0 uses 20s.
	Timeout time.Duration
	// MaxBytes caps the body. <= 0 uses MaxBytes.
	MaxBytes int64
	// UserAgent is sent as the User-Agent header. "" uses UserAgent.
	UserAgent string
	// HTMLOnly refuses a page whose Content-Type is not a web page (a PDF, an image).
	HTMLOnly bool
	// RefuseOverLimit refuses a body over MaxBytes with a too_large error naming the limit.
	// Without it a larger body is read up to MaxBytes and cut off, as an ordinary page is.
	// Only board API feeds set it.
	RefuseOverLimit bool
}

func (o FetchOptions) withDefaults() FetchOptions {
	if o.Timeout <= 0 {
		o.Timeout = defaultTimeout
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = MaxBytes
	}
	if o.UserAgent == "" {
		o.UserAgent = UserAgent
	}
	return o
}

// Fetch returns the decoded body of raw: at most opts.MaxBytes bytes, read within
// opts.Timeout and until ctx is done, following redirects as urllib does. A body over
// opts.MaxBytes is read up to the limit and cut off unless RefuseOverLimit is set, when it
// is refused as a FetchError naming the limit. An address that holds a user name or
// password is refused, and no Referer is sent on. Every failure is a *FetchError.
//
// It connects only to public addresses (documents.PublicTransport): the address is checked
// as each connection is dialled, after the name is resolved, so a loopback, private or link-local one is refused however it was reached, a redirect or a
// DNS name included. No proxy is used, which would resolve names out of the check's sight.
func (f Fetcher) Fetch(ctx context.Context, raw string, opts FetchOptions) (string, error) {
	page, err := f.fetchPage(ctx, raw, opts)
	return page.body, err
}

// fetched is a page and the address it came from, after redirects. cut reports that the
// body reached the size limit, so there may have been more. hops are the addresses the
// redirects went through, url and the one asked for among them.
type fetched struct {
	body, url string
	cut       bool
	hops      []string
}

func (f Fetcher) fetchPage(ctx context.Context, raw string, opts FetchOptions) (fetched, error) {
	opts = opts.withDefaults()
	var none fetched
	if err := CheckURL(raw); err != nil {
		return none, err
	}
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		return none, &FetchError{Kind: KindCredentials,
			Message: fmt.Sprintf("%s -- not fetched: the address holds a user name or password", shownURL(raw))}
	}
	client := &http.Client{
		Timeout:   opts.Timeout,
		Transport: f.transport(),
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects || next.URL.User != nil ||
				next.URL.Scheme != schemeHTTP && next.URL.Scheme != schemeHTTPS {
				return errRedirects
			}
			// The page before may be named with a token in its address.
			next.Header.Del("Referer")
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return none, &FetchError{Message: fmt.Sprintf("%s -- %v", raw, err), Kind: KindBadURL}
	}
	req.Header.Set("User-Agent", opts.UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return none, transportError(raw, opts, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
		return none, &FetchError{
			Message: fmt.Sprintf("%s -- HTTP Error %d: %s", raw, resp.StatusCode,
				http.StatusText(resp.StatusCode)),
			Status: resp.StatusCode,
			Body:   decodeBody(body, defaultCharset),
			Kind:   KindFor(resp.StatusCode),
		}
	}
	body, over, err := readCapped(resp.Body, opts.MaxBytes)
	if over && opts.RefuseOverLimit {
		return none, &FetchError{Kind: KindTooLarge,
			Message: fmt.Sprintf("%s -- the page is larger than %s and was not read", raw, humanBytes(opts.MaxBytes))}
	}
	if err != nil {
		return none, transportError(raw, opts, err)
	}
	if opts.HTMLOnly {
		if ctype := mediaType(resp.Header.Get("Content-Type")); ctype != "" && !IsWebPage(ctype) {
			return none, &FetchError{
				Message: fmt.Sprintf("%s -- is %s, not a web page", raw, ctype),
				Kind:    KindNonHTML,
			}
		}
		// Compression was not asked for, so nothing is ever inflated: a compressed body
		// would only be read as noise.
		if coding := resp.Header.Get("Content-Encoding"); coding != "" && !strings.EqualFold(coding, "identity") {
			return none, &FetchError{
				Message: fmt.Sprintf("%s -- is compressed, not a web page", raw),
				Kind:    KindNonHTML,
			}
		}
	}
	var hops []string
	for r := resp.Request; r != nil; {
		hops = append(hops, r.URL.String())
		if r.Response == nil {
			break
		}
		r = r.Response.Request
	}
	return fetched{hops: hops, body: decodeBody(body, charsetOf(resp.Header.Get("Content-Type"))), url: resp.Request.URL.String(),
		cut: int64(len(body)) >= opts.MaxBytes}, nil
}

// IsWebPage reports whether a Content-Type names a page a caller can read as text.
func IsWebPage(contentType string) bool {
	switch contentType {
	case "text/html", "application/xhtml+xml", "text/plain":
		return true
	default:
		return false
	}
}

// transport is a fresh guarded transport that does not request gzip, since urllib does not.
// It tells each host to the record in the request's context (documents.WithHostRecord).
func (f Fetcher) transport() http.RoundTripper {
	guarded := documents.PublicTransport()
	guarded.DisableCompression = true
	if f.Wrap != nil {
		return documents.RecordHosts(f.Wrap(guarded))
	}
	return documents.RecordHosts(guarded)
}

// transportError turns a client error into the same one-word kind httpfetch uses.
func transportError(raw string, opts FetchOptions, err error) error {
	if errors.Is(err, documents.ErrNotPublic) {
		return &FetchError{
			Message: fmt.Sprintf("%s -- not fetched: a local network address", raw),
			Kind:    KindLocal,
		}
	}
	var netErr net.Error
	if (errors.As(err, &netErr) && netErr.Timeout()) || errors.Is(err, context.DeadlineExceeded) {
		return &FetchError{
			Message: fmt.Sprintf("%s -- timed out after %s", raw, opts.Timeout),
			Kind:    KindTimeout,
		}
	}
	return &FetchError{Message: fmt.Sprintf("%s -- %v", raw, err), Kind: KindUnreachable, cause: err}
}

// mediaType is a Content-Type's type and subtype, lowercased, without its parameters.
func mediaType(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		part, _, _ := strings.Cut(contentType, ";")
		return strings.ToLower(strings.TrimSpace(part))
	}
	return strings.ToLower(mt)
}

// charsetOf is the charset a Content-Type names, lowercased; utf-8 when it names none.
func charsetOf(contentType string) string {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return defaultCharset
	}
	if cs := strings.TrimSpace(params["charset"]); cs != "" {
		return strings.ToLower(cs)
	}
	return defaultCharset
}

// readCapped reads at most limit bytes, returning the first limit when a body is larger.
// over reports that truncation so the caller can refuse an over-long feed by name instead
// of misreading it as bad JSON.
func readCapped(r io.Reader, limit int64) (body []byte, over bool, err error) {
	body, err = io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(body)) <= limit {
		return body, false, err
	}
	return body[:limit], true, nil
}

const (
	megabyte = 1_000_000
	kilobyte = 1_000
)

// humanBytes names n in the largest whole unit, for a too-large message: 2 MB, 1000 bytes.
func humanBytes(n int64) string {
	switch {
	case n%megabyte == 0:
		return fmt.Sprintf("%d MB", n/megabyte)
	case n%kilobyte == 0:
		return fmt.Sprintf("%d KB", n/kilobyte)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// decodeBody decodes body with charset, replacing what it cannot read, as Python's
// body.decode(charset, "replace") does. An unknown charset is read as utf-8.
func decodeBody(body []byte, charset string) string {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "iso-8859-1", "latin-1", "latin1", "iso8859-1", "l1", "8859-1", "cp819":
		return latin1(body)
	case "windows-1252", "cp1252":
		return windows1252(body)
	default:
		return replaceInvalidUTF8(body)
	}
}

// replaceInvalidUTF8 decodes UTF-8 one byte at a time, one U+FFFD per bad byte, as
// Python's errors="replace" does (strings.ToValidUTF8 would fold a run into one).
func replaceInvalidUTF8(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			sb.WriteRune(utf8.RuneError)
			i++
			continue
		}
		sb.Write(b[i : i+size])
		i += size
	}
	return sb.String()
}

// latin1 decodes ISO-8859-1: every byte is its own code point.
func latin1(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

// cp1252High is the C1 half of Windows-1252, where it differs from Latin-1. A zero is a
// byte Windows-1252 leaves undefined, which Python's errors="replace" reads as U+FFFD.
//
//nolint:mnd // the code page's fixed table, mirrored by Python's cp1252 codec
var cp1252High = [32]rune{
	'\u20AC', 0, '\u201A', '\u0192', '\u201E', '\u2026', '\u2020', '\u2021',
	'\u02C6', '\u2030', '\u0160', '\u2039', '\u0152', 0, '\u017D', 0,
	0, '\u2018', '\u2019', '\u201C', '\u201D', '\u2022', '\u2013', '\u2014',
	'\u02DC', '\u2122', '\u0161', '\u203A', '\u0153', 0, '\u017E', '\u0178',
}

// windows1252 decodes Windows-1252, which is Latin-1 but for the C1 range.
func windows1252(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c >= 0x80 && c <= 0x9F {
			if r := cp1252High[c-0x80]; r != 0 {
				sb.WriteRune(r)
			} else {
				sb.WriteRune(utf8.RuneError)
			}
			continue
		}
		sb.WriteRune(rune(c))
	}
	return sb.String()
}
