package build

// The dead-link check: a port of plugin/scripts/urlcheck.py and build.py's check_urls,
// with one difference. A link to this machine or a local network is not fetched, and is
// reported as unverified.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	linkTimeout = 8 * time.Second
	// linkWorkers is how many links are fetched at once, and linkRedirects how many
	// redirects one is followed through.
	linkWorkers   = 8
	linkRedirects = 10
	linkAgent     = "Mozilla/5.0 rolecall"
)

var webAddress = regexp.MustCompile(`(?i)https?://[^` + spaceChars + `<>\[\]"']+`)

// trailingMarks end a sentence or a Markdown construct rather than a URL.
const trailingMarks = ".,;:!?*_>}"

// urlsIn is every distinct http and https URL in text, in order.
func urlsIn(text string) []string {
	var urls []string
	for _, raw := range webAddress.FindAllString(text, -1) {
		urls = append(urls, trimURL(raw))
	}
	return unique(urls)
}

// trimURL drops trailing punctuation, and a ")" with no "(" before it.
func trimURL(u string) string {
	for u != "" {
		last := u[len(u)-1]
		if !strings.ContainsRune(trailingMarks, rune(last)) && (last != ')' || strings.Count(u, ")") <= strings.Count(u, "(")) {
			break
		}
		u = u[:len(u)-1]
	}
	return u
}

// verdict is what one fetch says about a link.
type verdict int

const (
	linkOK verdict = iota + 1
	// linkDead answered 404 or 410.
	linkDead
	// linkUnreachable gave no HTTP answer at all.
	linkUnreachable
	// linkUnverified answered with something that does not prove it dead.
	linkUnverified
	// linkLocal points at this machine or a local network, and was not fetched.
	linkLocal
)

type linkResult struct {
	verdict verdict
	detail  string
}

func probe(ctx context.Context, client *http.Client, link string) linkResult {
	if parsed, err := url.Parse(link); err != nil {
		return linkResult{linkUnverified, "not an address that can be checked"}
	} else if parsed.Host == "" {
		return linkResult{linkUnreachable, link + " -- not a web address; it must start with http:// or https://"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return linkResult{linkUnverified, "not an address that can be checked"}
	}
	req.Header.Set("User-Agent", linkAgent)
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrNotPublic) {
			return linkResult{linkLocal, "local network address, not fetched"}
		}
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		return linkResult{linkUnreachable, link + " -- " + err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	code := resp.StatusCode
	switch {
	case code == http.StatusNotFound || code == http.StatusGone:
		reason := strings.TrimPrefix(resp.Status, strconv.Itoa(code)+" ")
		return linkResult{linkDead, link + " -- HTTP Error " + strconv.Itoa(code) + ": " + reason}
	case code < http.StatusOK || code >= http.StatusMultipleChoices:
		return linkResult{linkUnverified, "HTTP " + strconv.Itoa(code)}
	}
	if _, err := io.CopyN(io.Discard, resp.Body, 1); err != nil && !errors.Is(err, io.EOF) {
		return linkResult{linkUnreachable, link + " -- " + err.Error()}
	}
	return linkResult{verdict: linkOK}
}

func probeAll(ctx context.Context, transport http.RoundTripper, urls []string) map[string]linkResult {
	if transport == nil {
		transport = PublicTransport()
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   linkTimeout,
		// Past the limit the last redirect is the answer, which proves nothing dead.
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > linkRedirects {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	results := make(map[string]linkResult, len(urls))
	var (
		lock    sync.Mutex
		running sync.WaitGroup
	)
	slots := make(chan struct{}, linkWorkers)
	for _, u := range urls {
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			result := probe(ctx, client, u)
			lock.Lock()
			defer lock.Unlock()
			results[u] = result
		})
	}
	running.Wait()
	return results
}

// checkLinks fails on a dead link in the documents, and warns of one that could not be
// verified or of a network that is down.
func checkLinks(ctx context.Context, transport http.RoundTripper, documents []document) (notes []string, err error) {
	found := make([][]string, len(documents))
	var all []string
	for i, d := range documents {
		found[i] = urlsIn(d.text)
		all = append(all, found[i]...)
	}
	all = unique(all)
	results := probeAll(ctx, transport, all)
	if ctx.Err() != nil {
		return nil, &Failure{Kind: ExternalFailed, Message: "the link check was stopped", Err: ctx.Err()}
	}

	// Offline is when every link that was tried gave no answer: the network being down,
	// not a dead link. A local link was never tried.
	tried, unreachable := 0, 0
	for _, u := range all {
		if v := results[u].verdict; v != linkLocal {
			tried++
			if v == linkUnreachable {
				unreachable++
			}
		}
	}
	offline := tried > 0 && tried == unreachable
	for _, u := range all {
		if r := results[u]; r.verdict == linkLocal || (r.verdict == linkUnverified && !offline) {
			notes = append(notes, "        WARNING: "+u+" could not be verified ("+r.detail+").")
		}
	}
	if offline {
		return append(notes, "        WARNING: no URL could be reached (offline?); links were not checked."), nil
	}
	var dead []string
	for i, d := range documents {
		for _, u := range found[i] {
			if r := results[u]; r.verdict == linkDead || r.verdict == linkUnreachable {
				dead = append(dead, u+" in "+d.name+": "+r.detail)
			}
		}
	}
	if len(dead) > 0 {
		return notes, &Failure{Kind: GateFailed, Message: "\n  dead link(s):\n    - " + strings.Join(dead, "\n    - ") +
			"\n  Fix or remove the link, or build with --skip-url-check."}
	}
	return append(notes, "        links: ok"), nil
}
