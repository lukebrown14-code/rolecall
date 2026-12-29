package documents

// The dead-link check. It fetches only the links the Owner's Profile holds. A Document can
// be written by an AI a job ad misled, and fetching an address it made up would send
// whatever the address says to whoever it names. A link to this machine or a local network
// is not fetched either, and is reported as unverified.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	linkTimeout = 8 * time.Second
	// linkWorkers is how many links are fetched at once, and linkRedirects how many
	// redirects one is followed through.
	linkWorkers   = 8
	linkRedirects = 10
	linkAgent     = "Mozilla/5.0 rolecall"
	// maxShownLink is the most of a link a message repeats, in characters, and
	// maxUncheckedLinks the most links not in the Profile it names one by one.
	maxShownLink      = 200
	maxUncheckedLinks = 20
)

var webAddress = regexp.MustCompile("(?i)https?://[^" + spaceChars + "<>\\[\\]\"'`]+")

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
	unopened := strings.Count(u, ")") - strings.Count(u, "(")
	for u != "" {
		last := u[len(u)-1]
		switch {
		case last == ')' && unopened > 0:
			unopened--
		case !strings.ContainsRune(trailingMarks, rune(last)):
			return u
		}
		u = u[:len(u)-1]
	}
	return u
}

// linkKey is u as links are compared, and fetched: whole, with only the spelling that
// makes no difference to the address made one (capitals in the scheme and host, the
// scheme's own port, a missing first "/"). Text that is no address is its own key.
func linkKey(u string) string {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return u
	}
	parsed.Host = strings.ToLower(parsed.Host)
	usual := map[string]string{"http": ":80", "https": ":443"}[parsed.Scheme]
	parsed.Host = strings.TrimSuffix(strings.TrimSuffix(parsed.Host, usual), ":")
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String()
}

// profileLinks are the keys of the addresses the Profile holds: fetched are the ones the
// Owner added, and unsaved the rest, which are not fetched until the Owner adds them
// (ADR-0022).
type profileLinks struct{ fetched, unsaved map[string]bool }

// links are p's profileLinks.
func (p Profile) links() profileLinks {
	links := profileLinks{fetched: linksOf(p.Master, p.Projects), unsaved: map[string]bool{}}
	if !p.Versioned {
		return links
	}
	added := ownerAdded(p.History)
	for key := range links.fetched {
		if !added[key] {
			delete(links.fetched, key)
			links.unsaved[key] = true
		}
	}
	return links
}

// ownerAdded are the keys of the links the Owner added: each one a version that Adds holds
// and the version of the same file before it did not, in any form. A link already there when
// the Owner saves, whichever part they changed and however an Owner writer cleaned it up, is
// not one they added.
func ownerAdded(history []store.LinkVersion) map[string]bool {
	added := map[string]bool{}
	before := map[string]priorLinks{}
	for _, v := range history {
		if v.Adds {
			prior := before[v.File]
			for key := range fileLinks(v.File, v.Text) {
				if !prior.holds(key) {
					added[key] = true
				}
			}
		}
		before[v.File] = priorOf(v.File, v.Text)
	}
	return added
}

// fileLinks are the keys of the links one version of file holds. Only master-profile.md has
// a Contact.
func fileLinks(file, text string) map[string]bool {
	if file == projectsFile {
		return linksOf("", text)
	}
	return linksOf(text, "")
}

// projectsFile is the Profile file with no Contact.
const projectsFile = "projects.md"

// priorLinks is the version before an Owner's, to tell a link the Owner added from one an
// Owner writer only cleaned up: the Contact form drops Markdown marks and notes from every
// row, the section editor drops comments and hidden characters, and the editors change line
// endings. It errs towards "already there", as wrongly untrusting a link is safe and wrongly
// trusting one is not: a link is held when its address, stripped as plain is, appears
// anywhere in the version stripped the same way.
type priorLinks struct {
	keys  map[string]bool
	plain string
}

// htmlComments are the comments the section editor leaves out of what it saves.
var htmlComments = regexp.MustCompile(`(?s)<!--.*?-->`)

func priorOf(file, text string) priorLinks {
	uncommented := htmlComments.ReplaceAllString(text, "")
	variants := []string{text, uncommented, html.UnescapeString(uncommented)}
	p := priorLinks{keys: map[string]bool{}}
	var plain strings.Builder
	for _, variant := range variants {
		maps.Copy(p.keys, fileLinks(file, variant))
		maps.Copy(p.keys, fileLinks(file, withoutMarks(variant)))
		plain.WriteString(plainOf(variant))
	}
	p.plain = plain.String()
	return p
}

// holds reports that key was in the version, in any form plain finds.
func (p priorLinks) holds(key string) bool {
	if p.keys[key] {
		return true
	}
	address := key
	if parsed, err := url.Parse(key); err == nil && parsed.Host != "" {
		parsed.Scheme = ""
		address = strings.TrimPrefix(parsed.String(), "//")
	}
	forms := []string{address}
	if unescaped, err := url.PathUnescape(address); err == nil {
		forms = append(forms, unescaped)
	}
	for _, form := range forms {
		if strings.Contains(p.plain, strings.TrimSuffix(plainOf(form), "/")) {
			return true
		}
	}
	return false
}

// ignored is a rune an Owner writer may drop from inside a link: Markdown's marks and escape,
// and every control, format (zero-width, direction, BOM) and combining character.
func ignored(r rune) bool {
	return strings.ContainsRune("*_`~\\", r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Mn, unicode.Me, unicode.Zl, unicode.Zp)
}

// withoutMarks is text without the runes an Owner writer may drop.
func withoutMarks(text string) string {
	return strings.Map(func(r rune) rune {
		if ignored(r) && r != '\n' {
			return -1
		}
		return r
	}, text)
}

// plainOf is text in lower case without ignored runes or spaces, for holds to compare.
func plainOf(text string) string {
	return strings.Map(func(r rune) rune {
		if ignored(r) || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
}

// linksOf are the keys of the addresses master and projects hold: the ones written out in
// full, and the Contact's LinkedIn and GitHub, which the Templates print as https links.
func linksOf(master, projects string) map[string]bool {
	links := map[string]bool{}
	for _, u := range urlsIn(universalNewlines(master) + "\n" + universalNewlines(projects)) {
		links[linkKey(u)] = true
	}
	contact := Profile{Master: master}.Contact()
	for _, field := range []string{fieldLinkedIn, fieldGitHub} {
		if v := contact.fields[field]; v != "" && !strings.Contains(v, "://") {
			links[linkKey("https://"+v)] = true
		}
	}
	return links
}

// shownLink is a link as a message repeats it: without hidden characters, and cut short.
func shownLink(u string) string {
	runes := []rune(store.DisplayText(u))
	if len(runes) <= maxShownLink {
		return string(runes)
	}
	return string(runes[:maxShownLink]) + "…"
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

const notAnAddress = "not an address that can be checked"

type linkResult struct {
	verdict verdict
	detail  string
}

// probe fetches link. What it says about the answer is never in the website's own words:
// an AI reads it, and the website could write anything there.
func probe(ctx context.Context, client *http.Client, link string) linkResult {
	if parsed, err := url.Parse(link); err != nil {
		return linkResult{linkUnverified, notAnAddress}
	} else if parsed.Host == "" {
		return linkResult{linkUnreachable, shownLink(link) + " -- not a web address; it must start with http:// or https://"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return linkResult{linkUnverified, notAnAddress}
	}
	req.Header.Set("User-Agent", linkAgent)
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrNotPublic) {
			return linkResult{linkLocal, "local network address, not fetched"}
		}
		return linkResult{linkUnreachable, shownLink(link) + " -- " + unreachableReason(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	code := resp.StatusCode
	switch {
	case code == http.StatusNotFound || code == http.StatusGone:
		return linkResult{linkDead, shownLink(link) + " -- HTTP Error " + strconv.Itoa(code) + ": " + http.StatusText(code)}
	case code < http.StatusOK || code >= http.StatusMultipleChoices:
		return linkResult{linkUnverified, "HTTP " + strconv.Itoa(code)}
	}
	if _, err := io.CopyN(io.Discard, resp.Body, 1); err != nil && !errors.Is(err, io.EOF) {
		return linkResult{linkUnreachable, shownLink(link) + " -- " + unreachableReason(err)}
	}
	return linkResult{verdict: linkOK}
}

// unreachableReason says why a fetch got no answer. The error's own text is left out: it
// can quote the website, as a malformed status line or the names in a certificate.
func unreachableReason(err error) string {
	var timeout net.Error
	var name *net.DNSError
	var certificate *tls.CertificateVerificationError
	switch {
	case errors.As(err, &timeout) && timeout.Timeout():
		return "no answer in time"
	case errors.As(err, &name):
		return "the website's name could not be looked up"
	case errors.As(err, &certificate):
		return "the website's certificate is not valid"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the connection was refused"
	}
	return "no answer that could be read"
}

func probeAll(ctx context.Context, transport http.RoundTripper, urls []string) map[string]linkResult {
	if transport == nil {
		transport = PublicTransport()
	}
	client := &http.Client{
		Transport: RecordHosts(transport),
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
// verified or of a network that is down. Only a link the Owner added to the Profile,
// profile.fetched, is fetched: for any other there is no request and no name lookup, only a
// note, which for one of profile.unsaved asks for the Owner to save it.
func checkLinks(ctx context.Context, transport http.RoundTripper, documents []document, profile profileLinks) (notes []string, err error) {
	found := make([][]string, len(documents))
	var all, unlisted, unsaved []string
	for i, d := range documents {
		for _, u := range urlsIn(d.text) {
			switch key := linkKey(u); {
			case profile.fetched[key]:
				found[i] = append(found[i], key)
			case profile.unsaved[key]:
				unsaved = append(unsaved, u)
			default:
				unlisted = append(unlisted, u)
			}
		}
		found[i] = unique(found[i])
		all = append(all, found[i]...)
	}
	all = unique(all)
	results := probeAll(ctx, transport, all)
	if ctx.Err() != nil {
		return nil, &Failure{Kind: ExternalFailed, Message: "the link check was stopped", Err: ctx.Err()}
	}
	notes = append(uncheckedNotes(unique(unsaved), notSaved), uncheckedNotes(unique(unlisted), notInProfile)...)
	unlisted = append(unlisted, unsaved...)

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
			notes = append(notes, "        WARNING: "+shownLink(u)+" could not be verified ("+r.detail+").")
		}
	}
	if offline {
		return append(notes, "        WARNING: no URL could be reached (offline?); links were not checked."), nil
	}
	var dead []string
	for i, d := range documents {
		for _, u := range found[i] {
			if r := results[u]; r.verdict == linkDead || r.verdict == linkUnreachable {
				dead = append(dead, shownLink(u)+" in "+d.name+": "+r.detail)
			}
		}
	}
	if len(dead) > 0 {
		return notes, &Failure{Kind: GateFailed, Message: "\n  dead link(s):\n    - " + strings.Join(dead, "\n    - ") +
			"\n  Fix or remove the link, or build with skip_url_check."}
	}
	if len(all) == 0 && len(unlisted) > 0 {
		return notes, nil // nothing was checked, so nothing is ok
	}
	return append(notes, "        links: ok"), nil
}

// Why a link was not fetched, as uncheckedNotes say it.
const (
	notInProfile = "not in the Profile"
	notSaved     = "the Owner did not add it to the Profile; to trust it, remove it in Rolecall and save, then add it back and save"
)

// uncheckedNotes name the links that were not fetched, and why.
func uncheckedNotes(links []string, why string) []string {
	var notes []string
	for _, u := range links[:min(len(links), maxUncheckedLinks)] {
		notes = append(notes, "        WARNING: "+shownLink(u)+" not checked: "+why+".")
	}
	if more := len(links) - maxUncheckedLinks; more > 0 {
		notes = append(notes, fmt.Sprintf("        WARNING: %d more link(s) not checked: %s.", more, why))
	}
	return notes
}
